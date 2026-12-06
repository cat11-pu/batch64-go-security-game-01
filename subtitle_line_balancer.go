package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Errors reported while registering cues, balancing them and restoring state.
var (
	ErrInvalidConfig   = errors.New("invalid balancer config")
	ErrInvalidCue      = errors.New("invalid cue id")
	ErrInvalidText     = errors.New("invalid cue text")
	ErrInvalidDuration = errors.New("invalid cue duration")
	ErrCueExists       = errors.New("cue already registered")
	ErrCueNotFound     = errors.New("cue not found")
	ErrBadSnapshot     = errors.New("malformed balancer snapshot")
)

// BalancerConfig carries the line width, reading rate, duration and split
// limits.
type BalancerConfig struct {
	MaxLineWidth      int
	MaxLinesPerCue    int
	MaxCharsPerSecond int
	MinPartDurationMs int
	MaxParts          int
}

// SubtitlePart is one committed subtitle entry with its lines, duration and
// reading rate.
type SubtitlePart struct {
	Text       string
	Lines      []string
	DurationMs int
	Rate       int
}

// CueResult is the committed balancing result of one cue.
type CueResult struct {
	CueID     string
	Parts     []SubtitlePart
	Split     bool
	OverSpeed bool
	Overflow  bool
}

// BalancerStats reports the cue and result counters.
type BalancerStats struct {
	Cues      int
	Balanced  int
	Split     int
	OverSpeed int
}

const snapshotVersion = 1

// cueRecord is the registered input of one cue together with its latest
// committed result.
type cueRecord struct {
	id         string
	text       string
	durationMs int
	result     *CueResult
}

// snapshotCue is the persisted form of one cue and its result.
type snapshotCue struct {
	ID         string     `json:"id"`
	Text       string     `json:"text"`
	DurationMs int        `json:"duration_ms"`
	Result     *CueResult `json:"result,omitempty"`
}

// snapshotEnvelope is the versioned, order-preserving snapshot payload.
type snapshotEnvelope struct {
	Version int            `json:"version"`
	Config  BalancerConfig `json:"config"`
	Cues    []snapshotCue  `json:"cues"`
}

// SubtitleLineBalancer owns the registered cues and their balancing results.
type SubtitleLineBalancer struct {
	cfg   BalancerConfig
	mu    sync.Mutex
	order []string
	cues  map[string]*cueRecord
}

// NewSubtitleLineBalancer builds a balancer with the given limits.
func NewSubtitleLineBalancer(cfg BalancerConfig) (*SubtitleLineBalancer, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &SubtitleLineBalancer{
		cfg:  cfg,
		cues: make(map[string]*cueRecord),
	}, nil
}

// Config returns the limits the balancer was built with.
func (b *SubtitleLineBalancer) Config() BalancerConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// AddCue registers one subtitle cue with its display duration.
func (b *SubtitleLineBalancer) AddCue(cueID string, text string, durationMs int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(cueID) == "" {
		return ErrInvalidCue
	}
	if strings.TrimSpace(text) == "" {
		return ErrInvalidText
	}
	if durationMs <= 0 {
		return ErrInvalidDuration
	}
	if _, exists := b.cues[cueID]; exists {
		return ErrCueExists
	}

	b.cues[cueID] = &cueRecord{
		id:         cueID,
		text:       text,
		durationMs: durationMs,
	}
	b.order = append(b.order, cueID)
	return nil
}

// Balance wraps, splits and times one registered cue. The whole result is
// computed before it is committed, so callers never observe a half-split cue.
func (b *SubtitleLineBalancer) Balance(cueID string) (CueResult, error) {
	b.mu.Lock()
	rec, ok := b.cues[cueID]
	if !ok {
		b.mu.Unlock()
		return CueResult{}, ErrCueNotFound
	}

	committed := b.buildResult(rec)
	stored := cloneResult(committed)
	rec.result = &stored
	b.mu.Unlock()

	return cloneResult(committed), nil
}

// Result returns the most recent balancing result of one cue.
func (b *SubtitleLineBalancer) Result(cueID string) (CueResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, ok := b.cues[cueID]
	if !ok || rec.result == nil {
		return CueResult{}, false
	}
	return cloneResult(*rec.result), true
}

// Results returns the balancing results in cue registration order.
func (b *SubtitleLineBalancer) Results() []CueResult {
	b.mu.Lock()
	defer b.mu.Unlock()

	results := make([]CueResult, 0, len(b.order))
	for _, cueID := range b.order {
		rec := b.cues[cueID]
		if rec == nil || rec.result == nil {
			continue
		}
		results = append(results, cloneResult(*rec.result))
	}
	return results
}

// RemoveCue drops one cue and its result.
func (b *SubtitleLineBalancer) RemoveCue(cueID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.cues[cueID]; !ok {
		return ErrCueNotFound
	}
	delete(b.cues, cueID)
	for i, id := range b.order {
		if id == cueID {
			b.order = append(b.order[:i], b.order[i+1:]...)
			break
		}
	}
	return nil
}

// Stats reports cues, balanced cues, split cues and over-speed cues.
func (b *SubtitleLineBalancer) Stats() BalancerStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := BalancerStats{Cues: len(b.order)}
	for _, cueID := range b.order {
		rec := b.cues[cueID]
		if rec == nil || rec.result == nil {
			continue
		}
		stats.Balanced++
		if rec.result.Split {
			stats.Split++
		}
		if rec.result.OverSpeed {
			stats.OverSpeed++
		}
	}
	return stats
}

// Snapshot exports the registered cues, their order and results.
func (b *SubtitleLineBalancer) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	envelope := snapshotEnvelope{
		Version: snapshotVersion,
		Config:  b.cfg,
		Cues:    make([]snapshotCue, 0, len(b.order)),
	}
	for _, cueID := range b.order {
		rec := b.cues[cueID]
		entry := snapshotCue{
			ID:         rec.id,
			Text:       rec.text,
			DurationMs: rec.durationMs,
		}
		if rec.result != nil {
			result := cloneResult(*rec.result)
			entry.Result = &result
		}
		envelope.Cues = append(envelope.Cues, entry)
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole balancer state from a snapshot. Any malformed
// snapshot leaves the current state untouched.
func (b *SubtitleLineBalancer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || validateConfig(envelope.Config) != nil {
		return ErrBadSnapshot
	}

	newOrder := make([]string, 0, len(envelope.Cues))
	newCues := make(map[string]*cueRecord, len(envelope.Cues))
	for _, entry := range envelope.Cues {
		if strings.TrimSpace(entry.ID) == "" ||
			strings.TrimSpace(entry.Text) == "" ||
			entry.DurationMs <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := newCues[entry.ID]; exists {
			return ErrBadSnapshot
		}

		rec := &cueRecord{
			id:         entry.ID,
			text:       entry.Text,
			durationMs: entry.DurationMs,
		}
		if entry.Result != nil {
			result := cloneResult(*entry.Result)
			result.CueID = entry.ID
			rec.result = &result
		}
		newCues[entry.ID] = rec
		newOrder = append(newOrder, entry.ID)
	}

	b.mu.Lock()
	b.cfg = envelope.Config
	b.order = newOrder
	b.cues = newCues
	b.mu.Unlock()
	return nil
}

func validateConfig(cfg BalancerConfig) error {
	if cfg.MaxLineWidth <= 0 ||
		cfg.MaxCharsPerSecond <= 0 ||
		cfg.MinPartDurationMs <= 0 ||
		cfg.MaxParts < 1 ||
		cfg.MaxLinesPerCue != 1 && cfg.MaxLinesPerCue != 2 {
		return ErrInvalidConfig
	}
	return nil
}

// buildResult runs the full wrap / rate / split / allocation pipeline for one
// registered cue and returns the committed-ready result.
func (b *SubtitleLineBalancer) buildResult(rec *cueRecord) CueResult {
	cfg := b.cfg
	text := strings.TrimSpace(rec.text)
	result := CueResult{CueID: rec.id}

	wholeLines, overflow := layoutLines(text, cfg)
	wholeRate := readingRate(wholeLines, rec.durationMs)

	if wholeRate <= cfg.MaxCharsPerSecond {
		result.Parts = []SubtitlePart{makePart(text, wholeLines, rec.durationMs)}
		result.Overflow = overflow
		return result
	}

	if cfg.MaxParts >= 2 {
		if cut, ok := selectBestBreak([]rune(text), cfg.MaxLineWidth); ok {
			leftText, rightText := segmentsAt([]rune(text), cut)
			leftWeight := nonSpaceRuneCount(leftText)
			rightWeight := nonSpaceRuneCount(rightText)
			totalWeight := leftWeight + rightWeight
			if totalWeight > 0 {
				leftDuration := int(int64(rec.durationMs) * int64(leftWeight) / int64(totalWeight))
				rightDuration := rec.durationMs - leftDuration
				if leftDuration >= cfg.MinPartDurationMs && rightDuration >= cfg.MinPartDurationMs {
					leftLines, _ := layoutLines(leftText, cfg)
					rightLines, _ := layoutLines(rightText, cfg)
					result.Split = true
					result.Parts = []SubtitlePart{
						makePart(leftText, leftLines, leftDuration),
						makePart(rightText, rightLines, rightDuration),
					}
					return result
				}
			}
		}
	}

	result.OverSpeed = true
	result.Overflow = overflow
	result.Parts = []SubtitlePart{makePart(text, wholeLines, rec.durationMs)}
	return result
}

// layoutLines wraps text into at most MaxLinesPerCue lines. The overflow flag
// is set only when the text cannot be laid out within the line budget (single
// line mode with an over-wide text, or no legal two-line breakpoint).
func layoutLines(text string, cfg BalancerConfig) ([]string, bool) {
	if cfg.MaxLinesPerCue == 1 {
		return []string{text}, runeCount(text) > cfg.MaxLineWidth
	}

	runes := []rune(text)
	if len(runes) <= cfg.MaxLineWidth {
		return []string{text}, false
	}

	if cut, ok := selectBestBreak(runes, cfg.MaxLineWidth); ok {
		left, right := segmentsAt(runes, cut)
		return []string{left, right}, false
	}
	return []string{text}, true
}

// selectBestBreak returns the earliest balanced breakpoint within the line
// width. Candidates are visited in ascending position and ties keep the
// earlier cut.
func selectBestBreak(runes []rune, maxWidth int) (int, bool) {
	bestCut := 0
	bestDifference := 0
	found := false

	for _, cut := range extractBreakPositions(runes) {
		left, right := segmentsAt(runes, cut)
		leftWidth := runeCount(left)
		rightWidth := runeCount(right)

		if leftWidth == 0 || rightWidth == 0 || leftWidth > maxWidth {
			continue
		}
		if leftWidth == 1 || rightWidth == 1 {
			continue
		}
		if firstRuneIsPunctuation(right) {
			continue
		}

		difference := leftWidth - rightWidth
		if difference < 0 {
			difference = -difference
		}
		if !found || difference < bestDifference {
			found = true
			bestCut = cut
			bestDifference = difference
		}
	}
	return bestCut, found
}

// extractBreakPositions returns sorted unique cut positions p in (0, n) such
// that runes[:p] is the left line. Break opportunities are whitespace
// locations and positions immediately after punctuation.
func extractBreakPositions(runes []rune) []int {
	positions := make(map[int]struct{})
	add := func(cut int) {
		if cut > 0 && cut < len(runes) {
			positions[cut] = struct{}{}
		}
	}

	for index, r := range runes {
		if unicode.IsPunct(r) {
			add(index + 1)
		}
		if unicode.IsSpace(r) {
			add(index)
			add(index + 1)
		}
	}

	cuts := make([]int, 0, len(positions))
	for cut := range positions {
		cuts = append(cuts, cut)
	}
	sort.Ints(cuts)
	return cuts
}

// segmentsAt splits runes at cut and removes separator whitespace clinging to
// the break edges.
func segmentsAt(runes []rune, cut int) (string, string) {
	left := strings.TrimRightFunc(string(runes[:cut]), unicode.IsSpace)
	right := strings.TrimLeftFunc(string(runes[cut:]), unicode.IsSpace)
	return left, right
}

func makePart(text string, lines []string, durationMs int) SubtitlePart {
	return SubtitlePart{
		Text:       text,
		Lines:      cloneStrings(lines),
		DurationMs: durationMs,
		Rate:       readingRate(lines, durationMs),
	}
}

// readingRate takes the longest line and applies chars*1000/duration with
// integer truncation.
func readingRate(lines []string, durationMs int) int {
	longest := 0
	for _, line := range lines {
		if width := runeCount(line); width > longest {
			longest = width
		}
	}
	return longest * 1000 / durationMs
}

func nonSpaceRuneCount(text string) int {
	count := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}

func runeCount(text string) int {
	return len([]rune(text))
}

func firstRuneIsPunctuation(text string) bool {
	runes := []rune(text)
	return len(runes) > 0 && unicode.IsPunct(runes[0])
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneResult(result CueResult) CueResult {
	cloned := result
	if result.Parts != nil {
		cloned.Parts = make([]SubtitlePart, len(result.Parts))
		for i, part := range result.Parts {
			cloned.Parts[i] = part
			cloned.Parts[i].Lines = cloneStrings(part.Lines)
		}
	}
	return cloned
}
