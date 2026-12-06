package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ProtobufWireDepthGuard owns the schema, the field list and the budgets used
// while decoding one message.
type ProtobufWireDepthGuard struct {
	cfg    WireConfig
	schema map[int]WireKind
	mu     sync.Mutex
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
	return WireReport{}, errNotImplemented
}

// Fields returns the fields of the last successful decode.
func (g *ProtobufWireDepthGuard) Fields() []DecodedField {
	return nil
}

// Field returns the last recorded occurrence of one field number.
func (g *ProtobufWireDepthGuard) Field(number int) (DecodedField, bool) {
	return DecodedField{}, false
}

// Stats reports successful decodes, recorded fields and rejections.
func (g *ProtobufWireDepthGuard) Stats() WireStats {
	return WireStats{}
}

// Reset drops the recorded fields and report.
func (g *ProtobufWireDepthGuard) Reset() {
}

// Snapshot exports the recorded fields, report and counters.
func (g *ProtobufWireDepthGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the recorded state from a snapshot.
func (g *ProtobufWireDepthGuard) Restore(data []byte) error {
	return errNotImplemented
}
