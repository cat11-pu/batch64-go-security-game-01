package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering frames and while converting frame alpha
// modes.
var (
	ErrInvalidFrame  = errors.New("invalid frame")
	ErrFrameExists   = errors.New("frame already registered")
	ErrFrameNotFound = errors.New("frame not found")
	ErrBadSnapshot   = errors.New("malformed converter snapshot")
)

const snapshotVersion = 1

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
	id            string
	width         int
	height        int
	sourceMode    AlphaMode
	targetMode    AlphaMode
	mode          AlphaMode
	pixels        []Pixel
	sourcePixels  []Pixel
	budget        int
	convertedRows int
	completed     bool
	exhausted     bool
}

type snapshotFile struct {
	Version int                  `json:"version"`
	Stats   AlphaConverterStats  `json:"stats"`
	Frames  []snapshotFrameState `json:"frames"`
}

type snapshotFrameState struct {
	ID            string    `json:"id"`
	Width         int       `json:"width"`
	Height        int       `json:"height"`
	SourceMode    AlphaMode `json:"source_mode"`
	TargetMode    AlphaMode `json:"target_mode"`
	Mode          AlphaMode `json:"mode"`
	Pixels        []Pixel   `json:"pixels"`
	SourcePixels  []Pixel   `json:"source_pixels,omitempty"`
	Budget        int       `json:"budget"`
	ConvertedRows int       `json:"converted_rows"`
	Completed     bool      `json:"completed"`
	Exhausted     bool      `json:"exhausted"`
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
	if err := validateFrame(frame); err != nil {
		return err
	}

	pixels := clonePixels(frame.Pixels)
	budget := c.cfg.MaxPixelsPerFrame
	if budget < 0 {
		budget = 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.frames[frame.ID]; exists {
		return ErrFrameExists
	}

	c.frames[frame.ID] = &frameState{
		id:           frame.ID,
		width:        frame.Width,
		height:       frame.Height,
		sourceMode:   frame.Mode,
		targetMode:   frame.Target,
		mode:         frame.Mode,
		pixels:       pixels,
		sourcePixels: clonePixels(pixels),
		budget:       budget,
		completed:    frame.Mode == frame.Target,
	}
	c.stats.Frames++
	return nil
}

// ConvertFrame converts the remaining rows of one frame towards its declared
// target mode while the frame budget lasts.
func (c *AlphaPremultiplyConverter) ConvertFrame(frameID string) (FrameConversion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, exists := c.frames[frameID]
	if !exists {
		return FrameConversion{}, ErrFrameNotFound
	}

	result := FrameConversion{
		FrameID:         frameID,
		From:            state.sourceMode,
		To:              state.targetMode,
		RemainingBudget: state.budget,
		Mode:            state.mode,
	}

	if state.completed {
		return result, nil
	}

	rowPixels := state.width
	for state.convertedRows < state.height {
		if state.budget < rowPixels {
			result.SkippedRows = state.height - state.convertedRows
			if !state.exhausted {
				state.exhausted = true
				c.stats.ExhaustedFrames++
			}
			break
		}

		convertRow(state, state.convertedRows)
		state.convertedRows++
		state.budget -= rowPixels
		result.ConvertedRows++
		result.ConvertedPixels += rowPixels
		c.stats.ConvertedPixels += rowPixels
	}

	if state.convertedRows == state.height {
		state.completed = true
		state.mode = state.targetMode
		c.stats.ConvertedFrames++
	}

	result.RemainingBudget = state.budget
	result.BudgetExhausted = !state.completed
	result.Mode = state.mode
	return result, nil
}

// FrameMode returns the current alpha mode marker of one frame.
func (c *AlphaPremultiplyConverter) FrameMode(frameID string) (AlphaMode, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, exists := c.frames[frameID]
	if !exists {
		return AlphaStraight, false
	}
	return state.mode, true
}

// FramePixels returns a copy of the current pixels of one frame.
func (c *AlphaPremultiplyConverter) FramePixels(frameID string) ([]Pixel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, exists := c.frames[frameID]
	if !exists {
		return nil, ErrFrameNotFound
	}
	return clonePixels(state.pixels), nil
}

// PendingRows returns how many rows of one frame still differ from its target
// mode.
func (c *AlphaPremultiplyConverter) PendingRows(frameID string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, exists := c.frames[frameID]
	if !exists {
		return 0, ErrFrameNotFound
	}
	if state.completed {
		return 0, nil
	}
	return state.height - state.convertedRows, nil
}

// RemainingBudget returns the unconsumed pixel budget of one frame.
func (c *AlphaPremultiplyConverter) RemainingBudget(frameID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, exists := c.frames[frameID]
	if !exists {
		return 0
	}
	return state.budget
}

// Stats reports registered frames and conversion counters.
func (c *AlphaPremultiplyConverter) Stats() AlphaConverterStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Snapshot exports every frame together with its mode markers, pixels,
// remaining budget and converted row cursor.
func (c *AlphaPremultiplyConverter) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := snapshotFile{
		Version: snapshotVersion,
		Stats:   c.stats,
		Frames:  make([]snapshotFrameState, 0, len(c.frames)),
	}

	for _, state := range c.frames {
		snapshot.Frames = append(snapshot.Frames, snapshotFrameState{
			ID:            state.id,
			Width:         state.width,
			Height:        state.height,
			SourceMode:    state.sourceMode,
			TargetMode:    state.targetMode,
			Mode:          state.mode,
			Pixels:        clonePixels(state.pixels),
			SourcePixels:  clonePixels(state.sourcePixels),
			Budget:        state.budget,
			ConvertedRows: state.convertedRows,
			Completed:     state.completed,
			Exhausted:     state.exhausted,
		})
	}

	sort.Slice(snapshot.Frames, func(i, j int) bool {
		return snapshot.Frames[i].ID < snapshot.Frames[j].ID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole converter state from a snapshot.
func (c *AlphaPremultiplyConverter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	frames := make(map[string]*frameState, len(snapshot.Frames))
	for _, recorded := range snapshot.Frames {
		pixels := clonePixels(recorded.Pixels)
		sourcePixels := clonePixels(recorded.SourcePixels)
		if len(sourcePixels) == 0 {
			sourcePixels = clonePixels(pixels)
		}

		frames[recorded.ID] = &frameState{
			id:            recorded.ID,
			width:         recorded.Width,
			height:        recorded.Height,
			sourceMode:    recorded.SourceMode,
			targetMode:    recorded.TargetMode,
			mode:          recorded.Mode,
			pixels:        pixels,
			sourcePixels:  sourcePixels,
			budget:        recorded.Budget,
			convertedRows: recorded.ConvertedRows,
			completed:     recorded.Completed,
			exhausted:     recorded.Exhausted,
		}
	}

	c.mu.Lock()
	c.frames = frames
	c.stats = snapshot.Stats
	c.mu.Unlock()
	return nil
}

func validateFrame(frame Frame) error {
	if strings.TrimSpace(frame.ID) == "" {
		return ErrInvalidFrame
	}
	if frame.Width <= 0 || frame.Height <= 0 {
		return ErrInvalidFrame
	}
	if len(frame.Pixels) != frame.Width*frame.Height {
		return ErrInvalidFrame
	}
	if !frame.Mode.valid() || !frame.Target.valid() {
		return ErrInvalidFrame
	}
	return nil
}

func validateSnapshot(snapshot *snapshotFile) error {
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	stats := snapshot.Stats
	if stats.Frames < 0 || stats.ConvertedFrames < 0 || stats.ConvertedPixels < 0 || stats.ExhaustedFrames < 0 {
		return ErrBadSnapshot
	}
	if stats.Frames != len(snapshot.Frames) {
		return ErrBadSnapshot
	}

	seenIDs := make(map[string]struct{}, len(snapshot.Frames))
	for _, recorded := range snapshot.Frames {
		if strings.TrimSpace(recorded.ID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := seenIDs[recorded.ID]; exists {
			return ErrBadSnapshot
		}
		seenIDs[recorded.ID] = struct{}{}

		if recorded.Width <= 0 || recorded.Height <= 0 {
			return ErrBadSnapshot
		}
		pixelCount := recorded.Width * recorded.Height
		if len(recorded.Pixels) != pixelCount {
			return ErrBadSnapshot
		}
		if len(recorded.SourcePixels) != 0 && len(recorded.SourcePixels) != pixelCount {
			return ErrBadSnapshot
		}
		if !recorded.SourceMode.valid() || !recorded.TargetMode.valid() || !recorded.Mode.valid() {
			return ErrBadSnapshot
		}
		if recorded.Budget < 0 || recorded.ConvertedRows < 0 || recorded.ConvertedRows > recorded.Height {
			return ErrBadSnapshot
		}

		completed := recorded.ConvertedRows == recorded.Height || recorded.SourceMode == recorded.TargetMode
		if recorded.Completed != completed {
			return ErrBadSnapshot
		}
		if completed {
			if recorded.Mode != recorded.TargetMode {
				return ErrBadSnapshot
			}
		} else if recorded.Mode != recorded.SourceMode {
			return ErrBadSnapshot
		}
	}

	return nil
}

func clonePixels(pixels []Pixel) []Pixel {
	if pixels == nil {
		return nil
	}
	cloned := make([]Pixel, len(pixels))
	copy(cloned, pixels)
	return cloned
}

func convertRow(state *frameState, row int) {
	offset := row * state.width
	source := state.sourcePixels
	destination := state.pixels

	if state.sourceMode == AlphaStraight && state.targetMode == AlphaPremultiplied {
		for x := 0; x < state.width; x++ {
			index := offset + x
			pixel := source[index]
			destination[index] = Pixel{
				R: scaleChannel(pixel.R, pixel.A, true),
				G: scaleChannel(pixel.G, pixel.A, true),
				B: scaleChannel(pixel.B, pixel.A, true),
				A: pixel.A,
			}
		}
		return
	}

	for x := 0; x < state.width; x++ {
		index := offset + x
		pixel := source[index]
		if pixel.A != 0 {
			destination[index] = Pixel{
				R: scaleChannel(pixel.R, pixel.A, false),
				G: scaleChannel(pixel.G, pixel.A, false),
				B: scaleChannel(pixel.B, pixel.A, false),
				A: pixel.A,
			}
			continue
		}

		r, g, b := fallbackNeighborColor(source, state.width, state.height, x, row)
		destination[index] = Pixel{R: r, G: g, B: b, A: 0}
	}
}

func scaleChannel(channel uint8, alpha uint8, premultiply bool) uint8 {
	var numerator uint32
	var denominator uint32
	if premultiply {
		numerator = uint32(channel) * uint32(alpha)
		denominator = 255
	} else {
		numerator = uint32(channel) * 255
		denominator = uint32(alpha)
	}

	scaled := (2*numerator + denominator) / (2 * denominator)
	if scaled > 255 {
		return 255
	}
	return uint8(scaled)
}

func fallbackNeighborColor(pixels []Pixel, width, height, x, y int) (uint8, uint8, uint8) {
	if y > 0 {
		neighbor := pixels[(y-1)*width+x]
		if neighbor.A != 0 {
			return neighbor.R, neighbor.G, neighbor.B
		}
	}
	if x+1 < width {
		neighbor := pixels[y*width+x+1]
		if neighbor.A != 0 {
			return neighbor.R, neighbor.G, neighbor.B
		}
	}
	if y+1 < height {
		neighbor := pixels[(y+1)*width+x]
		if neighbor.A != 0 {
			return neighbor.R, neighbor.G, neighbor.B
		}
	}
	if x > 0 {
		neighbor := pixels[y*width+x-1]
		if neighbor.A != 0 {
			return neighbor.R, neighbor.G, neighbor.B
		}
	}
	return 0, 0, 0
}
