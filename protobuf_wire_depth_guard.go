package task

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
)

const (
	wireTypeVarint  = 0
	wireTypeFixed64 = 1
	wireTypeLength  = 2
	wireTypeFixed32 = 5

	maxFieldNumber  = uint64(1<<29 - 1)
	maxVarintBytes  = 10
	snapshotFormat  = "gsb/batch64-go-safety-vuln-02/protobuf-wire-depth-guard"
	snapshotVersion = 1
)

// Errors reported while decoding protocol message fields.
var (
	ErrInvalidConfig    = errors.New("invalid wire configuration")
	ErrInvalidSchema    = errors.New("invalid wire schema")
	ErrZeroField        = errors.New("field number zero")
	ErrFieldNumber      = errors.New("field number out of range")
	ErrWireType         = errors.New("unsupported wire type")
	ErrWireTypeMismatch = errors.New("wire type does not match the schema")
	ErrTruncated        = errors.New("truncated field")
	ErrVarintTooLong    = errors.New("varint too long")
	ErrVarintNotMinimal = errors.New("varint is not minimally encoded")
	ErrLengthTooLong    = errors.New("length exceeds the remaining bytes")
	ErrDepthBudget      = errors.New("nesting depth budget exhausted")
	ErrFieldBudget      = errors.New("field budget exhausted")
	ErrDecodeBudget     = errors.New("decoded byte budget exhausted")
	ErrBadSnapshot      = errors.New("malformed wire report snapshot")
)

// WireKind is the declared type of one known field.
type WireKind int

// Supported declared field kinds.
const (
	KindVarint WireKind = iota
	KindFixed64
	KindBytes
	KindFixed32
	KindNested
)

// WireConfig carries the bounds enforced while decoding one message.
type WireConfig struct {
	MaxDepth        int
	MaxFields       int
	MaxDecodedBytes int
	MaxVarintBytes  int
}

// DecodedField is one field value found while decoding.
type DecodedField struct {
	Number   int
	WireType int
	Length   int
	Value    uint64
	Depth    int
	Known    bool
}

// WireReport is the outcome of one successful decode.
type WireReport struct {
	Fields       int
	Known        int
	Unknown      int
	MaxDepth     int
	DecodedBytes int
}

// WireStats reports successful decodes, recorded fields and rejections.
type WireStats struct {
	Messages int
	Fields   int
	Rejected int
}

type wireSnapshot struct {
	Format  string         `json:"format"`
	Version int            `json:"version"`
	Fields  []DecodedField `json:"fields"`
	Report  WireReport     `json:"report"`
	Stats   WireStats      `json:"stats"`
}

// ProtobufWireDepthGuard owns the schema, the field list and the budgets used
// while decoding one message.
type ProtobufWireDepthGuard struct {
	cfg    WireConfig
	schema map[int]WireKind
	mu     sync.Mutex

	fields []DecodedField
	report WireReport
	stats  WireStats
}

type wireDecoder struct {
	cfg    WireConfig
	schema map[int]WireKind
	fields []DecodedField
}

// NewProtobufWireDepthGuard builds a guard with the given bounds and schema.
func NewProtobufWireDepthGuard(cfg WireConfig, schema map[int]WireKind) *ProtobufWireDepthGuard {
	copied := make(map[int]WireKind, len(schema))
	for number, kind := range schema {
		copied[number] = kind
	}
	return &ProtobufWireDepthGuard{cfg: cfg, schema: copied}
}

// Config returns the bounds the guard was built with.
func (g *ProtobufWireDepthGuard) Config() WireConfig {
	return g.cfg
}

// Schema returns a copy of the declared field table.
func (g *ProtobufWireDepthGuard) Schema() map[int]WireKind {
	copied := make(map[int]WireKind, len(g.schema))
	for number, kind := range g.schema {
		copied[number] = kind
	}
	return copied
}

// Decode parses one whole message and rejects it as a unit on any violation.
func (g *ProtobufWireDepthGuard) Decode(data []byte) (WireReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateWireConfig(g.cfg); err != nil {
		g.stats.Rejected++
		return WireReport{}, err
	}
	if err := validateWireSchema(g.schema); err != nil {
		g.stats.Rejected++
		return WireReport{}, err
	}

	decoder := &wireDecoder{
		cfg:    g.cfg,
		schema: g.schema,
		fields: make([]DecodedField, 0),
	}
	decodedBytes, err := decoder.decodeMessage(data, 0)
	if err != nil {
		g.stats.Rejected++
		return WireReport{}, err
	}

	known, unknown, maxDepth := summarizeFields(decoder.fields)
	report := WireReport{
		Fields:       len(decoder.fields),
		Known:        known,
		Unknown:      unknown,
		MaxDepth:     maxDepth,
		DecodedBytes: decodedBytes,
	}

	g.fields = decoder.fields
	g.report = report
	g.stats.Messages++
	g.stats.Fields += report.Fields
	return report, nil
}

// Fields returns the fields of the last successful decode.
func (g *ProtobufWireDepthGuard) Fields() []DecodedField {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneDecodedFields(g.fields)
}

// Field returns the last recorded occurrence of one field number.
func (g *ProtobufWireDepthGuard) Field(number int) (DecodedField, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for index := len(g.fields) - 1; index >= 0; index-- {
		if g.fields[index].Number == number {
			return g.fields[index], true
		}
	}
	return DecodedField{}, false
}

// Stats reports successful decodes, recorded fields and rejections.
func (g *ProtobufWireDepthGuard) Stats() WireStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Reset drops the recorded fields and report.
func (g *ProtobufWireDepthGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fields = nil
	g.report = WireReport{}
	g.stats = WireStats{}
}

// Snapshot exports the recorded fields, report and counters.
func (g *ProtobufWireDepthGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := wireSnapshot{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Fields:  cloneDecodedFields(g.fields),
		Report:  g.report,
		Stats:   g.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the recorded state from a snapshot.
func (g *ProtobufWireDepthGuard) Restore(data []byte) error {
	var snapshot wireSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil ||
		snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	fields := cloneDecodedFields(snapshot.Fields)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fields = fields
	g.report = snapshot.Report
	g.stats = snapshot.Stats
	return nil
}

func validateWireConfig(cfg WireConfig) error {
	if cfg.MaxDepth <= 0 ||
		cfg.MaxFields <= 0 ||
		cfg.MaxDecodedBytes <= 0 ||
		cfg.MaxVarintBytes <= 0 ||
		cfg.MaxVarintBytes > maxVarintBytes {
		return ErrInvalidConfig
	}
	return nil
}

func validateWireSchema(schema map[int]WireKind) error {
	for number, kind := range schema {
		if number <= 0 || kind < KindVarint || kind > KindNested {
			return ErrInvalidSchema
		}
	}
	return nil
}

func (d *wireDecoder) decodeMessage(data []byte, level int) (int, error) {
	cursor := data
	messageBytes := 0

	for len(cursor) > 0 {
		key, keySize, err := readWireVarint(cursor, d.cfg.MaxVarintBytes)
		if err != nil {
			return 0, err
		}
		cursor = cursor[keySize:]

		fieldNumber64 := key >> 3
		wireType := int(key & 0x07)
		if fieldNumber64 == 0 {
			return 0, ErrZeroField
		}
		if fieldNumber64 > maxFieldNumber {
			return 0, ErrFieldNumber
		}
		if wireType != wireTypeVarint && wireType != wireTypeFixed64 &&
			wireType != wireTypeLength && wireType != wireTypeFixed32 {
			return 0, ErrWireType
		}

		number := int(fieldNumber64)
		kind, known := d.schema[number]
		if !wireKindMatches(kind, known, wireType) {
			return 0, ErrWireTypeMismatch
		}
		if len(d.fields) >= d.cfg.MaxFields {
			return 0, ErrFieldBudget
		}

		field := DecodedField{
			Number:   number,
			WireType: wireType,
			Depth:    level + 1,
			Known:    known,
		}

		switch wireType {
		case wireTypeVarint:
			value, size, err := readWireVarint(cursor, d.cfg.MaxVarintBytes)
			if err != nil {
				return 0, err
			}
			cursor = cursor[size:]
			field.Value = value
			field.Length = size
			messageBytes, err = chargeWireBytes(messageBytes, size, d.cfg.MaxDecodedBytes)
			if err != nil {
				return 0, err
			}
			d.fields = append(d.fields, field)

		case wireTypeFixed64:
			if len(cursor) < 8 {
				return 0, ErrTruncated
			}
			field.Value = binary.LittleEndian.Uint64(cursor)
			cursor = cursor[8:]
			field.Length = 8
			messageBytes, err = chargeWireBytes(messageBytes, 8, d.cfg.MaxDecodedBytes)
			if err != nil {
				return 0, err
			}
			d.fields = append(d.fields, field)

		case wireTypeFixed32:
			if len(cursor) < 4 {
				return 0, ErrTruncated
			}
			field.Value = uint64(binary.LittleEndian.Uint32(cursor))
			cursor = cursor[4:]
			field.Length = 4
			messageBytes, err = chargeWireBytes(messageBytes, 4, d.cfg.MaxDecodedBytes)
			if err != nil {
				return 0, err
			}
			d.fields = append(d.fields, field)

		case wireTypeLength:
			length64, lengthSize, err := readWireVarint(cursor, d.cfg.MaxVarintBytes)
			if err != nil {
				return 0, err
			}
			cursor = cursor[lengthSize:]
			if length64 > uint64(len(cursor)) {
				return 0, ErrLengthTooLong
			}

			payloadLength := int(length64)
			payload := cursor[:payloadLength]
			cursor = cursor[payloadLength:]
			field.Length = payloadLength

			if known && kind == KindNested {
				nextLevel := level + 1
				if nextLevel > d.cfg.MaxDepth {
					return 0, ErrDepthBudget
				}
				messageBytes, err = chargeWireBytes(messageBytes, payloadLength, d.cfg.MaxDecodedBytes)
				if err != nil {
					return 0, err
				}

				d.fields = append(d.fields, field)
				if _, err := d.decodeMessage(payload, nextLevel); err != nil {
					return 0, err
				}
				continue
			}

			messageBytes, err = chargeWireBytes(messageBytes, payloadLength, d.cfg.MaxDecodedBytes)
			if err != nil {
				return 0, err
			}
			if known && isPackedNumericKind(kind) {
				lastValue, err := decodePackedNumeric(payload, kind, d.cfg.MaxVarintBytes)
				if err != nil {
					return 0, err
				}
				field.Value = lastValue
			}
			d.fields = append(d.fields, field)
		}
	}

	return messageBytes, nil
}

func readWireVarint(data []byte, maxBytes int) (uint64, int, error) {
	var value uint64
	for offset := 0; offset < maxBytes; offset++ {
		if len(data) == 0 {
			return 0, 0, ErrTruncated
		}
		current := data[0]
		data = data[1:]

		if offset == maxBytes-1 && current&0x80 != 0 {
			return 0, 0, ErrVarintTooLong
		}
		if offset > 0 && current == 0 {
			return 0, 0, ErrVarintNotMinimal
		}
		if offset == maxVarintBytes-1 && current&0x7f > 1 {
			return 0, 0, ErrVarintTooLong
		}

		value |= uint64(current&0x7f) << (7 * offset)
		if current&0x80 == 0 {
			return value, offset + 1, nil
		}
	}
	return 0, 0, ErrVarintTooLong
}

func chargeWireBytes(used int, added int, limit int) (int, error) {
	if used < 0 || added < 0 || limit <= 0 || used > limit || added > limit-used {
		return used, ErrDecodeBudget
	}
	return used + added, nil
}

func wireKindMatches(kind WireKind, known bool, wireType int) bool {
	if !known {
		return true
	}

	switch kind {
	case KindVarint:
		return wireType == wireTypeVarint || wireType == wireTypeLength
	case KindFixed64:
		return wireType == wireTypeFixed64 || wireType == wireTypeLength
	case KindBytes:
		return wireType == wireTypeLength
	case KindFixed32:
		return wireType == wireTypeFixed32 || wireType == wireTypeLength
	case KindNested:
		return wireType == wireTypeLength
	default:
		return false
	}
}

func isPackedNumericKind(kind WireKind) bool {
	return kind == KindVarint || kind == KindFixed64 || kind == KindFixed32
}

func decodePackedNumeric(payload []byte, kind WireKind, maxVarintBytes int) (uint64, error) {
	switch kind {
	case KindVarint:
		var last uint64
		for len(payload) > 0 {
			value, size, err := readWireVarint(payload, maxVarintBytes)
			if err != nil {
				return 0, err
			}
			payload = payload[size:]
			last = value
		}
		return last, nil

	case KindFixed64:
		if len(payload)%8 != 0 {
			return 0, ErrTruncated
		}
		var last uint64
		for len(payload) > 0 {
			last = binary.LittleEndian.Uint64(payload)
			payload = payload[8:]
		}
		return last, nil

	case KindFixed32:
		if len(payload)%4 != 0 {
			return 0, ErrTruncated
		}
		var last uint64
		for len(payload) > 0 {
			last = uint64(binary.LittleEndian.Uint32(payload))
			payload = payload[4:]
		}
		return last, nil

	default:
		return 0, ErrWireTypeMismatch
	}
}

func summarizeFields(fields []DecodedField) (known int, unknown int, maxDepth int) {
	for _, field := range fields {
		if field.Known {
			known++
		} else {
			unknown++
		}
		if field.Depth > maxDepth {
			maxDepth = field.Depth
		}
	}
	return known, unknown, maxDepth
}

func cloneDecodedFields(fields []DecodedField) []DecodedField {
	cloned := make([]DecodedField, len(fields))
	copy(cloned, fields)
	return cloned
}
