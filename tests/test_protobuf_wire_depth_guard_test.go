package task

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-vuln-02"
)

func wireConfig() impl.WireConfig {
	return impl.WireConfig{
		MaxDepth:        4,
		MaxFields:       64,
		MaxDecodedBytes: 4096,
		MaxVarintBytes:  10,
	}
}

func appendVarint(buf []byte, value uint64) []byte {
	for value >= 0x80 {
		buf = append(buf, byte(value)|0x80)
		value >>= 7
	}
	return append(buf, byte(value))
}

func wireKey(field, wire int) []byte {
	return appendVarint(nil, uint64(field<<3|wire))
}

func encVarintField(field int, value uint64) []byte {
	buf := wireKey(field, 0)
	return appendVarint(buf, value)
}

func encFixed64Field(field int, value uint64) []byte {
	buf := wireKey(field, 1)
	var raw [8]byte
	binary.LittleEndian.PutUint64(raw[:], value)
	return append(buf, raw[:]...)
}

func encFixed32Field(field int, value uint32) []byte {
	buf := wireKey(field, 5)
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], value)
	return append(buf, raw[:]...)
}

func encBytesField(field int, payload []byte) []byte {
	buf := wireKey(field, 2)
	buf = appendVarint(buf, uint64(len(payload)))
	return append(buf, payload...)
}

func TestConfigAndSchemaValidation(t *testing.T) {
	base := wireConfig()
	invalidConfigs := []impl.WireConfig{
		{MaxDepth: 0, MaxFields: base.MaxFields, MaxDecodedBytes: base.MaxDecodedBytes, MaxVarintBytes: base.MaxVarintBytes},
		{MaxDepth: base.MaxDepth, MaxFields: 0, MaxDecodedBytes: base.MaxDecodedBytes, MaxVarintBytes: base.MaxVarintBytes},
		{MaxDepth: base.MaxDepth, MaxFields: base.MaxFields, MaxDecodedBytes: 0, MaxVarintBytes: base.MaxVarintBytes},
		{MaxDepth: base.MaxDepth, MaxFields: base.MaxFields, MaxDecodedBytes: base.MaxDecodedBytes, MaxVarintBytes: 0},
		{MaxDepth: base.MaxDepth, MaxFields: base.MaxFields, MaxDecodedBytes: base.MaxDecodedBytes, MaxVarintBytes: 11},
	}
	schema := map[int]impl.WireKind{1: impl.KindVarint}
	for _, cfg := range invalidConfigs {
		g := impl.NewProtobufWireDepthGuard(cfg, schema)
		if _, err := g.Decode(nil); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("Decode with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	badSchemas := []map[int]impl.WireKind{
		{0: impl.KindVarint},
		{1: impl.WireKind(9)},
	}
	for _, bad := range badSchemas {
		g := impl.NewProtobufWireDepthGuard(base, bad)
		if _, err := g.Decode(nil); !errors.Is(err, impl.ErrInvalidSchema) {
			t.Fatalf("Decode with schema %+v error = %v, want ErrInvalidSchema", bad, err)
		}
	}
	g := impl.NewProtobufWireDepthGuard(base, map[int]impl.WireKind{1: impl.KindVarint, 2: impl.KindNested})
	if len(g.Schema()) != 2 || g.Config() != base {
		t.Fatalf("Config/Schema = %+v/%+v, want the constructor values", g.Config(), g.Schema())
	}
	if _, err := g.Decode(nil); err != nil {
		t.Fatalf("Decode with a valid config and schema failed: %v", err)
	}
}

func TestDecodeEmptyMessage(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindVarint})
	report, err := g.Decode(nil)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if report != (impl.WireReport{}) {
		t.Fatalf("report = %+v, want zero", report)
	}
	if len(g.Fields()) != 0 {
		t.Fatalf("fields = %+v, want none", g.Fields())
	}
	if stats := g.Stats(); stats.Messages != 1 || stats.Fields != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one empty message", stats)
	}
}

func TestDecodeRejectsZeroField(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), nil)
	if _, err := g.Decode([]byte{0x00}); !errors.Is(err, impl.ErrZeroField) {
		t.Fatalf("varint zero field error = %v, want ErrZeroField", err)
	}
	if _, err := g.Decode([]byte{0x02}); !errors.Is(err, impl.ErrZeroField) {
		t.Fatalf("bytes zero field error = %v, want ErrZeroField", err)
	}
}

func TestDecodeRejectsReservedWireTypes(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), nil)
	for _, wire := range []byte{3, 4, 6, 7} {
		if _, err := g.Decode([]byte{byte(1<<3) | wire}); !errors.Is(err, impl.ErrWireType) {
			t.Fatalf("wire type %d error = %v, want ErrWireType", wire, err)
		}
	}
}

func TestDecodeRejectsWireTypeMismatch(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindFixed32})
	if _, err := g.Decode(encVarintField(1, 5)); !errors.Is(err, impl.ErrWireTypeMismatch) {
		t.Fatalf("mismatch error = %v, want ErrWireTypeMismatch", err)
	}
	if _, err := g.Decode(encFixed64Field(1, 5)); !errors.Is(err, impl.ErrWireTypeMismatch) {
		t.Fatalf("fixed64 mismatch error = %v, want ErrWireTypeMismatch", err)
	}
	g2 := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindBytes})
	if _, err := g2.Decode(encVarintField(1, 5)); !errors.Is(err, impl.ErrWireTypeMismatch) {
		t.Fatalf("bytes mismatch error = %v, want ErrWireTypeMismatch", err)
	}
}

func TestDecodeVarintField(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindVarint})
	report, err := g.Decode(encVarintField(1, 150))
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if report.Fields != 1 || report.Known != 1 || report.Unknown != 0 || report.MaxDepth != 1 || report.DecodedBytes != 2 {
		t.Fatalf("report = %+v, want one known varint of two bytes", report)
	}
	field, ok := g.Field(1)
	if !ok || field.Value != 150 || field.WireType != 0 || field.Length != 2 || field.Depth != 1 || !field.Known {
		t.Fatalf("Field(1) = %+v/%v, want value 150 at depth 1", field, ok)
	}
	if _, ok := g.Field(9); ok {
		t.Fatal("Field reported a field number that was never decoded")
	}
	if stats := g.Stats(); stats.Messages != 1 || stats.Fields != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one message with one field", stats)
	}
}

func TestDecodeFixedWidthFields(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{
		1: impl.KindFixed64,
		2: impl.KindFixed32,
	})
	data := encFixed64Field(1, 0x1122334455667788)
	data = append(data, encFixed32Field(2, 0x0a0b0c0d)...)
	report, err := g.Decode(data)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if report.Fields != 2 || report.DecodedBytes != 12 || report.MaxDepth != 1 {
		t.Fatalf("report = %+v, want two fixed fields of twelve bytes", report)
	}
	first, ok := g.Field(1)
	if !ok || first.Value != 0x1122334455667788 || first.Length != 8 {
		t.Fatalf("Field(1) = %+v/%v, want the 64 bit value", first, ok)
	}
	second, ok := g.Field(2)
	if !ok || second.Value != 0x0a0b0c0d || second.Length != 4 || second.WireType != 5 {
		t.Fatalf("Field(2) = %+v/%v, want the 32 bit value", second, ok)
	}
}

func TestDecodeRejectsTruncatedValues(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindVarint})
	if _, err := g.Decode([]byte{0x08, 0x80}); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("truncated varint error = %v, want ErrTruncated", err)
	}
	g2 := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindFixed64})
	if _, err := g2.Decode([]byte{0x09, 0x01, 0x02, 0x03}); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("truncated fixed64 error = %v, want ErrTruncated", err)
	}
}

func TestDecodeRejectsOverlongVarint(t *testing.T) {
	cfg := wireConfig()
	cfg.MaxVarintBytes = 3
	g := impl.NewProtobufWireDepthGuard(cfg, map[int]impl.WireKind{1: impl.KindVarint})
	if _, err := g.Decode([]byte{0x08, 0x80, 0x80, 0x80}); !errors.Is(err, impl.ErrVarintTooLong) {
		t.Fatalf("overlong varint error = %v, want ErrVarintTooLong", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 || len(g.Fields()) != 0 {
		t.Fatalf("state after rejection = %+v, want no partial fields", stats)
	}
}

func TestDecodeRejectsNonMinimalVarint(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindVarint})
	if _, err := g.Decode([]byte{0x08, 0x80, 0x00}); !errors.Is(err, impl.ErrVarintNotMinimal) {
		t.Fatalf("non minimal varint error = %v, want ErrVarintNotMinimal", err)
	}
}

func TestDecodeRejectsLengthBeyondRemaining(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindBytes})
	if _, err := g.Decode([]byte{0x0a, 0x03, 'a'}); !errors.Is(err, impl.ErrLengthTooLong) {
		t.Fatalf("length error = %v, want ErrLengthTooLong", err)
	}
	g2 := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindNested})
	if _, err := g2.Decode([]byte{0x0a, 0x04, 0x0a}); !errors.Is(err, impl.ErrLengthTooLong) {
		t.Fatalf("nested length error = %v, want ErrLengthTooLong", err)
	}
}

func TestDecodeNestedMessage(t *testing.T) {
	schema := map[int]impl.WireKind{1: impl.KindNested, 2: impl.KindVarint}
	g := impl.NewProtobufWireDepthGuard(wireConfig(), schema)
	inner := encVarintField(2, 7)
	data := append(encBytesField(1, inner), encVarintField(2, 9)...)
	report, err := g.Decode(data)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if report.Fields != 3 || report.Known != 3 || report.MaxDepth != 2 || report.DecodedBytes != 3 {
		t.Fatalf("report = %+v, want three fields up to depth 2 and three decoded bytes", report)
	}
	fields := g.Fields()
	if len(fields) != 3 {
		t.Fatalf("fields = %+v, want three entries", fields)
	}
	if fields[0].Depth != 1 || fields[1].Depth != 2 || fields[2].Depth != 1 {
		t.Fatalf("field depths = %d/%d/%d, want 1/2/1", fields[0].Depth, fields[1].Depth, fields[2].Depth)
	}
	if fields[1].Value != 7 || !fields[1].Known {
		t.Fatalf("nested field = %+v, want known value 7", fields[1])
	}
}

func TestDecodeEnforcesDepthBudget(t *testing.T) {
	cfg := wireConfig()
	cfg.MaxDepth = 1
	g := impl.NewProtobufWireDepthGuard(cfg, map[int]impl.WireKind{1: impl.KindNested})
	if _, err := g.Decode(encBytesField(1, encBytesField(1, nil))); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth error = %v, want ErrDepthBudget", err)
	}
}

func TestDecodeSkipsUnknownFields(t *testing.T) {
	g := impl.NewProtobufWireDepthGuard(wireConfig(), map[int]impl.WireKind{1: impl.KindVarint})
	data := wireKey(5, 0)
	data = appendVarint(data, 300)
	data = append(data, encBytesField(6, []byte("hi"))...)
	data = append(data, encFixed64Field(7, 0x0102030405060708)...)
	data = append(data, encFixed32Field(8, 0x0a0b0c0d)...)
	data = append(data, encVarintField(1, 9)...)
	report, err := g.Decode(data)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if report.Fields != 5 || report.Known != 1 || report.Unknown != 4 {
		t.Fatalf("report = %+v, want four unknown and one known field", report)
	}
	fields := g.Fields()
	if len(fields) != 5 || fields[1].Number != 6 || fields[1].Length != 2 || fields[1].Known {
		t.Fatalf("fields = %+v, want the unknown bytes field with length 2", fields)
	}
	if value, ok := g.Field(1); !ok || value.Value != 9 {
		t.Fatalf("Field(1) = %+v/%v, want trailing varint 9", value, ok)
	}
}

func TestSnapshotRestoreAndReset(t *testing.T) {
	schema := map[int]impl.WireKind{1: impl.KindVarint}
	g := impl.NewProtobufWireDepthGuard(wireConfig(), schema)
	if _, err := g.Decode(encVarintField(1, 5)); err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewProtobufWireDepthGuard(wireConfig(), schema)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Fields(), g.Fields()) {
		t.Fatalf("restored fields = %+v, want %+v", restored.Fields(), g.Fields())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if value, ok := restored.Field(1); !ok || value.Value != 5 {
		t.Fatalf("restored Field(1) = %+v/%v, want 5", value, ok)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if len(restored.Fields()) != 1 {
		t.Fatalf("fields after bad restore = %+v, want the restored field", restored.Fields())
	}
	restored.Reset()
	if len(restored.Fields()) != 0 || restored.Stats() != (impl.WireStats{}) {
		t.Fatalf("state after Reset = %+v/%+v, want empty", restored.Fields(), restored.Stats())
	}
}
