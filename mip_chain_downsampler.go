package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while building the mip chain of one texture.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid mip chain config")
	ErrSourceMissing   = errors.New("source layer missing")
	ErrPixelCount      = errors.New("pixel count does not match dimensions")
	ErrLevelLimit      = errors.New("mip level limit reached")
	ErrPixelBudget     = errors.New("mip pixel budget exhausted")
	ErrLevelOpen       = errors.New("a level is already being generated")
	ErrNoOpenLevel     = errors.New("no level is being generated")
	ErrLevelUndefined  = errors.New("mip level not generated")
	ErrPixelUndefined  = errors.New("mip pixel not written")
	ErrPixelOutOfRange = errors.New("mip pixel out of range")
	ErrBadSnapshot     = errors.New("malformed mip chain snapshot")
)

// MipChainConfig carries the level and pixel budgets and the colour space mark.
type MipChainConfig struct {
	MaxLevels      int
	MaxTotalPixels int
	SRGB           bool
}

// MipPixel is one colour sample of a layer.
type MipPixel struct {
	R float64
	G float64
	B float64
	A float64
}

// LayerInfo describes one generated layer.
type LayerInfo struct {
	Level    int
	Width    int
	Height   int
	Pixels   int
	Complete bool
}

// MipStats reports generated layers and the row cursor of the open layer.
type MipStats struct {
	Levels          int
	GeneratedPixels int
	BudgetRemaining int
	OpenLevel       int
	OpenRow         int
}

// MipChainDownsampler generates the mip chain of one texture level by level
// with a box filter and tracks the row cursor of the open layer.
type MipChainDownsampler struct {
	cfg MipChainConfig
}

// NewMipChainDownsampler builds an empty downsampler with the given budgets.
func NewMipChainDownsampler(cfg MipChainConfig) *MipChainDownsampler {
	return &MipChainDownsampler{cfg: cfg}
}

// Config returns the configuration the downsampler was built with.
func (d *MipChainDownsampler) Config() MipChainConfig {
	return d.cfg
}

// SetSource installs the source layer and drops any generated chain.
func (d *MipChainDownsampler) SetSource(width, height int, pixels []MipPixel) error {
	return errNotImplemented
}

// SourceSize returns the dimensions of the installed source layer.
func (d *MipChainDownsampler) SourceSize() (int, int) {
	return 0, 0
}

// BeginNextLevel allocates the next layer and resets its row cursor.
func (d *MipChainDownsampler) BeginNextLevel() (LayerInfo, error) {
	return LayerInfo{}, errNotImplemented
}

// GenerateRows writes up to the requested number of rows of the open layer.
func (d *MipChainDownsampler) GenerateRows(rows int) (int, error) {
	return 0, errNotImplemented
}

// GenerateLevel allocates and fully writes the next layer.
func (d *MipChainDownsampler) GenerateLevel() (LayerInfo, error) {
	return LayerInfo{}, errNotImplemented
}

// LevelCount returns how many layers were generated above the source.
func (d *MipChainDownsampler) LevelCount() int {
	return 0
}

// Layer reports the dimensions and completion state of one layer.
func (d *MipChainDownsampler) Layer(level int) (LayerInfo, error) {
	return LayerInfo{}, errNotImplemented
}

// PixelAt returns one written pixel of one layer.
func (d *MipChainDownsampler) PixelAt(level, x, y int) (MipPixel, error) {
	return MipPixel{}, errNotImplemented
}

// PendingLevel reports the layer that is currently being generated.
func (d *MipChainDownsampler) PendingLevel() (LayerInfo, bool) {
	return LayerInfo{}, false
}

// Stats reports generated layers, written pixels and the row cursor.
func (d *MipChainDownsampler) Stats() MipStats {
	return MipStats{}
}

// Snapshot exports the source layer, generated layers, cursor and budgets.
func (d *MipChainDownsampler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole downsampler state from a snapshot.
func (d *MipChainDownsampler) Restore(data []byte) error {
	return errNotImplemented
}
