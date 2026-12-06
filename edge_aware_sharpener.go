package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering frames and while sharpening luma tiles.
var (
	ErrInvalidConfig = errors.New("invalid sharpener config")
	ErrInvalidFrame  = errors.New("invalid frame")
	ErrFrameExists   = errors.New("frame already registered")
	ErrFrameNotFound = errors.New("frame not found")
	ErrBadSnapshot   = errors.New("malformed sharpener snapshot")
)

const (
	snapshotMagic   = "gsb-edge-aware-sharpener"
	snapshotVersion = 1
)

// SharpenConfig carries the local-contrast threshold, the strength percentage,
// the tile geometry and the two per-frame tile budgets.
type SharpenConfig struct {
	Strength         int
	Threshold        int
	TileWidth        int
	TileHeight       int
	MaxTilesPerFrame int
	MaxPixelsPerTile int
}

// SharpenFrame is one registered frame with a luma plane and two chroma
// planes of equal size.
type SharpenFrame struct {
	ID      string
	Width   int
	Height  int
	Luma    []uint8
	ChromaU []uint8
	ChromaV []uint8
}

// SharpenResult reports one SharpenFrame call.
type SharpenResult struct {
	FrameID         string
	ProcessedTiles  int
	SkippedTiles    int
	SharpenedPixels int
	Done            bool
}

// TileProgress reports the tile cursor and the remaining tile budget of one
// frame.
type TileProgress struct {
	FrameID             string
	TotalTiles          int
	ProcessedTiles      int
	SkippedTiles        int
	Cursor              int
	RemainingTileBudget int
	Done                bool
}

// SharpenStats reports registry-wide sharpening counters.
type SharpenStats struct {
	Frames          int
	CompletedFrames int
	ProcessedTiles  int
	SkippedTiles    int
	SharpenedPixels int
}

type sharpenState struct {
	id             string
	width          int
	height         int
	source         []uint8
	result         []uint8
	chromaU        []uint8
	chromaV        []uint8
	cursor         int
	processedTiles int
	skippedTiles   int
	remaining      int
	done           bool
}

// EdgeAwareSharpener owns registered frames and their per-frame tile cursors
// and budgets.
type EdgeAwareSharpener struct {
	cfg    SharpenConfig
	mu     sync.Mutex
	frames map[string]*sharpenState
	stats  SharpenStats
}

// NewEdgeAwareSharpener builds an empty sharpener with the given config.
func NewEdgeAwareSharpener(cfg SharpenConfig) *EdgeAwareSharpener {
	return &EdgeAwareSharpener{cfg: cfg, frames: make(map[string]*sharpenState)}
}

// Config returns the limits the sharpener was built with.
func (s *EdgeAwareSharpener) Config() SharpenConfig {
	return s.cfg
}

func validConfig(cfg SharpenConfig) bool {
	return cfg.Strength >= 0 &&
		cfg.Threshold >= 0 &&
		cfg.TileWidth > 0 &&
		cfg.TileHeight > 0 &&
		cfg.MaxTilesPerFrame > 0 &&
		cfg.MaxPixelsPerTile > 0
}

func maxInt() int {
	return int(^uint(0) >> 1)
}

func frameSize(width, height int) (int, bool) {
	if width <= 0 || height <= 0 {
		return 0, false
	}
	if width > maxInt()/height {
		return 0, false
	}
	return width * height, true
}

func cloneBytes(src []uint8) []uint8 {
	if src == nil {
		return nil
	}
	dst := make([]uint8, len(src))
	copy(dst, src)
	return dst
}

func tileGrid(width, height, tileWidth, tileHeight int) (int, int, int) {
	cols := (width-1)/tileWidth + 1
	rows := (height-1)/tileHeight + 1
	return cols, rows, cols * rows
}

// RegisterFrame validates and stores one frame together with its read-only
// luma source copy.
func (s *EdgeAwareSharpener) RegisterFrame(frame SharpenFrame) error {
	if !validConfig(s.cfg) {
		return ErrInvalidConfig
	}
	if strings.TrimSpace(frame.ID) == "" {
		return ErrInvalidFrame
	}
	size, ok := frameSize(frame.Width, frame.Height)
	if !ok || len(frame.Luma) != size || len(frame.ChromaU) != size || len(frame.ChromaV) != size {
		return ErrInvalidFrame
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.frames[frame.ID]; exists {
		return ErrFrameExists
	}

	source := cloneBytes(frame.Luma)
	state := &sharpenState{
		id:        frame.ID,
		width:     frame.Width,
		height:    frame.Height,
		source:    source,
		result:    cloneBytes(source),
		chromaU:   cloneBytes(frame.ChromaU),
		chromaV:   cloneBytes(frame.ChromaV),
		remaining: s.cfg.MaxTilesPerFrame,
	}
	s.frames[frame.ID] = state
	s.stats.Frames++
	return nil
}

func (s *EdgeAwareSharpener) processTile(st *sharpenState, tileIndex int) int {
	cols, _, _ := tileGrid(st.width, st.height, s.cfg.TileWidth, s.cfg.TileHeight)
	row := tileIndex / cols
	col := tileIndex % cols

	x0 := col * s.cfg.TileWidth
	y0 := row * s.cfg.TileHeight
	x1 := x0 + s.cfg.TileWidth
	if x1 > st.width {
		x1 = st.width
	}
	y1 := y0 + s.cfg.TileHeight
	if y1 > st.height {
		y1 = st.height
	}

	changed := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if x == 0 || y == 0 || x == st.width-1 || y == st.height-1 {
				continue
			}

			idx := y*st.width + x
			center := int(st.source[idx])
			up := int(st.source[idx-st.width])
			down := int(st.source[idx+st.width])
			left := int(st.source[idx-1])
			right := int(st.source[idx+1])

			laplacian := 4*center - (up + down + left + right)
			minFive, maxFive := center, center
			for _, value := range [...]int{up, down, left, right} {
				if value < minFive {
					minFive = value
				}
				if value > maxFive {
					maxFive = value
				}
			}

			if maxFive-minFive <= s.cfg.Threshold {
				continue
			}

			delta := int(int64(laplacian) * int64(s.cfg.Strength) / 100)
			if delta == 0 {
				continue
			}

			neighborMin, neighborMax := up, up
			for _, value := range [...]int{down, left, right} {
				if value < neighborMin {
					neighborMin = value
				}
				if value > neighborMax {
					neighborMax = value
				}
			}
			value := center + delta
			if value < neighborMin {
				value = neighborMin
			} else if value > neighborMax {
				value = neighborMax
			}

			if value == int(st.result[idx]) {
				continue
			}
			st.result[idx] = uint8(value)
			changed++
		}
	}
	return changed
}

// SharpenFrame processes tiles from the frame cursor until the tile budget is
// spent or every tile has been visited.
func (s *EdgeAwareSharpener) SharpenFrame(frameID string) (SharpenResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, ok := s.frames[frameID]
	if !ok {
		return SharpenResult{}, ErrFrameNotFound
	}

	result := SharpenResult{FrameID: frameID, Done: st.done}
	if st.done {
		return result, nil
	}

	_, _, total := tileGrid(st.width, st.height, s.cfg.TileWidth, s.cfg.TileHeight)
	budget := s.cfg.MaxTilesPerFrame
	for st.cursor < total && budget > 0 {
		tileIndex := st.cursor
		cols, _, _ := tileGrid(st.width, st.height, s.cfg.TileWidth, s.cfg.TileHeight)
		row := tileIndex / cols
		col := tileIndex % cols

		x0 := col * s.cfg.TileWidth
		y0 := row * s.cfg.TileHeight
		x1 := x0 + s.cfg.TileWidth
		if x1 > st.width {
			x1 = st.width
		}
		y1 := y0 + s.cfg.TileHeight
		if y1 > st.height {
			y1 = st.height
		}
		pixels := (x1 - x0) * (y1 - y0)

		if pixels > s.cfg.MaxPixelsPerTile {
			st.cursor++
			st.skippedTiles++
			result.SkippedTiles++
			s.stats.SkippedTiles++
			continue
		}

		changed := s.processTile(st, st.cursor)
		st.cursor++
		st.processedTiles++
		result.ProcessedTiles++
		result.SharpenedPixels += changed
		s.stats.ProcessedTiles++
		s.stats.SharpenedPixels += changed
		budget--
	}

	st.remaining = budget
	if st.cursor >= total {
		st.done = true
		s.stats.CompletedFrames++
	}
	result.Done = st.done
	return result, nil
}

// FrameLuma returns a copy of the current luma plane of one frame.
func (s *EdgeAwareSharpener) FrameLuma(frameID string) ([]uint8, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, ok := s.frames[frameID]
	if !ok {
		return nil, ErrFrameNotFound
	}
	return cloneBytes(st.result), nil
}

// FrameChroma returns copies of the two chroma planes of one frame.
func (s *EdgeAwareSharpener) FrameChroma(frameID string) ([]uint8, []uint8, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, ok := s.frames[frameID]
	if !ok {
		return nil, nil, ErrFrameNotFound
	}
	return cloneBytes(st.chromaU), cloneBytes(st.chromaV), nil
}

// FrameProgress reports the tile cursor, skipped tiles and remaining budget of
// one frame.
func (s *EdgeAwareSharpener) FrameProgress(frameID string) (TileProgress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, ok := s.frames[frameID]
	if !ok {
		return TileProgress{}, ErrFrameNotFound
	}
	_, _, total := tileGrid(st.width, st.height, s.cfg.TileWidth, s.cfg.TileHeight)
	return TileProgress{
		FrameID:             frameID,
		TotalTiles:          total,
		ProcessedTiles:      st.processedTiles,
		SkippedTiles:        st.skippedTiles,
		Cursor:              st.cursor,
		RemainingTileBudget: st.remaining,
		Done:                st.done,
	}, nil
}

// Stats reports registered frames and sharpening counters.
func (s *EdgeAwareSharpener) Stats() SharpenStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

type snapshotFrame struct {
	ID             string  `json:"id"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	Source         []uint8 `json:"source"`
	Result         []uint8 `json:"result"`
	ChromaU        []uint8 `json:"chromaU"`
	ChromaV        []uint8 `json:"chromaV"`
	Cursor         int     `json:"cursor"`
	ProcessedTiles int     `json:"processedTiles"`
	SkippedTiles   int     `json:"skippedTiles"`
	Remaining      int     `json:"remaining"`
	Done           bool    `json:"done"`
}

type snapshotDocument struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Config  SharpenConfig   `json:"config"`
	Frames  []snapshotFrame `json:"frames"`
}

// Snapshot exports every frame with its luma source, result plane, tile
// cursor, counters and remaining budget.
func (s *EdgeAwareSharpener) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.frames))
	for id := range s.frames {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	doc := snapshotDocument{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  s.cfg,
		Frames:  make([]snapshotFrame, 0, len(ids)),
	}
	for _, id := range ids {
		st := s.frames[id]
		doc.Frames = append(doc.Frames, snapshotFrame{
			ID:             id,
			Width:          st.width,
			Height:         st.height,
			Source:         cloneBytes(st.source),
			Result:         cloneBytes(st.result),
			ChromaU:        cloneBytes(st.chromaU),
			ChromaV:        cloneBytes(st.chromaV),
			Cursor:         st.cursor,
			ProcessedTiles: st.processedTiles,
			SkippedTiles:   st.skippedTiles,
			Remaining:      st.remaining,
			Done:           st.done,
		})
	}
	return json.Marshal(doc)
}

func (s *EdgeAwareSharpener) restoreSnapshot(doc snapshotDocument) error {
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion || !validConfig(doc.Config) {
		return ErrBadSnapshot
	}

	frames := make(map[string]*sharpenState, len(doc.Frames))
	stats := SharpenStats{Frames: len(doc.Frames)}
	for _, sf := range doc.Frames {
		if strings.TrimSpace(sf.ID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := frames[sf.ID]; exists {
			return ErrBadSnapshot
		}

		size, ok := frameSize(sf.Width, sf.Height)
		if !ok ||
			len(sf.Source) != size ||
			len(sf.Result) != size ||
			len(sf.ChromaU) != size ||
			len(sf.ChromaV) != size {
			return ErrBadSnapshot
		}

		_, _, total := tileGrid(sf.Width, sf.Height, doc.Config.TileWidth, doc.Config.TileHeight)
		if sf.Cursor < 0 || sf.Cursor > total ||
			sf.ProcessedTiles < 0 || sf.SkippedTiles < 0 ||
			sf.Cursor != sf.ProcessedTiles+sf.SkippedTiles ||
			sf.Remaining < 0 || sf.Remaining > doc.Config.MaxTilesPerFrame ||
			sf.Done != (sf.Cursor == total) {
			return ErrBadSnapshot
		}

		source := cloneBytes(sf.Source)
		result := cloneBytes(sf.Result)
		st := &sharpenState{
			id:             sf.ID,
			width:          sf.Width,
			height:         sf.Height,
			source:         source,
			result:         result,
			chromaU:        cloneBytes(sf.ChromaU),
			chromaV:        cloneBytes(sf.ChromaV),
			cursor:         sf.Cursor,
			processedTiles: sf.ProcessedTiles,
			skippedTiles:   sf.SkippedTiles,
			remaining:      sf.Remaining,
			done:           sf.Done,
		}
		frames[sf.ID] = st

		stats.ProcessedTiles += st.processedTiles
		stats.SkippedTiles += st.skippedTiles
		if st.done {
			stats.CompletedFrames++
		}
		for i := range source {
			if source[i] != result[i] {
				stats.SharpenedPixels++
			}
		}
	}

	s.cfg = doc.Config
	s.frames = frames
	s.stats = stats
	return nil
}

// Restore replaces the whole sharpener state from a snapshot.
func (s *EdgeAwareSharpener) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restoreSnapshot(doc)
}
