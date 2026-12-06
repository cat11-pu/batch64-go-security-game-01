package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"
)

// Errors reported while decoding path segments, folding names and comparing
// the candidate path against the root boundary.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrInvalidEncoding     = errors.New("invalid percent encoding")
	ErrControlCharacter    = errors.New("control character in path segment")
	ErrAlternateDataStream = errors.New("alternate data stream separator in path segment")
	ErrReservedName        = errors.New("reserved device name in path segment")
	ErrNameConflict        = errors.New("normalized name already registered")
	ErrSegmentBudget       = errors.New("segment length budget exhausted")
	ErrDepthBudget         = errors.New("path depth budget exhausted")
	ErrPathBudget          = errors.New("path length budget exhausted")
	ErrEscapesRoot         = errors.New("relative path escapes the base")
	ErrBadSnapshot         = errors.New("malformed path guard snapshot")
)

// PathKind tells apart a file entry from a directory entry.
type PathKind int

// Entry kinds recorded in the name table.
const (
	KindFile PathKind = iota
	KindDir
)

// PathGuardConfig carries the bounds on one segment, the segment count and the
// normalized path length. Non-positive values mean no bound.
type PathGuardConfig struct {
	MaxSegmentLength int
	MaxDepth         int
	MaxPathLength    int
}

// SegmentInfo maps one raw segment to its decoded and normalized forms.
type SegmentInfo struct {
	Original   string
	Decoded    string
	Normalized string
	Reserved   bool
	Device     string
}

// PathDecision is the audit view of one path evaluation.
type PathDecision struct {
	Original   string
	Normalized string
	Segments   []SegmentInfo
	Accepted   bool
	Registered bool
}

// PathRecord is one accepted and registered normalized path.
type PathRecord struct {
	Original   string
	Normalized string
	Kind       PathKind
	Sequence   int
}

// PathGuardStats reports evaluation and registration counters.
type PathGuardStats struct {
	Checked    uint64
	Registered uint64
	Rejected   uint64
	Reserved   uint64
	Conflicts  uint64
}

// snapshotMagic and snapshotVersion identify the on-disk snapshot envelope so
// that empty or foreign payloads are rejected as ErrBadSnapshot.
const (
	snapshotMagic   = "gsb-batch64-reserved-name-path-guard"
	snapshotVersion = 1
)

// snapshotWire is the JSON representation of the guard's durable state.
type snapshotWire struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Cfg     PathGuardConfig `json:"cfg"`
	NextSeq int             `json:"next_seq"`
	Stats   PathGuardStats  `json:"stats"`
	Records []PathRecord    `json:"records"`
}

// reservedDeviceNames maps the folded base name (the part before the first
// dot, after Unicode lower-casing and repeated trailing space/dot removal) to
// the canonical upper-case device spelling.
var reservedDeviceNames = map[string]string{
	"con": "CON", "prn": "PRN", "aux": "AUX", "nul": "NUL",
	"com1": "COM1", "com2": "COM2", "com3": "COM3", "com4": "COM4",
	"com5": "COM5", "com6": "COM6", "com7": "COM7", "com8": "COM8", "com9": "COM9",
	"lpt1": "LPT1", "lpt2": "LPT2", "lpt3": "LPT3", "lpt4": "LPT4",
	"lpt5": "LPT5", "lpt6": "LPT6", "lpt7": "LPT7", "lpt8": "LPT8", "lpt9": "LPT9",
}

// segmentItem is the internal processed form of one raw path segment.
type segmentItem struct {
	info   SegmentInfo
	folded string // Unicode lower-cased decoded segment, before tail trimming
	canon  string // folded form with trailing spaces and dots removed repeatedly
}

// ReservedNamePathGuard owns the name table, the fold and reserved name rules
// and the root boundary comparison.
type ReservedNamePathGuard struct {
	cfg     PathGuardConfig
	mu      sync.Mutex
	records map[string]PathRecord
	order   []string
	seq     int
	stats   PathGuardStats
}

// NewReservedNamePathGuard builds an empty guard with the given bounds.
func NewReservedNamePathGuard(cfg PathGuardConfig) *ReservedNamePathGuard {
	return &ReservedNamePathGuard{
		cfg:     cfg,
		records: make(map[string]PathRecord),
		order:   make([]string, 0),
	}
}

// Config returns the bounds the guard was built with.
func (g *ReservedNamePathGuard) Config() PathGuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// splitRawSegments splits a raw path on both slash and backslash separators and
// drops empty fields produced by leading, trailing or repeated separators.
func splitRawSegments(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == '/' || r == '\\'
	})
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func hexValue(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10
	default:
		return int(b-'A') + 10
	}
}

// decodePercent strictly percent-decodes one segment. A lone percent sign, a
// non-hex escape, an escape that yields a path separator, or a result that is
// not valid UTF-8 is reported as ErrInvalidEncoding.
func decodePercent(segment string) (string, error) {
	decoded := make([]byte, 0, len(segment))
	for i := 0; i < len(segment); {
		if segment[i] != '%' {
			decoded = append(decoded, segment[i])
			i++
			continue
		}
		if i+2 >= len(segment) || !isHexDigit(segment[i+1]) || !isHexDigit(segment[i+2]) {
			return "", ErrInvalidEncoding
		}
		value := byte(hexValue(segment[i+1])<<4 | hexValue(segment[i+2]))
		if value == '/' || value == '\\' {
			return "", ErrInvalidEncoding
		}
		decoded = append(decoded, value)
		i += 3
	}
	if !utf8.Valid(decoded) {
		return "", ErrInvalidEncoding
	}
	return string(decoded), nil
}

// validateDecoded rejects control characters and alternate-data-stream
// separators (a colon, whether literal or produced by decoding).
func validateDecoded(decoded string) error {
	for _, r := range decoded {
		if r < 0x20 || r == 0x7F {
			return ErrControlCharacter
		}
		if r == ':' {
			return ErrAlternateDataStream
		}
	}
	return nil
}

// trimTrailingSpaceDot repeatedly removes trailing ASCII spaces and dots until
// the segment no longer changes. Internal dots are untouched.
func trimTrailingSpaceDot(segment string) string {
	for len(segment) > 0 {
		switch segment[len(segment)-1] {
		case ' ', '.':
			segment = segment[:len(segment)-1]
		default:
			return segment
		}
	}
	return segment
}

// canonicalSegment applies the fixed fold order: Unicode lower-case first, then
// repeated trailing space/dot removal.
func canonicalSegment(decoded string) string {
	return trimTrailingSpaceDot(strings.ToLower(decoded))
}

// classifyReserved matches the folded, tail-trimmed base name (the part before
// the first dot) against the reserved device set and returns the canonical
// upper-case device spelling.
func classifyReserved(canonical string) (bool, string) {
	base := canonical
	if index := strings.IndexByte(canonical, '.'); index >= 0 {
		base = canonical[:index]
	}
	device, ok := reservedDeviceNames[base]
	return ok, device
}

// processSegments runs the per-segment decode, validation, fold and reserved
// classification pipeline and builds the audit mapping. Hard validation errors
// return the mapping accumulated so far.
func processSegments(raw string) (absolute bool, infos []SegmentInfo, items []segmentItem, err error) {
	absolute = len(raw) > 0 && (raw[0] == '/' || raw[0] == '\\')
	for _, original := range splitRawSegments(raw) {
		decoded, decodeErr := decodePercent(original)
		if decodeErr != nil {
			infos = append(infos, SegmentInfo{Original: original})
			return absolute, infos, items, decodeErr
		}
		if validateErr := validateDecoded(decoded); validateErr != nil {
			infos = append(infos, SegmentInfo{Original: original, Decoded: decoded})
			return absolute, infos, items, validateErr
		}

		folded := strings.ToLower(decoded)
		canonical := trimTrailingSpaceDot(folded)

		info := SegmentInfo{Original: original, Decoded: decoded}
		if folded == "." || folded == ".." {
			// Lexical dot operators keep their normalized spelling; tail
			// trimming must not erase the parent-climb semantics of "..".
			info.Normalized = folded
		} else {
			info.Normalized = canonical
		}
		reserved, device := classifyReserved(canonical)
		info.Reserved = reserved
		info.Device = device

		infos = append(infos, info)
		items = append(items, segmentItem{info: info, folded: folded, canon: canonical})
	}
	return absolute, infos, items, nil
}

// resolveStandalone lexically resolves dot segments. Empty and "." segments are
// discarded and ".." pops one level. For absolute paths a climb at the root is
// clamped; for relative paths a climb past the start is reported as escaped.
func resolveStandalone(items []segmentItem, absolute bool) (stack []string, escaped bool) {
	stack = make([]string, 0, len(items))
	leadingUp := 0
	for _, item := range items {
		switch item.folded {
		case ".":
			continue
		case "..":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			} else if absolute {
				// An absolute path cannot climb above its root.
			} else {
				leadingUp++
			}
			continue
		}
		if item.canon == "" {
			continue
		}
		stack = append(stack, item.canon)
	}
	return stack, leadingUp > 0
}

func joinNormalized(absolute bool, stack []string) string {
	if absolute {
		return "/" + strings.Join(stack, "/")
	}
	return strings.Join(stack, "/")
}

func splitNormalized(normalized string) []string {
	normalized = strings.TrimPrefix(normalized, "/")
	if normalized == "" {
		return nil
	}
	return strings.Split(normalized, "/")
}

// checkBudgets enforces the segment, depth and total normalized-length caps.
// A value of zero or negative disables the corresponding bound; equality with
// a positive limit is allowed.
func checkBudgets(cfg PathGuardConfig, infos []SegmentInfo, depth int, normalized string) error {
	if cfg.MaxSegmentLength > 0 {
		for _, info := range infos {
			if len(info.Normalized) > cfg.MaxSegmentLength {
				return ErrSegmentBudget
			}
		}
	}
	if cfg.MaxDepth > 0 && depth > cfg.MaxDepth {
		return ErrDepthBudget
	}
	if cfg.MaxPathLength > 0 && len(normalized) > cfg.MaxPathLength {
		return ErrPathBudget
	}
	return nil
}

// evaluate runs the full read-only judgment pipeline and assembles the audit
// decision. It never mutates guard state or counters.
func (g *ReservedNamePathGuard) evaluate(raw string) (*PathDecision, error) {
	decision := &PathDecision{Original: raw}

	absolute, infos, items, err := processSegments(raw)
	decision.Segments = infos
	if err != nil {
		return decision, err
	}

	stack, escaped := resolveStandalone(items, absolute)
	if escaped {
		return decision, ErrEscapesRoot
	}
	decision.Normalized = joinNormalized(absolute, stack)

	effectiveSegments := 0
	for _, item := range items {
		if item.folded != "." && item.folded != ".." && item.canon != "" {
			effectiveSegments++
		}
	}
	if effectiveSegments == 0 {
		return decision, ErrInvalidRequest
	}

	for _, info := range infos {
		if info.Reserved {
			return decision, ErrReservedName
		}
	}

	if err := checkBudgets(g.cfg, infos, len(infos), decision.Normalized); err != nil {
		return decision, err
	}

	decision.Accepted = true
	return decision, nil
}

// Check decodes, folds and validates one path without registering it.
func (g *ReservedNamePathGuard) Check(raw string) (PathDecision, error) {
	decision, err := g.evaluate(raw)

	g.mu.Lock()
	g.stats.Checked++
	if err != nil {
		g.stats.Rejected++
		if errors.Is(err, ErrReservedName) {
			g.stats.Reserved++
		}
	}
	g.mu.Unlock()

	return *decision, err
}

// Register validates one path and records its normalized name in the name
// table under the given kind. The table check and insert happen in one critical
// section, so concurrent registrations of the same normalized name have exactly
// one winner.
func (g *ReservedNamePathGuard) Register(raw string, kind PathKind) (PathDecision, error) {
	decision, err := g.evaluate(raw)

	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.Checked++
	if err != nil {
		g.stats.Rejected++
		if errors.Is(err, ErrReservedName) {
			g.stats.Reserved++
		}
		return *decision, err
	}

	normalized := decision.Normalized
	if _, exists := g.records[normalized]; exists {
		g.stats.Rejected++
		g.stats.Conflicts++
		decision.Accepted = false
		decision.Registered = false
		return *decision, ErrNameConflict
	}

	g.seq++
	record := PathRecord{
		Original:   raw,
		Normalized: normalized,
		Kind:       kind,
		Sequence:   g.seq,
	}
	g.records[normalized] = record
	g.order = append(g.order, normalized)

	g.stats.Registered++
	decision.Accepted = true
	decision.Registered = true
	return *decision, nil
}

// Normalize returns the folded path with slash separators after the same
// decode, fold, tail-trim and lexical resolution rules as Check.
func (g *ReservedNamePathGuard) Normalize(raw string) (string, error) {
	decision, err := g.evaluate(raw)
	if err != nil {
		return "", err
	}
	return decision.Normalized, nil
}

// IsReservedSegment reports whether one segment names a reserved device and
// returns the canonical device spelling. This helper is stateless and does not
// touch statistics.
func (g *ReservedNamePathGuard) IsReservedSegment(segment string) (bool, string) {
	return classifyReserved(canonicalSegment(segment))
}

// WithinRoot reports whether the candidate stays inside the root when both are
// normalized and compared segment by segment. Equality and a root segment
// prefix count as inside; a string-prefix lookalike such as /srv/appendix
// against /srv/app does not.
func (g *ReservedNamePathGuard) WithinRoot(root, candidate string) (bool, error) {
	rootAbsolute, _, rootItems, err := processSegments(root)
	if err != nil {
		return false, err
	}
	candidateAbsolute, _, candidateItems, err := processSegments(candidate)
	if err != nil {
		return false, err
	}
	if !rootAbsolute || !candidateAbsolute {
		return false, ErrInvalidRequest
	}

	rootStack, _ := resolveStandalone(rootItems, true)
	candidateStack, _ := resolveStandalone(candidateItems, true)

	if len(candidateStack) < len(rootStack) {
		return false, nil
	}
	for index := range rootStack {
		if candidateStack[index] != rootStack[index] {
			return false, nil
		}
	}
	return true, nil
}

// ResolveRelative resolves the relative target against the absolute base using
// lexical dot-segment rules and rejects targets that climb above the base.
func (g *ReservedNamePathGuard) ResolveRelative(base, target string) (string, error) {
	baseAbsolute, _, baseItems, err := processSegments(base)
	if err != nil {
		return "", err
	}
	if !baseAbsolute {
		return "", ErrInvalidRequest
	}
	baseStack, _ := resolveStandalone(baseItems, true)

	targetAbsolute, _, targetItems, err := processSegments(target)
	if err != nil {
		return "", err
	}
	if targetAbsolute {
		stack, _ := resolveStandalone(targetItems, true)
		return joinNormalized(true, stack), nil
	}

	stack := append(make([]string, 0, len(baseStack)+len(targetItems)), baseStack...)
	floor := len(baseStack)
	for _, item := range targetItems {
		switch item.folded {
		case ".":
			continue
		case "..":
			if len(stack) > floor {
				stack = stack[:len(stack)-1]
			} else {
				return "", ErrEscapesRoot
			}
			continue
		}
		if item.canon == "" {
			continue
		}
		stack = append(stack, item.canon)
	}
	return "/" + strings.Join(stack, "/"), nil
}

// Lookup returns the record of one registered path after normalizing the
// query with the same rules used at registration.
func (g *ReservedNamePathGuard) Lookup(raw string) (PathRecord, bool) {
	decision, err := g.evaluate(raw)
	if err != nil {
		return PathRecord{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.records[decision.Normalized]
	return record, ok
}

// Stats reports evaluation and registration counters.
func (g *ReservedNamePathGuard) Stats() PathGuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// ResetStats clears all counters without touching the name table.
func (g *ReservedNamePathGuard) ResetStats() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats = PathGuardStats{}
}

// Snapshot exports the config, name table, sequence counter and statistics.
func (g *ReservedNamePathGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	wire := snapshotWire{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Cfg:     g.cfg,
		NextSeq: g.seq,
		Stats:   g.stats,
		Records: make([]PathRecord, 0, len(g.order)),
	}
	for _, normalized := range g.order {
		wire.Records = append(wire.Records, g.records[normalized])
	}
	data, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. An empty or
// unrecognizable payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (g *ReservedNamePathGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var wire snapshotWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return ErrBadSnapshot
	}
	if wire.Magic != snapshotMagic || wire.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	records := make(map[string]PathRecord, len(wire.Records))
	order := make([]string, 0, len(wire.Records))
	maxSequence := 0
	for _, record := range wire.Records {
		if record.Normalized == "" || record.Sequence <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := records[record.Normalized]; duplicate {
			return ErrBadSnapshot
		}
		records[record.Normalized] = record
		order = append(order, record.Normalized)
		if record.Sequence > maxSequence {
			maxSequence = record.Sequence
		}
	}
	if wire.NextSeq < maxSequence {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = wire.Cfg
	g.stats = wire.Stats
	g.seq = wire.NextSeq
	g.records = records
	g.order = order
	return nil
}
