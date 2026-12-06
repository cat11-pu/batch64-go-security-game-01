package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering frames and while converting frame alpha
// modes.
var (
	ErrInvalidFrame  = errors.New("invalid frame")
	ErrFrameExists   = errors.New("frame already registered")
	ErrFrameNotFound = errors.New("frame not found")
	ErrBadSnapshot   = errors.New("malformed converter snapshot")
)

// AlphaMode identifies how the colour channels of a frame relate to its alpha
// channel.
type AlphaMode int

const (
	// AlphaStraight stores colour channels independent of alpha.
	AlphaStraight AlphaMode = iota
	// AlphaPremultiplied stores colour channels already scaled by alpha.
	AlphaPremultiplied
)

// String returns the mode name.
func (m AlphaMode) String() string {
	switch m {
	case AlphaStraight:
		return "straight"
	case AlphaPremultiplied:
		return "premultiplied"
	default:
		return "unknown"
	}
}

func (m AlphaMode) valid() bool {
	return m == AlphaStraight || m == AlphaPremultiplied
}

// Pixel is one frame pixel with eight-bit colour and alpha channels.
type Pixel struct {
	R uint8
	G uint8
	B uint8
	A uint8
}

// Frame is one registered video frame together with its current storage mode
// and declared target mode.
type Frame struct {
	ID     string
	Width  int
	Height int
	Mode   AlphaMode
	Target AlphaMode
	Pixels []Pixel
}

// AlphaConverterConfig bounds how many pixels one frame may convert over its
// whole lifetime. The budget is granted at registration and never refilled.
type AlphaConverterConfig struct {
	MaxPixelsPerFrame int
}

// FrameConversion reports one ConvertFrame call.
type FrameConversion struct {
	FrameID         string
	From            AlphaMode
	To              AlphaMode
	ConvertedRows   int
	SkippedRows     int
	ConvertedPixels int
	RemainingBudget int
	BudgetExhausted bool
	Mode            AlphaMode
}

// AlphaConverterStats reports registry-wide conversion counters.
type AlphaConverterStats struct {
	Frames          int
	ConvertedFrames int
	ConvertedPixels int
	ExhaustedFrames int
}

type frameState struct {
	frame         Frame
	budget        int
	convertedRows int
	exhausted     bool
}

// AlphaPremultiplyConverter owns registered frames, their per-frame pixel
// budgets and their alpha mode markers.
type AlphaPremultiplyConverter struct {
	cfg    AlphaConverterConfig
	mu     sync.Mutex
	frames map[string]*frameState
	stats  AlphaConverterStats
}

// NewAlphaPremultiplyConverter builds an empty converter with the given
// per-frame pixel budget.
func NewAlphaPremultiplyConverter(cfg AlphaConverterConfig) *AlphaPremultiplyConverter {
	return &AlphaPremultiplyConverter{cfg: cfg, frames: make(map[string]*frameState)}
}

// Config returns the limits the converter was built with.
func (c *AlphaPremultiplyConverter) Config() AlphaConverterConfig {
	return c.cfg
}

// RegisterFrame validates and stores one frame, granting it the full pixel
// budget.
func (c *AlphaPremultiplyConverter) RegisterFrame(frame Frame) error {
	return errNotImplemented
}

// ConvertFrame converts the remaining rows of one frame towards its declared
// target mode while the frame budget lasts.
func (c *AlphaPremultiplyConverter) ConvertFrame(frameID string) (FrameConversion, error) {
	return FrameConversion{}, errNotImplemented
}

// FrameMode returns the current alpha mode marker of one frame.
func (c *AlphaPremultiplyConverter) FrameMode(frameID string) (AlphaMode, bool) {
	return 0, false
}

// FramePixels returns a copy of the current pixels of one frame.
func (c *AlphaPremultiplyConverter) FramePixels(frameID string) ([]Pixel, error) {
	return nil, errNotImplemented
}

// PendingRows returns how many rows of one frame still differ from its target
// mode.
func (c *AlphaPremultiplyConverter) PendingRows(frameID string) (int, error) {
	return 0, errNotImplemented
}

// RemainingBudget returns the unconsumed pixel budget of one frame.
func (c *AlphaPremultiplyConverter) RemainingBudget(frameID string) int {
	return 0
}

// Stats reports registered frames and conversion counters.
func (c *AlphaPremultiplyConverter) Stats() AlphaConverterStats {
	return AlphaConverterStats{}
}

// Snapshot exports every frame together with its mode markers, pixels,
// remaining budget and converted row cursor.
func (c *AlphaPremultiplyConverter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole converter state from a snapshot.
func (c *AlphaPremultiplyConverter) Restore(data []byte) error {
	return errNotImplemented
}
