package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering frames and while sharpening luma tiles.
var (
	ErrInvalidConfig = errors.New("invalid sharpener config")
	ErrInvalidFrame  = errors.New("invalid frame")
	ErrFrameExists   = errors.New("frame already registered")
	ErrFrameNotFound = errors.New("frame not found")
	ErrBadSnapshot   = errors.New("malformed sharpener snapshot")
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
	frame          SharpenFrame
	source         []uint8
	result         []uint8
	cursor         int
	processedTiles int
	skippedTiles   int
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

// RegisterFrame validates and stores one frame together with its read-only
// luma source copy.
func (s *EdgeAwareSharpener) RegisterFrame(frame SharpenFrame) error {
	return errNotImplemented
}

// SharpenFrame processes tiles from the frame cursor until the tile budget is
// spent or every tile has been visited.
func (s *EdgeAwareSharpener) SharpenFrame(frameID string) (SharpenResult, error) {
	return SharpenResult{}, errNotImplemented
}

// FrameLuma returns a copy of the current luma plane of one frame.
func (s *EdgeAwareSharpener) FrameLuma(frameID string) ([]uint8, error) {
	return nil, errNotImplemented
}

// FrameChroma returns copies of the two chroma planes of one frame.
func (s *EdgeAwareSharpener) FrameChroma(frameID string) ([]uint8, []uint8, error) {
	return nil, nil, errNotImplemented
}

// FrameProgress reports the tile cursor, skipped tiles and remaining budget of
// one frame.
func (s *EdgeAwareSharpener) FrameProgress(frameID string) (TileProgress, error) {
	return TileProgress{}, errNotImplemented
}

// Stats reports registered frames and sharpening counters.
func (s *EdgeAwareSharpener) Stats() SharpenStats {
	return SharpenStats{}
}

// Snapshot exports every frame with its luma source, result plane, tile
// cursor, counters and remaining budget.
func (s *EdgeAwareSharpener) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sharpener state from a snapshot.
func (s *EdgeAwareSharpener) Restore(data []byte) error {
	return errNotImplemented
}
