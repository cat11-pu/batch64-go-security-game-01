package task

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
)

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

type mipLayer struct {
	level       int
	width       int
	height      int
	pixels      []MipPixel
	rowsWritten int
	complete    bool
}

// MipChainDownsampler generates the mip chain of one texture level by level
// with a box filter and tracks the row cursor of the open layer.
type MipChainDownsampler struct {
	cfg MipChainConfig

	haveSource   bool
	sourceWidth  int
	sourceHeight int
	sourcePixels []MipPixel

	// layers holds only levels above the source. layers[i] is level i+1.
	layers []*mipLayer
}

// NewMipChainDownsampler builds an empty downsampler with the given budgets.
func NewMipChainDownsampler(cfg MipChainConfig) *MipChainDownsampler {
	return &MipChainDownsampler{cfg: cfg}
}

// Config returns the configuration the downsampler was built with.
func (d *MipChainDownsampler) Config() MipChainConfig {
	return d.cfg
}

func validConfig(cfg MipChainConfig) bool {
	return cfg.MaxLevels >= 0 && cfg.MaxTotalPixels >= 0
}

// SetSource installs the source layer and drops any generated chain.
func (d *MipChainDownsampler) SetSource(width, height int, pixels []MipPixel) error {
	if width <= 0 || height <= 0 {
		return ErrInvalidRequest
	}
	if width > math.MaxInt/height {
		return ErrInvalidRequest
	}
	if len(pixels) != width*height {
		return ErrPixelCount
	}

	// Copy the source so later edits by the caller cannot change a generated
	// chain underneath us.
	source := make([]MipPixel, len(pixels))
	copy(source, pixels)

	d.haveSource = true
	d.sourceWidth = width
	d.sourceHeight = height
	d.sourcePixels = source
	d.layers = nil
	return nil
}

// SourceSize returns the dimensions of the installed source layer.
func (d *MipChainDownsampler) SourceSize() (int, int) {
	if !d.haveSource {
		return 0, 0
	}
	return d.sourceWidth, d.sourceHeight
}

func nextDimension(n int) int {
	return (n + 1) / 2
}

func layerInfo(l *mipLayer) LayerInfo {
	return LayerInfo{
		Level:    l.level,
		Width:    l.width,
		Height:   l.height,
		Pixels:   l.width * l.height,
		Complete: l.complete,
	}
}

func (d *MipChainDownsampler) usedPixels() int {
	used := 0
	for _, l := range d.layers {
		used += l.width * l.height
	}
	return used
}

func (d *MipChainDownsampler) writtenPixels() int {
	written := 0
	for _, l := range d.layers {
		if l.complete {
			written += l.width * l.height
		} else {
			written += l.rowsWritten * l.width
		}
	}
	return written
}

func (d *MipChainDownsampler) openLayer() *mipLayer {
	if len(d.layers) == 0 {
		return nil
	}
	last := d.layers[len(d.layers)-1]
	if last.complete {
		return nil
	}
	return last
}

// BeginNextLevel allocates the next layer and resets its row cursor.
func (d *MipChainDownsampler) BeginNextLevel() (LayerInfo, error) {
	if !validConfig(d.cfg) {
		return LayerInfo{}, ErrInvalidConfig
	}
	if !d.haveSource {
		return LayerInfo{}, ErrSourceMissing
	}
	if d.openLayer() != nil {
		return LayerInfo{}, ErrLevelOpen
	}
	if len(d.layers) >= d.cfg.MaxLevels {
		return LayerInfo{}, ErrLevelLimit
	}

	prevWidth, prevHeight := d.sourceWidth, d.sourceHeight
	if len(d.layers) > 0 {
		prev := d.layers[len(d.layers)-1]
		prevWidth, prevHeight = prev.width, prev.height
	}
	width := nextDimension(prevWidth)
	height := nextDimension(prevHeight)

	targetPixels := width * height
	remaining := d.cfg.MaxTotalPixels - d.usedPixels()
	if targetPixels > remaining {
		return LayerInfo{}, ErrPixelBudget
	}

	layer := &mipLayer{
		level:       len(d.layers) + 1,
		width:       width,
		height:      height,
		pixels:      make([]MipPixel, targetPixels),
		rowsWritten: 0,
	}
	d.layers = append(d.layers, layer)
	return layerInfo(layer), nil
}

// GenerateRows writes up to the requested number of rows of the open layer.
func (d *MipChainDownsampler) GenerateRows(rows int) (int, error) {
	if rows <= 0 {
		return 0, ErrInvalidRequest
	}
	layer := d.openLayer()
	if layer == nil {
		return 0, ErrNoOpenLevel
	}
	if !d.haveSource {
		return 0, ErrSourceMissing
	}

	remainingRows := layer.height - layer.rowsWritten
	if rows > remainingRows {
		rows = remainingRows
	}

	level := len(d.layers) // the open layer's level
	var prevWidth, prevHeight int
	var prevPixels []MipPixel
	if level == 1 {
		prevWidth, prevHeight = d.sourceWidth, d.sourceHeight
		prevPixels = d.sourcePixels
	} else {
		prev := d.layers[level-2]
		prevWidth, prevHeight = prev.width, prev.height
		prevPixels = prev.pixels
	}

	for i := 0; i < rows; i++ {
		y := layer.rowsWritten + i
		for x := 0; x < layer.width; x++ {
			layer.pixels[y*layer.width+x] = d.boxPixel(prevPixels, prevWidth, prevHeight, x, y)
		}
	}
	layer.rowsWritten += rows
	if layer.rowsWritten >= layer.height {
		layer.rowsWritten = layer.height
		layer.complete = true
	}
	return rows, nil
}

func clampIndex(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

func (d *MipChainDownsampler) boxPixel(prev []MipPixel, prevWidth, prevHeight, x, y int) MipPixel {
	// A 1x1 layer shrinks to another 1x1 layer. Copy it directly so the
	// self-replicating tail of the chain is exact, even in sRGB space.
	if prevWidth == 1 && prevHeight == 1 {
		return prev[0]
	}

	x0 := clampIndex(2*x, prevWidth)
	x1 := clampIndex(2*x+1, prevWidth)
	y0 := clampIndex(2*y, prevHeight)
	y1 := clampIndex(2*y+1, prevHeight)

	p00 := prev[y0*prevWidth+x0]
	p01 := prev[y0*prevWidth+x1]
	p10 := prev[y1*prevWidth+x0]
	p11 := prev[y1*prevWidth+x1]

	pixel := MipPixel{A: avg4(p00.A, p01.A, p10.A, p11.A)}
	if d.cfg.SRGB {
		pixel.R = encodeSRGB(avg4(decodeSRGB(p00.R), decodeSRGB(p01.R), decodeSRGB(p10.R), decodeSRGB(p11.R)))
		pixel.G = encodeSRGB(avg4(decodeSRGB(p00.G), decodeSRGB(p01.G), decodeSRGB(p10.G), decodeSRGB(p11.G)))
		pixel.B = encodeSRGB(avg4(decodeSRGB(p00.B), decodeSRGB(p01.B), decodeSRGB(p10.B), decodeSRGB(p11.B)))
	} else {
		pixel.R = avg4(p00.R, p01.R, p10.R, p11.R)
		pixel.G = avg4(p00.G, p01.G, p10.G, p11.G)
		pixel.B = avg4(p00.B, p01.B, p10.B, p11.B)
	}
	return pixel
}

// avg4 averages four samples after putting them in a canonical order. The
// result therefore does not depend on the order the samples were visited.
func avg4(a, b, c, d float64) float64 {
	if a > b {
		a, b = b, a
	}
	if c > d {
		c, d = d, c
	}
	if a > c {
		a, c = c, a
	}
	if b > d {
		b, d = d, b
	}
	if b > c {
		b, c = c, b
	}
	return ((a + b) + (c + d)) / 4
}

func decodeSRGB(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func encodeSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1.0/2.4) - 0.055
}

// GenerateLevel allocates and fully writes the next layer.
func (d *MipChainDownsampler) GenerateLevel() (LayerInfo, error) {
	info, err := d.BeginNextLevel()
	if err != nil {
		return LayerInfo{}, err
	}
	if _, err := d.GenerateRows(info.Height); err != nil {
		return LayerInfo{}, err
	}
	layer := d.layers[len(d.layers)-1]
	return layerInfo(layer), nil
}

// LevelCount returns how many layers were generated above the source.
func (d *MipChainDownsampler) LevelCount() int {
	return len(d.layers)
}

// Layer reports the dimensions and completion state of one layer.
func (d *MipChainDownsampler) Layer(level int) (LayerInfo, error) {
	if level == 0 {
		if !d.haveSource {
			return LayerInfo{}, ErrSourceMissing
		}
		return LayerInfo{
			Level:    0,
			Width:    d.sourceWidth,
			Height:   d.sourceHeight,
			Pixels:   d.sourceWidth * d.sourceHeight,
			Complete: true,
		}, nil
	}
	if level < 0 || level > len(d.layers) {
		return LayerInfo{}, ErrLevelUndefined
	}
	return layerInfo(d.layers[level-1]), nil
}

// PixelAt returns one written pixel of one layer.
func (d *MipChainDownsampler) PixelAt(level, x, y int) (MipPixel, error) {
	if !d.haveSource {
		return MipPixel{}, ErrSourceMissing
	}
	if level == 0 {
		if x < 0 || y < 0 || x >= d.sourceWidth || y >= d.sourceHeight {
			return MipPixel{}, ErrPixelOutOfRange
		}
		return d.sourcePixels[y*d.sourceWidth+x], nil
	}
	if level < 0 || level > len(d.layers) {
		return MipPixel{}, ErrLevelUndefined
	}

	layer := d.layers[level-1]
	if x < 0 || y < 0 || x >= layer.width || y >= layer.height {
		return MipPixel{}, ErrPixelOutOfRange
	}
	if !layer.complete && y >= layer.rowsWritten {
		return MipPixel{}, ErrPixelUndefined
	}
	return layer.pixels[y*layer.width+x], nil
}

// PendingLevel reports the layer that is currently being generated.
func (d *MipChainDownsampler) PendingLevel() (LayerInfo, bool) {
	layer := d.openLayer()
	if layer == nil {
		return LayerInfo{}, false
	}
	return layerInfo(layer), true
}

// Stats reports generated layers, written pixels and the row cursor.
func (d *MipChainDownsampler) Stats() MipStats {
	stats := MipStats{
		Levels:          len(d.layers),
		GeneratedPixels: d.writtenPixels(),
		BudgetRemaining: d.cfg.MaxTotalPixels - d.usedPixels(),
		OpenLevel:       -1,
	}
	if layer := d.openLayer(); layer != nil {
		stats.OpenLevel = layer.level
		stats.OpenRow = layer.rowsWritten
	}
	return stats
}

const snapshotMagic = "MIPCHAIN-v1\n"

type snapshotLayer struct {
	Level       int
	Width       int
	Height      int
	RowsWritten int
	Complete    bool
	Pixels      []MipPixel
}

type snapshot struct {
	Version       int
	Config        MipChainConfig
	SourceWidth   int
	SourceHeight  int
	SourcePixels  []MipPixel
	BudgetUsed    int
	WrittenPixels int
	Layers        []snapshotLayer
}

// Snapshot exports the source layer, generated layers, cursor and budgets.
func (d *MipChainDownsampler) Snapshot() ([]byte, error) {
	if !d.haveSource {
		return nil, ErrSourceMissing
	}

	src := make([]MipPixel, len(d.sourcePixels))
	copy(src, d.sourcePixels)
	layers := make([]snapshotLayer, len(d.layers))
	for i, l := range d.layers {
		pixels := make([]MipPixel, len(l.pixels))
		copy(pixels, l.pixels)
		layers[i] = snapshotLayer{
			Level:       l.level,
			Width:       l.width,
			Height:      l.height,
			RowsWritten: l.rowsWritten,
			Complete:    l.complete,
			Pixels:      pixels,
		}
	}

	payload := snapshot{
		Version:       1,
		Config:        d.cfg,
		SourceWidth:   d.sourceWidth,
		SourceHeight:  d.sourceHeight,
		SourcePixels:  src,
		BudgetUsed:    d.usedPixels(),
		WrittenPixels: d.writtenPixels(),
		Layers:        layers,
	}

	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(&payload); err != nil {
		return nil, err
	}
	body := encoded.Bytes()

	var buf bytes.Buffer
	buf.WriteString(snapshotMagic)
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(body))
	buf.Write(checksum[:])
	buf.Write(body)
	return buf.Bytes(), nil
}

// Restore replaces the whole downsampler state from a snapshot.
func (d *MipChainDownsampler) Restore(data []byte) error {
	header := len(snapshotMagic) + 4
	if len(data) < header || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}
	body := data[len(snapshotMagic):]
	if crc32.ChecksumIEEE(body[4:]) != binary.BigEndian.Uint32(body[:4]) {
		return ErrBadSnapshot
	}

	var payload snapshot
	dec := gob.NewDecoder(bytes.NewReader(body[4:]))
	if err := dec.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(payload); err != nil {
		return ErrBadSnapshot
	}

	restored := make([]*mipLayer, len(payload.Layers))
	for i, sl := range payload.Layers {
		pixels := make([]MipPixel, len(sl.Pixels))
		copy(pixels, sl.Pixels)
		restored[i] = &mipLayer{
			level:       sl.Level,
			width:       sl.Width,
			height:      sl.Height,
			pixels:      pixels,
			rowsWritten: sl.RowsWritten,
			complete:    sl.Complete,
		}
	}
	source := make([]MipPixel, len(payload.SourcePixels))
	copy(source, payload.SourcePixels)

	d.cfg = payload.Config
	d.haveSource = true
	d.sourceWidth = payload.SourceWidth
	d.sourceHeight = payload.SourceHeight
	d.sourcePixels = source
	d.layers = restored
	return nil
}

func validateSnapshot(p snapshot) error {
	if p.Version != 1 {
		return fmt.Errorf("unknown snapshot version %d", p.Version)
	}
	if !validConfig(p.Config) {
		return errors.New("invalid snapshot config")
	}
	if p.SourceWidth <= 0 || p.SourceHeight <= 0 {
		return errors.New("invalid snapshot source dimensions")
	}
	if p.SourceWidth > math.MaxInt/p.SourceHeight {
		return errors.New("snapshot source dimensions overflow")
	}
	if len(p.SourcePixels) != p.SourceWidth*p.SourceHeight {
		return errors.New("snapshot source pixel count mismatch")
	}
	if len(p.Layers) > p.Config.MaxLevels {
		return errors.New("snapshot exceeds level limit")
	}

	prevWidth, prevHeight := p.SourceWidth, p.SourceHeight
	used := 0
	written := 0
	for i, sl := range p.Layers {
		if sl.Level != i+1 {
			return errors.New("snapshot level numbering is not contiguous")
		}
		w := nextDimension(prevWidth)
		h := nextDimension(prevHeight)
		if sl.Width != w || sl.Height != h {
			return errors.New("snapshot layer dimensions do not match the chain")
		}
		if len(sl.Pixels) != w*h {
			return errors.New("snapshot layer pixel count mismatch")
		}
		if sl.RowsWritten < 0 || sl.RowsWritten > h {
			return errors.New("snapshot row cursor out of range")
		}
		if sl.Complete {
			if sl.RowsWritten != h {
				return errors.New("snapshot complete layer has unfinished rows")
			}
			written += w * h
		} else {
			if sl.RowsWritten == h {
				return errors.New("snapshot unfinished layer has a full row cursor")
			}
			// Only the last layer may be open.
			if i != len(p.Layers)-1 {
				return errors.New("snapshot has an open layer before the final layer")
			}
			written += sl.RowsWritten * w
		}
		used += w * h
		prevWidth, prevHeight = w, h
	}
	if used != p.BudgetUsed {
		return errors.New("snapshot budget usage mismatch")
	}
	if used > p.Config.MaxTotalPixels {
		return errors.New("snapshot exceeds pixel budget")
	}
	if written != p.WrittenPixels {
		return errors.New("snapshot written pixel count mismatch")
	}
	return nil
}
