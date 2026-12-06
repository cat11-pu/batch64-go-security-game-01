package task

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported while walking the directory chain of an image file.
var (
	ErrInvalidConfig     = errors.New("invalid tiff configuration")
	ErrInvalidHeader     = errors.New("invalid tiff header")
	ErrBadByteOrder      = errors.New("unsupported byte order")
	ErrOffsetOutOfBounds = errors.New("directory offset out of bounds")
	ErrEntryOverflow     = errors.New("entry size overflow")
	ErrUnknownType       = errors.New("unknown entry type")
	ErrValueOutOfBounds  = errors.New("entry value out of bounds")
	ErrCycle             = errors.New("directory chain cycle")
	ErrDepthBudget       = errors.New("ifd depth budget exhausted")
	ErrDirectoryBudget   = errors.New("ifd directory budget exhausted")
	ErrEntryBudget       = errors.New("ifd entry budget exhausted")
	ErrDecodeBudget      = errors.New("decoded byte budget exhausted")
	ErrStripBudget       = errors.New("strip budget exhausted")
	ErrStripOverlap      = errors.New("overlapping strip range")
	ErrStripMismatch     = errors.New("strip offsets and byte counts differ")
	ErrBadSnapshot       = errors.New("malformed tiff report snapshot")
)

const tiffEntryWidth = 12
const tiffSubDirectoryTag = 0x014a
const tiffStripOffsetsTag = 0x0111
const tiffStripByteCountsTag = 0x0117
const tiffSnapshotVersion = 1

// TiffConfig carries every bound enforced while walking the directory chain.
type TiffConfig struct {
	MaxDirectories  int
	MaxEntries      int
	MaxDepth        int
	MaxDecodedBytes int
	MaxStrips       int
}

// TiffSummary is the outcome of one successful walk.
type TiffSummary struct {
	ByteOrder    string
	Directories  int
	Entries      int
	MaxDepth     int
	Strips       int
	DecodedBytes int
}

// IfdInfo describes one directory found during the walk.
type IfdInfo struct {
	Offset         uint32
	Entries        int
	Depth          int
	Next           uint32
	SubDirectories int
}

// TagEntry records one directory entry, including where its value lives.
type TagEntry struct {
	Directory   int
	Tag         uint16
	Type        uint16
	Count       uint32
	ValueOffset uint32
	Inline      bool
}

// StripRange is one checked strip byte range.
type StripRange struct {
	Directory int
	Offset    uint32
	ByteCount uint32
}

// TiffStats reports the recorded report and the failure count.
type TiffStats struct {
	Directories int
	Entries     int
	Tags        int
	Strips      int
	Visited     int
	Rejected    int
}

// TiffIfdChainGuard owns the directory chain walk, its visited offsets and the
// per-directory budgets.
type TiffIfdChainGuard struct {
	cfg TiffConfig
	mu  sync.Mutex

	directories []IfdInfo
	tags        []TagEntry
	strips      []StripRange
	stats       TiffStats
}

type tiffSnapshot struct {
	Version     int          `json:"version"`
	Directories []IfdInfo    `json:"directories"`
	Tags        []TagEntry   `json:"tags"`
	Strips      []StripRange `json:"strips"`
	Stats       TiffStats    `json:"stats"`
}

type tiffWalk struct {
	cfg     TiffConfig
	data    []byte
	order   binary.ByteOrder
	visited map[uint32]struct{}

	directories []IfdInfo
	tags        []TagEntry
	strips      []StripRange
	entries     int
	decoded     uint64
	maxDepth    int
}

// NewTiffIfdChainGuard builds an empty guard with the given bounds.
func NewTiffIfdChainGuard(cfg TiffConfig) *TiffIfdChainGuard {
	return &TiffIfdChainGuard{
		cfg:         cfg,
		directories: make([]IfdInfo, 0),
		tags:        make([]TagEntry, 0),
		strips:      make([]StripRange, 0),
	}
}

// Config returns the bounds the guard was built with.
func (g *TiffIfdChainGuard) Config() TiffConfig {
	return g.cfg
}

// Parse walks the header, the directory chain and the subdirectories of one
// in-memory image.
func (g *TiffIfdChainGuard) Parse(data []byte) (TiffSummary, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	summary, err := g.parseLocked(data)
	if err != nil {
		g.stats.Rejected++
		return TiffSummary{}, err
	}
	return summary, nil
}

func (g *TiffIfdChainGuard) parseLocked(data []byte) (TiffSummary, error) {
	if !validTiffConfig(g.cfg) {
		return TiffSummary{}, ErrInvalidConfig
	}
	if len(data) < 8 {
		return TiffSummary{}, ErrInvalidHeader
	}

	var order binary.ByteOrder
	var byteOrder string
	switch string(data[:2]) {
	case "II":
		order = binary.LittleEndian
		byteOrder = "little"
	case "MM":
		order = binary.BigEndian
		byteOrder = "big"
	default:
		return TiffSummary{}, ErrBadByteOrder
	}
	if order.Uint16(data[2:4]) != 42 {
		return TiffSummary{}, ErrInvalidHeader
	}

	first := order.Uint32(data[4:8])
	if first == 0 {
		g.commitEmpty(byteOrder)
		return TiffSummary{ByteOrder: byteOrder}, nil
	}

	walk := &tiffWalk{
		cfg:         g.cfg,
		data:        data,
		order:       order,
		visited:     make(map[uint32]struct{}),
		directories: make([]IfdInfo, 0),
		tags:        make([]TagEntry, 0),
		strips:      make([]StripRange, 0),
	}
	if err := walk.walkChain(first, 1); err != nil {
		return TiffSummary{}, err
	}

	g.directories = walk.directories
	g.tags = walk.tags
	g.strips = walk.strips
	g.stats = TiffStats{
		Directories: len(walk.directories),
		Entries:     walk.entries,
		Tags:        len(walk.tags),
		Strips:      len(walk.strips),
		Visited:     len(walk.visited),
		Rejected:    g.stats.Rejected,
	}

	return TiffSummary{
		ByteOrder:    byteOrder,
		Directories:  len(walk.directories),
		Entries:      walk.entries,
		MaxDepth:     walk.maxDepth,
		Strips:       len(walk.strips),
		DecodedBytes: int(walk.decoded),
	}, nil
}

func (g *TiffIfdChainGuard) commitEmpty(byteOrder string) {
	g.directories = make([]IfdInfo, 0)
	g.tags = make([]TagEntry, 0)
	g.strips = make([]StripRange, 0)
	g.stats.Directories = 0
	g.stats.Entries = 0
	g.stats.Tags = 0
	g.stats.Strips = 0
	g.stats.Visited = 0
}

func validTiffConfig(cfg TiffConfig) bool {
	return cfg.MaxDirectories > 0 &&
		cfg.MaxEntries > 0 &&
		cfg.MaxDepth > 0 &&
		cfg.MaxDecodedBytes > 0 &&
		cfg.MaxStrips > 0
}

func tiffTypeWidth(typ uint16) (uint64, bool) {
	switch typ {
	case 1, 2:
		return 1, true
	case 3:
		return 2, true
	case 4:
		return 4, true
	case 5:
		return 8, true
	default:
		return 0, false
	}
}

// walkChain walks one Next-chain at a fixed depth. SubIfds are visited
// depth-first before the chain continues with its next sibling.
func (w *tiffWalk) walkChain(first uint32, depth int) error {
	for offset := first; offset != 0; {
		info, subDirectories, err := w.parseDirectory(offset, depth)
		if err != nil {
			return err
		}
		for _, subOffset := range subDirectories {
			if subOffset == 0 {
				continue
			}
			if err := w.walkChain(subOffset, depth+1); err != nil {
				return err
			}
		}
		offset = info.Next
	}
	return nil
}

func (w *tiffWalk) parseDirectory(offset uint32, depth int) (IfdInfo, []uint32, error) {
	if _, seen := w.visited[offset]; seen {
		return IfdInfo{}, nil, ErrCycle
	}
	if depth > w.cfg.MaxDepth {
		return IfdInfo{}, nil, ErrDepthBudget
	}
	if len(w.directories) >= w.cfg.MaxDirectories {
		return IfdInfo{}, nil, ErrDirectoryBudget
	}

	fileLen := uint64(len(w.data))
	if uint64(offset)+2 > fileLen {
		return IfdInfo{}, nil, ErrOffsetOutOfBounds
	}
	entries := uint64(w.order.Uint16(w.data[offset : uint64(offset)+2]))
	headerEnd := uint64(offset) + 2 + entries*tiffEntryWidth + 4
	if headerEnd > fileLen {
		return IfdInfo{}, nil, ErrOffsetOutOfBounds
	}
	next := w.order.Uint32(w.data[headerEnd-4 : headerEnd])
	if entries > uint64(w.cfg.MaxEntries-w.entries) {
		return IfdInfo{}, nil, ErrEntryBudget
	}

	// Registering a directory and reserving its entry budget is one step.
	// All validation above is completed before any state changes.
	w.visited[offset] = struct{}{}
	index := len(w.directories)
	w.directories = append(w.directories, IfdInfo{
		Offset:  offset,
		Entries: int(entries),
		Depth:   depth,
		Next:    next,
	})
	w.entries += int(entries)
	if depth > w.maxDepth {
		w.maxDepth = depth
	}

	tagStart := len(w.tags)
	subDirectories, err := w.parseEntries(index, int(entries), uint64(offset)+2)
	if err != nil {
		return IfdInfo{}, nil, err
	}
	if err := w.parseStrips(index, tagStart); err != nil {
		return IfdInfo{}, nil, err
	}
	w.directories[index].SubDirectories = len(subDirectories)
	return w.directories[index], subDirectories, nil
}

func (w *tiffWalk) parseEntries(directory, count int, base uint64) ([]uint32, error) {
	var subDirectories []uint32
	for index := 0; index < count; index++ {
		position := base + uint64(index*tiffEntryWidth)
		raw := w.data[position : position+tiffEntryWidth]
		tag := w.order.Uint16(raw[0:2])
		typ := w.order.Uint16(raw[2:4])
		valueCount := w.order.Uint32(raw[4:8])
		rawValue := w.order.Uint32(raw[8:12])

		width, known := tiffTypeWidth(typ)
		if !known {
			return nil, ErrUnknownType
		}
		if tag == tiffSubDirectoryTag && typ != 4 {
			return nil, ErrUnknownType
		}

		valueSize := width * uint64(valueCount)
		if valueSize > uint64(len(w.data)) {
			return nil, ErrEntryOverflow
		}
		inline := valueSize <= 4
		if !inline && uint64(rawValue)+valueSize > uint64(len(w.data)) {
			return nil, ErrValueOutOfBounds
		}

		entry := TagEntry{
			Directory:   directory,
			Tag:         tag,
			Type:        typ,
			Count:       valueCount,
			ValueOffset: rawValue,
			Inline:      inline,
		}
		w.tags = append(w.tags, entry)

		if tag == tiffSubDirectoryTag {
			offsets, err := w.longValues(entry)
			if err != nil {
				return nil, err
			}
			subDirectories = append(subDirectories, offsets...)
		}
	}
	return subDirectories, nil
}

func (w *tiffWalk) parseStrips(directory, tagStart int) error {
	var offsetsTag *TagEntry
	var countsTag *TagEntry
	for index := tagStart; index < len(w.tags); index++ {
		entry := &w.tags[index]
		switch entry.Tag {
		case tiffStripOffsetsTag:
			if offsetsTag == nil {
				offsetsTag = entry
			}
		case tiffStripByteCountsTag:
			if countsTag == nil {
				countsTag = entry
			}
		}
	}
	if offsetsTag == nil && countsTag == nil {
		return nil
	}
	if offsetsTag == nil || countsTag == nil || offsetsTag.Count != countsTag.Count {
		return ErrStripMismatch
	}

	pairCount := int(offsetsTag.Count)
	if pairCount > w.cfg.MaxStrips-len(w.strips) {
		return ErrStripBudget
	}
	offsets, err := w.numericValues(*offsetsTag)
	if err != nil {
		return err
	}
	byteCounts, err := w.numericValues(*countsTag)
	if err != nil {
		return err
	}
	if len(offsets) != len(byteCounts) || len(offsets) != pairCount {
		return ErrStripMismatch
	}

	pending := make([]StripRange, 0, pairCount)
	var pendingBytes uint64
	limit := uint64(w.cfg.MaxDecodedBytes)
	for index, offset := range offsets {
		byteCount := byteCounts[index]
		end := uint64(offset) + uint64(byteCount)
		if (byteCount != 0 && end > uint64(len(w.data))) ||
			(byteCount == 0 && uint64(offset) > uint64(len(w.data))) {
			return ErrValueOutOfBounds
		}

		candidate := StripRange{Directory: directory, Offset: offset, ByteCount: byteCount}
		for _, existing := range w.strips {
			if stripRangesOverlap(candidate, existing) {
				return ErrStripOverlap
			}
		}
		for _, existing := range pending {
			if stripRangesOverlap(candidate, existing) {
				return ErrStripOverlap
			}
		}

		if w.decoded+pendingBytes > limit ||
			uint64(byteCount) > limit-(w.decoded+pendingBytes) {
			return ErrDecodeBudget
		}
		pendingBytes += uint64(byteCount)
		pending = append(pending, candidate)
	}

	w.strips = append(w.strips, pending...)
	w.decoded += pendingBytes
	return nil
}

func stripRangesOverlap(a, b StripRange) bool {
	if a.ByteCount == 0 || b.ByteCount == 0 {
		return false
	}
	aStart, aEnd := uint64(a.Offset), uint64(a.Offset)+uint64(a.ByteCount)
	bStart, bEnd := uint64(b.Offset), uint64(b.Offset)+uint64(b.ByteCount)
	return aStart < bEnd && bStart < aEnd
}

func (w *tiffWalk) longValues(entry TagEntry) ([]uint32, error) {
	if entry.Count == 0 {
		return nil, nil
	}
	values := make([]uint32, int(entry.Count))
	if entry.Inline {
		values[0] = entry.ValueOffset
		return values, nil
	}
	for index := range values {
		position := uint64(entry.ValueOffset) + uint64(index)*4
		values[index] = w.order.Uint32(w.data[position : position+4])
	}
	return values, nil
}

func (w *tiffWalk) numericValues(entry TagEntry) ([]uint32, error) {
	if entry.Count == 0 {
		return nil, nil
	}
	width, known := tiffTypeWidth(entry.Type)
	if !known {
		return nil, ErrUnknownType
	}
	size := width * uint64(entry.Count)
	var raw []byte
	if entry.Inline {
		field := make([]byte, 4)
		w.order.PutUint32(field, entry.ValueOffset)
		raw = field[:size]
	} else {
		raw = w.data[uint64(entry.ValueOffset) : uint64(entry.ValueOffset)+size]
	}

	values := make([]uint32, int(entry.Count))
	for index := range values {
		position := uint64(index) * width
		switch entry.Type {
		case 1, 2:
			values[index] = uint32(raw[position])
		case 3:
			values[index] = uint32(w.order.Uint16(raw[position : position+2]))
		case 4, 5:
			values[index] = w.order.Uint32(raw[position : position+4])
		}
	}
	return values, nil
}

// Reset drops the recorded report.
func (g *TiffIfdChainGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.directories = make([]IfdInfo, 0)
	g.tags = make([]TagEntry, 0)
	g.strips = make([]StripRange, 0)
	g.stats = TiffStats{}
}

// Directories returns the directories of the last successful walk.
func (g *TiffIfdChainGuard) Directories() []IfdInfo {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := make([]IfdInfo, len(g.directories))
	copy(result, g.directories)
	return result
}

// Tags returns the entries of the last successful walk.
func (g *TiffIfdChainGuard) Tags() []TagEntry {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := make([]TagEntry, len(g.tags))
	copy(result, g.tags)
	return result
}

// Strips returns the strip ranges of the last successful walk.
func (g *TiffIfdChainGuard) Strips() []StripRange {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := make([]StripRange, len(g.strips))
	copy(result, g.strips)
	return result
}

// Stats reports the recorded report plus the rejected walk count.
func (g *TiffIfdChainGuard) Stats() TiffStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.stats
}

// Snapshot exports the recorded report.
func (g *TiffIfdChainGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := tiffSnapshot{
		Version:     tiffSnapshotVersion,
		Directories: append([]IfdInfo{}, g.directories...),
		Tags:        append([]TagEntry{}, g.tags...),
		Strips:      append([]StripRange{}, g.strips...),
		Stats:       g.stats,
	}
	if snapshot.Directories == nil {
		snapshot.Directories = make([]IfdInfo, 0)
	}
	if snapshot.Tags == nil {
		snapshot.Tags = make([]TagEntry, 0)
	}
	if snapshot.Strips == nil {
		snapshot.Strips = make([]StripRange, 0)
	}
	return json.Marshal(snapshot)
}

// Restore replaces the recorded report from a snapshot.
func (g *TiffIfdChainGuard) Restore(data []byte) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	required := []string{"version", "directories", "tags", "strips", "stats"}
	for _, key := range required {
		if _, present := envelope[key]; !present {
			return ErrBadSnapshot
		}
	}
	if len(envelope) != len(required) {
		return ErrBadSnapshot
	}

	var snapshot tiffSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != tiffSnapshotVersion || !validSnapshot(snapshot) {
		return ErrBadSnapshot
	}
	if snapshot.Directories == nil {
		snapshot.Directories = make([]IfdInfo, 0)
	}
	if snapshot.Tags == nil {
		snapshot.Tags = make([]TagEntry, 0)
	}
	if snapshot.Strips == nil {
		snapshot.Strips = make([]StripRange, 0)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.directories = snapshot.Directories
	g.tags = snapshot.Tags
	g.strips = snapshot.Strips
	g.stats = snapshot.Stats
	return nil
}

func validSnapshot(snapshot tiffSnapshot) bool {
	if snapshot.Stats.Directories < 0 ||
		snapshot.Stats.Entries < 0 ||
		snapshot.Stats.Tags < 0 ||
		snapshot.Stats.Strips < 0 ||
		snapshot.Stats.Visited < 0 ||
		snapshot.Stats.Rejected < 0 {
		return false
	}
	if snapshot.Stats.Directories != len(snapshot.Directories) ||
		snapshot.Stats.Tags != len(snapshot.Tags) ||
		snapshot.Stats.Strips != len(snapshot.Strips) ||
		snapshot.Stats.Visited != len(snapshot.Directories) {
		return false
	}

	entries := 0
	for _, directory := range snapshot.Directories {
		if directory.Depth <= 0 || directory.Entries < 0 || directory.SubDirectories < 0 {
			return false
		}
		entries += directory.Entries
	}
	if snapshot.Stats.Entries != entries {
		return false
	}
	for _, tag := range snapshot.Tags {
		if tag.Directory < 0 || tag.Directory >= len(snapshot.Directories) {
			return false
		}
		if _, known := tiffTypeWidth(tag.Type); !known {
			return false
		}
	}
	for _, strip := range snapshot.Strips {
		if strip.Directory < 0 || strip.Directory >= len(snapshot.Directories) {
			return false
		}
	}
	return true
}
