package task

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-vuln-01"
)

func tiffConfig() impl.TiffConfig {
	return impl.TiffConfig{
		MaxDirectories:  8,
		MaxEntries:      64,
		MaxDepth:        3,
		MaxDecodedBytes: 4096,
		MaxStrips:       8,
	}
}

type tiffEntry struct {
	tag   uint16
	typ   uint16
	count uint32
	value uint32
}

func tiffHeader(magic uint16, first uint32) []byte {
	buf := make([]byte, 8)
	copy(buf, "II")
	binary.LittleEndian.PutUint16(buf[2:], magic)
	binary.LittleEndian.PutUint32(buf[4:], first)
	return buf
}

func writeIFD(buf []byte, off int, entries []tiffEntry, next uint32) {
	binary.LittleEndian.PutUint16(buf[off:], uint16(len(entries)))
	for i, entry := range entries {
		base := off + 2 + i*12
		binary.LittleEndian.PutUint16(buf[base:], entry.tag)
		binary.LittleEndian.PutUint16(buf[base+2:], entry.typ)
		binary.LittleEndian.PutUint32(buf[base+4:], entry.count)
		binary.LittleEndian.PutUint32(buf[base+8:], entry.value)
	}
	binary.LittleEndian.PutUint32(buf[off+2+len(entries)*12:], next)
}

func singleIFDFile(entry tiffEntry) []byte {
	buf := make([]byte, 8+2+12+4)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{entry}, 0)
	return buf
}

func TestConfigRejectsNonPositiveBounds(t *testing.T) {
	base := tiffConfig()
	invalid := []impl.TiffConfig{
		{MaxDirectories: 0, MaxEntries: base.MaxEntries, MaxDepth: base.MaxDepth, MaxDecodedBytes: base.MaxDecodedBytes, MaxStrips: base.MaxStrips},
		{MaxDirectories: base.MaxDirectories, MaxEntries: 0, MaxDepth: base.MaxDepth, MaxDecodedBytes: base.MaxDecodedBytes, MaxStrips: base.MaxStrips},
		{MaxDirectories: base.MaxDirectories, MaxEntries: base.MaxEntries, MaxDepth: 0, MaxDecodedBytes: base.MaxDecodedBytes, MaxStrips: base.MaxStrips},
		{MaxDirectories: base.MaxDirectories, MaxEntries: base.MaxEntries, MaxDepth: base.MaxDepth, MaxDecodedBytes: 0, MaxStrips: base.MaxStrips},
		{MaxDirectories: base.MaxDirectories, MaxEntries: base.MaxEntries, MaxDepth: base.MaxDepth, MaxDecodedBytes: base.MaxDecodedBytes, MaxStrips: 0},
	}
	for _, cfg := range invalid {
		g := impl.NewTiffIfdChainGuard(cfg)
		if _, err := g.Parse(tiffHeader(42, 0)); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("Parse with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	if _, err := g.Parse(tiffHeader(42, 0)); err != nil {
		t.Fatalf("Parse with valid config failed: %v", err)
	}
}

func TestParseRejectsShortHeader(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	if _, err := g.Parse(nil); !errors.Is(err, impl.ErrInvalidHeader) {
		t.Fatalf("nil image error = %v, want ErrInvalidHeader", err)
	}
	if _, err := g.Parse([]byte("II\x2a\x00\x00")); !errors.Is(err, impl.ErrInvalidHeader) {
		t.Fatalf("six byte image error = %v, want ErrInvalidHeader", err)
	}
}

func TestParseRejectsByteOrderAndMagic(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	badOrder := tiffHeader(42, 0)
	copy(badOrder, "XX")
	if _, err := g.Parse(badOrder); !errors.Is(err, impl.ErrBadByteOrder) {
		t.Fatalf("bad byte order error = %v, want ErrBadByteOrder", err)
	}
	if _, err := g.Parse(tiffHeader(41, 0)); !errors.Is(err, impl.ErrInvalidHeader) {
		t.Fatalf("bad magic error = %v, want ErrInvalidHeader", err)
	}
}

func TestParseAcceptsEmptyImage(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	summary, err := g.Parse(tiffHeader(42, 0))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if summary.ByteOrder != "little" || summary.Directories != 0 || summary.Entries != 0 {
		t.Fatalf("summary = %+v, want a little-endian empty image", summary)
	}
	if len(g.Directories()) != 0 || len(g.Tags()) != 0 || len(g.Strips()) != 0 {
		t.Fatalf("report after empty image = %d/%d/%d, want all empty", len(g.Directories()), len(g.Tags()), len(g.Strips()))
	}
	if stats := g.Stats(); stats.Directories != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want an empty report", stats)
	}
}

func TestParseSingleDirectoryWithInlineValue(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	buf := singleIFDFile(tiffEntry{tag: 0x0100, typ: 4, count: 1, value: 640})
	summary, err := g.Parse(buf)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if summary.ByteOrder != "little" || summary.Directories != 1 || summary.Entries != 1 {
		t.Fatalf("summary = %+v, want one directory with one entry", summary)
	}
	if summary.MaxDepth != 1 || summary.Strips != 0 || summary.DecodedBytes != 0 {
		t.Fatalf("summary = %+v, want depth 1 without strips", summary)
	}
	directories := g.Directories()
	if len(directories) != 1 || directories[0].Offset != 8 || directories[0].Entries != 1 || directories[0].Depth != 1 || directories[0].Next != 0 {
		t.Fatalf("directories = %+v, want one directory at offset 8", directories)
	}
	tags := g.Tags()
	if len(tags) != 1 || tags[0].Tag != 0x0100 || tags[0].Type != 4 || tags[0].Count != 1 || tags[0].ValueOffset != 640 || !tags[0].Inline {
		t.Fatalf("tags = %+v, want an inline LONG value 640", tags)
	}
	if stats := g.Stats(); stats.Tags != 1 || stats.Entries != 1 || stats.Visited != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one visited directory", stats)
	}
}

func TestParseRejectsUnknownType(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	buf := singleIFDFile(tiffEntry{tag: 0x0100, typ: 9, count: 1, value: 1})
	if _, err := g.Parse(buf); !errors.Is(err, impl.ErrUnknownType) {
		t.Fatalf("unknown type error = %v, want ErrUnknownType", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Directories != 0 {
		t.Fatalf("stats after rejection = %+v, want one rejection and no report", stats)
	}
}

func TestParseRejectsValueBeyondFileAndOverflow(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	near := make([]byte, 60)
	copy(near, tiffHeader(42, 8))
	writeIFD(near, 8, []tiffEntry{{tag: 0x0100, typ: 3, count: 10, value: 50}}, 0)
	if _, err := g.Parse(near); !errors.Is(err, impl.ErrValueOutOfBounds) {
		t.Fatalf("value past end error = %v, want ErrValueOutOfBounds", err)
	}
	huge := make([]byte, 60)
	copy(huge, tiffHeader(42, 8))
	writeIFD(huge, 8, []tiffEntry{{tag: 0x0100, typ: 3, count: 100, value: 20}}, 0)
	if _, err := g.Parse(huge); !errors.Is(err, impl.ErrEntryOverflow) {
		t.Fatalf("oversized entry error = %v, want ErrEntryOverflow", err)
	}
	if stats := g.Stats(); stats.Rejected != 2 || len(g.Tags()) != 0 {
		t.Fatalf("stats after two rejections = %+v, want no partial report", stats)
	}
}

func TestParseFollowsDirectoryChain(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	buf := make([]byte, 44)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{{tag: 0x0100, typ: 4, count: 1, value: 10}}, 26)
	writeIFD(buf, 26, []tiffEntry{{tag: 0x0101, typ: 3, count: 1, value: 20}}, 0)
	summary, err := g.Parse(buf)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if summary.Directories != 2 || summary.Entries != 2 || summary.MaxDepth != 1 {
		t.Fatalf("summary = %+v, want two chained directories at depth 1", summary)
	}
	directories := g.Directories()
	if len(directories) != 2 || directories[0].Offset != 8 || directories[1].Offset != 26 {
		t.Fatalf("directories = %+v, want offsets 8 and 26", directories)
	}
	if directories[0].Next != 26 || directories[1].Next != 0 {
		t.Fatalf("next offsets = %d/%d, want 26 and 0", directories[0].Next, directories[1].Next)
	}
}

func TestParseRejectsDirectoryCycle(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	buf := make([]byte, 26)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{{tag: 0x0100, typ: 4, count: 1, value: 1}}, 8)
	if _, err := g.Parse(buf); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("cycle error = %v, want ErrCycle", err)
	}
	if stats := g.Stats(); stats.Directories != 0 {
		t.Fatalf("stats after cycle = %+v, want no recorded directories", stats)
	}
}

func TestParseRejectsDirectoryOffsetBeyondFile(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	if _, err := g.Parse(tiffHeader(42, 100)); !errors.Is(err, impl.ErrOffsetOutOfBounds) {
		t.Fatalf("offset error = %v, want ErrOffsetOutOfBounds", err)
	}
}

func TestParseEnforcesDirectoryBudget(t *testing.T) {
	cfg := tiffConfig()
	cfg.MaxDirectories = 1
	g := impl.NewTiffIfdChainGuard(cfg)
	buf := make([]byte, 44)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{{tag: 0x0100, typ: 4, count: 1, value: 1}}, 26)
	writeIFD(buf, 26, []tiffEntry{{tag: 0x0101, typ: 4, count: 1, value: 2}}, 0)
	if _, err := g.Parse(buf); !errors.Is(err, impl.ErrDirectoryBudget) {
		t.Fatalf("directory budget error = %v, want ErrDirectoryBudget", err)
	}
}

func TestParseEnforcesDepthBudget(t *testing.T) {
	cfg := tiffConfig()
	cfg.MaxDepth = 1
	g := impl.NewTiffIfdChainGuard(cfg)
	buf := make([]byte, 38)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{{tag: 0x014a, typ: 4, count: 1, value: 32}}, 0)
	writeIFD(buf, 32, nil, 0)
	if _, err := g.Parse(buf); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth budget error = %v, want ErrDepthBudget", err)
	}
}

func TestParseRecordsSubDirectoriesAndTags(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	buf := make([]byte, 62)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{{tag: 0x014a, typ: 4, count: 1, value: 32}}, 0)
	writeIFD(buf, 32, []tiffEntry{
		{tag: 0x0100, typ: 4, count: 1, value: 100},
		{tag: 0x0101, typ: 3, count: 1, value: 200},
	}, 0)
	summary, err := g.Parse(buf)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if summary.Directories != 2 || summary.Entries != 3 || summary.MaxDepth != 2 {
		t.Fatalf("summary = %+v, want two directories at depth 2 with three entries", summary)
	}
	directories := g.Directories()
	if len(directories) != 2 || directories[0].SubDirectories != 1 {
		t.Fatalf("directories = %+v, want one subdirectory below the root", directories)
	}
	tags := g.Tags()
	if len(tags) != 3 {
		t.Fatalf("tags = %+v, want three entries", tags)
	}
	subTag := 0
	subEntries := 0
	byteCountEntry := false
	for _, tag := range tags {
		if tag.Directory == 0 && tag.Tag == 0x014a {
			subTag++
		}
		if tag.Directory == 1 {
			subEntries++
		}
		if tag.Directory == 1 && tag.Tag == 0x0101 {
			byteCountEntry = true
		}
	}
	if subTag != 1 || subEntries != 2 || !byteCountEntry {
		t.Fatalf("tags = %+v, want one subdirectory entry and two entries on directory 1", tags)
	}
	if stats := g.Stats(); stats.Visited != 2 || stats.Tags != 3 || stats.Directories != 2 {
		t.Fatalf("stats = %+v, want two visited directories and three tags", stats)
	}
}

func TestParseRejectsOverlappingStrips(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	buf := make([]byte, 100)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{
		{tag: 0x0111, typ: 4, count: 2, value: 70},
		{tag: 0x0117, typ: 4, count: 2, value: 80},
	}, 0)
	binary.LittleEndian.PutUint32(buf[70:], 40)
	binary.LittleEndian.PutUint32(buf[74:], 50)
	binary.LittleEndian.PutUint32(buf[80:], 20)
	binary.LittleEndian.PutUint32(buf[84:], 20)
	if _, err := g.Parse(buf); !errors.Is(err, impl.ErrStripOverlap) {
		t.Fatalf("overlap error = %v, want ErrStripOverlap", err)
	}
	if len(g.Strips()) != 0 {
		t.Fatalf("strips after rejection = %+v, want none", g.Strips())
	}
}

func TestSnapshotRestoreAndReset(t *testing.T) {
	g := impl.NewTiffIfdChainGuard(tiffConfig())
	buf := make([]byte, 44)
	copy(buf, tiffHeader(42, 8))
	writeIFD(buf, 8, []tiffEntry{{tag: 0x0100, typ: 4, count: 1, value: 10}}, 26)
	writeIFD(buf, 26, []tiffEntry{{tag: 0x0101, typ: 4, count: 1, value: 20}}, 0)
	if _, err := g.Parse(buf); err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTiffIfdChainGuard(tiffConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Directories(), g.Directories()) {
		t.Fatalf("restored directories = %+v, want %+v", restored.Directories(), g.Directories())
	}
	if !reflect.DeepEqual(restored.Tags(), g.Tags()) {
		t.Fatalf("restored tags = %+v, want %+v", restored.Tags(), g.Tags())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if len(restored.Directories()) != 2 {
		t.Fatalf("directories after bad restore = %+v, want the restored report", restored.Directories())
	}
	restored.Reset()
	if len(restored.Directories()) != 0 || len(restored.Tags()) != 0 || len(restored.Strips()) != 0 {
		t.Fatalf("report after Reset = %d/%d/%d, want all empty", len(restored.Directories()), len(restored.Tags()), len(restored.Strips()))
	}
	if stats := restored.Stats(); stats.Directories != 0 || stats.Rejected != 0 {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
}
