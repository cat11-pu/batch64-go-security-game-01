package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// Errors reported while loading schemas, building the resolution plan and
// applying it to one record.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNameMismatch   = errors.New("writer and reader record names do not match")
	ErrMissingDefault = errors.New("reader field has no writer field and no default")
	ErrTypeMismatch   = errors.New("writer and reader field types are not compatible")
	ErrFieldBudget    = errors.New("resolved field budget exhausted")
	ErrBranchBudget   = errors.New("union branch budget exhausted")
	ErrUnionIndex     = errors.New("union branch index out of range")
	ErrUnionBranch    = errors.New("writer union branch has no compatible reader branch")
	ErrNamedUnknown   = errors.New("named schema is not registered")
	ErrNamedConflict  = errors.New("named schema is already registered")
	ErrNamedCycle     = errors.New("named schema reference cycle")
	ErrDepthBudget    = errors.New("schema depth budget exhausted")
	ErrMissingValue   = errors.New("writer value is missing")
	ErrValueBudget    = errors.New("decoded value byte budget exhausted")
	ErrBadSnapshot    = errors.New("malformed schema resolution snapshot")
)

// FieldType is one schema kind understood by the resolution guard.
type FieldType int

// Schema kinds.
const (
	TypeNull FieldType = iota
	TypeBoolean
	TypeInt
	TypeLong
	TypeString
	TypeBytes
	TypeRecord
	TypeUnion
	TypeRef
)

// Field is one record field with its declared aliases and optional default.
type Field struct {
	Name       string
	Aliases    []string
	Type       Schema
	HasDefault bool
	Default    string
}

// Schema is one writer or reader schema node. A TypeRef node refers to a named
// schema registered with RegisterNamed.
type Schema struct {
	Kind     FieldType
	Name     string
	Aliases  []string
	Fields   []Field
	Branches []Schema
	Ref      string
}

// FieldPlan is one resolved reader field mapping.
type FieldPlan struct {
	ReaderField string
	WriterField string
	Defaulted   bool
	Default     string
	ReaderKind  FieldType
	WriterKind  FieldType
}

// ResolutionPlan is the fixed mapping built before any record is decoded.
type ResolutionPlan struct {
	ReaderName string
	WriterName string
	Fields     []FieldPlan
}

// SchemaConfig carries the bounds on schema depth, resolved fields, union
// branches and decoded value bytes. Non-positive values mean no bound.
type SchemaConfig struct {
	MaxDepth        int
	MaxFields       int
	MaxBranches     int
	MaxDecodedBytes int
}

// SchemaStats reports resolution and decode counters.
type SchemaStats struct {
	Resolved uint64
	Rejected uint64
	Decoded  uint64
	MaxDepth int
}

// SchemaError reports the failing schema path and detail.
type SchemaError struct {
	Code   error
	Path   string
	Detail string
}

// Error renders the schema failure.
func (e *SchemaError) Error() string {
	return fmt.Sprintf("%v at %s: %s", e.Code, e.Path, e.Detail)
}

// Unwrap exposes the concrete failure code.
func (e *SchemaError) Unwrap() error {
	return e.Code
}

func schemaError(code error, path, detail string) error {
	return &SchemaError{Code: code, Path: path, Detail: detail}
}

// AvroSchemaResolutionGuard owns the named schema table and the resolution
// plans built from writer and reader schemas.
type AvroSchemaResolutionGuard struct {
	cfg   SchemaConfig
	mu    sync.Mutex
	named map[string]Schema
	stats SchemaStats
}

// snapshotEnvelope is the versioned, self-describing payload emitted by
// Snapshot and accepted by Restore.
type snapshotEnvelope struct {
	Magic   string            `json:"magic"`
	Version int               `json:"version"`
	Config  SchemaConfig      `json:"config"`
	Stats   SchemaStats       `json:"stats"`
	Named   map[string]Schema `json:"named"`
}

const (
	snapshotMagic   = "gsb/batch64-go-safety-vuln-08:avro-schema-resolution-guard"
	snapshotVersion = 1
)

// NewAvroSchemaResolutionGuard builds an empty guard with the given bounds.
func NewAvroSchemaResolutionGuard(cfg SchemaConfig) *AvroSchemaResolutionGuard {
	return &AvroSchemaResolutionGuard{cfg: cfg, named: make(map[string]Schema)}
}

// Config returns the bounds the guard was built with.
func (g *AvroSchemaResolutionGuard) Config() SchemaConfig {
	return g.cfg
}

// RegisterNamed records one named schema definition. Registration is not
// counted in the resolution stats.
func (g *AvroSchemaResolutionGuard) RegisterNamed(name string, schema Schema) error {
	if name == "" {
		return schemaError(ErrInvalidRequest, "register", "named schema requires a non-empty name")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.named[name]; exists {
		return schemaError(ErrNamedConflict, "named:"+name, "named schema is already registered")
	}
	g.named[name] = schema
	return nil
}

// Resolve builds and validates the field mapping from the writer schema to the
// reader schema. The returned plan is fully fixed: later mutations of the
// input schema objects cannot affect Decode.
func (g *AvroSchemaResolutionGuard) Resolve(writer, reader Schema) (ResolutionPlan, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	plan, observedDepth, err := g.resolveLocked(writer, reader)
	if err != nil {
		g.stats.Rejected++
		return ResolutionPlan{}, err
	}
	g.stats.Resolved++
	if observedDepth > g.stats.MaxDepth {
		g.stats.MaxDepth = observedDepth
	}
	return plan, nil
}

func (g *AvroSchemaResolutionGuard) resolveLocked(writer, reader Schema) (ResolutionPlan, int, error) {
	if !validKind(writer.Kind) {
		return ResolutionPlan{}, 0, schemaError(ErrInvalidRequest, "writer",
			fmt.Sprintf("illegal schema kind %d", int(writer.Kind)))
	}
	if !validKind(reader.Kind) {
		return ResolutionPlan{}, 0, schemaError(ErrInvalidRequest, "reader",
			fmt.Sprintf("illegal schema kind %d", int(reader.Kind)))
	}

	res := &resolver{cfg: g.cfg, named: g.named}

	if writer.Kind == TypeRecord && reader.Kind == TypeRecord {
		plan, err := res.resolveRecord(writer, reader)
		return plan, res.maxDepth, err
	}

	compatible, err := res.checkPair(writer, reader, 1, newNameStack(), newNameStack())
	if err != nil {
		return ResolutionPlan{}, res.maxDepth, err
	}
	if !compatible {
		return ResolutionPlan{}, res.maxDepth, schemaError(ErrTypeMismatch, "top-level",
			"writer and reader schema categories are not compatible")
	}
	return ResolutionPlan{ReaderName: reader.Name, WriterName: writer.Name}, res.maxDepth, nil
}

// Compatible reports whether one writer type can be read with one reader
// type. Ordinary incompatibility yields (false, nil); structural faults such
// as unknown references or budget exhaustion are returned as errors.
func (g *AvroSchemaResolutionGuard) Compatible(writer, reader Schema) (bool, error) {
	if !validKind(writer.Kind) || !validKind(reader.Kind) {
		return false, schemaError(ErrInvalidRequest, "compatible", "schema kind is not legal")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	res := &resolver{cfg: g.cfg, named: g.named}
	return res.checkPair(writer, reader, 1, newNameStack(), newNameStack())
}

// SelectBranch returns one union branch by its writer branch index. The index
// range is validated before the branch is handed out, so an out-of-range
// index is rejected instead of being silently interpreted as another branch.
func (g *AvroSchemaResolutionGuard) SelectBranch(union Schema, index int) (Schema, error) {
	if union.Kind != TypeUnion {
		return Schema{}, schemaError(ErrInvalidRequest, "union", "schema is not a union")
	}
	if index < 0 || index >= len(union.Branches) {
		return Schema{}, schemaError(ErrUnionIndex, fmt.Sprintf("union[%d]", index),
			fmt.Sprintf("branch index %d is out of range for %d branches", index, len(union.Branches)))
	}
	return union.Branches[index], nil
}

// Decode applies one fixed plan to the writer values. It only reads the
// mappings and defaults captured in the plan; it never re-consults the schema
// registry or rebuilds a mapping.
func (g *AvroSchemaResolutionGuard) Decode(plan ResolutionPlan, values map[string]string) (map[string]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	output := make(map[string]string, len(plan.Fields))
	totalBytes := 0
	for _, fieldPlan := range plan.Fields {
		value := fieldPlan.Default
		if !fieldPlan.Defaulted {
			raw, ok := values[fieldPlan.WriterField]
			if !ok {
				return nil, schemaError(ErrMissingValue, "field:"+fieldPlan.ReaderField,
					fmt.Sprintf("writer value for mapped field %q is missing", fieldPlan.WriterField))
			}
			value = raw
		}
		output[fieldPlan.ReaderField] = value
		totalBytes += len(value)
	}

	if g.cfg.MaxDecodedBytes > 0 && totalBytes > g.cfg.MaxDecodedBytes {
		return nil, schemaError(ErrValueBudget, "decoded-record",
			fmt.Sprintf("decoded values total %d bytes, MaxDecodedBytes is %d", totalBytes, g.cfg.MaxDecodedBytes))
	}

	g.stats.Decoded++
	return output, nil
}

// Stats reports resolution and decode counters.
func (g *AvroSchemaResolutionGuard) Stats() SchemaStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// ResetStats clears all counters.
func (g *AvroSchemaResolutionGuard) ResetStats() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats = SchemaStats{}
}

// Snapshot exports the bounds, the named schema table and the counters.
func (g *AvroSchemaResolutionGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  g.cfg,
		Stats:   g.stats,
		Named:   make(map[string]Schema, len(g.named)),
	}
	for name, schema := range g.named {
		payload.Named[name] = schema
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, schemaError(ErrBadSnapshot, "snapshot", err.Error())
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. An empty or
// unrecognized payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (g *AvroSchemaResolutionGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return schemaError(ErrBadSnapshot, "snapshot", "empty snapshot payload")
	}

	var payload snapshotEnvelope
	if err := json.Unmarshal(data, &payload); err != nil {
		return schemaError(ErrBadSnapshot, "snapshot", "payload is not a recognizable snapshot: "+err.Error())
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return schemaError(ErrBadSnapshot, "snapshot", "snapshot magic or version is not recognized")
	}
	if payload.Named == nil {
		payload.Named = make(map[string]Schema)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = payload.Config
	g.stats = payload.Stats
	g.named = payload.Named
	return nil
}

// nameStack is the active chain of named definitions being expanded on one
// traversal side. It distinguishes a pure reference cycle from a recursive
// record self-reference.
type nameStack struct {
	names []string
}

func newNameStack() *nameStack {
	return &nameStack{}
}

func (s *nameStack) indexOf(name string) int {
	for index, candidate := range s.names {
		if candidate == name {
			return index
		}
	}
	return -1
}

func (s *nameStack) push(name string) {
	s.names = append(s.names, name)
}

func (s *nameStack) pop() {
	if len(s.names) > 0 {
		s.names = s.names[:len(s.names)-1]
	}
}

// resolver carries one Resolve/Compatible traversal: the configured bounds,
// the shared named table and the deepest layer observed.
type resolver struct {
	cfg      SchemaConfig
	named    map[string]Schema
	maxDepth int
}

func validKind(kind FieldType) bool {
	switch kind {
	case TypeNull, TypeBoolean, TypeInt, TypeLong, TypeString, TypeBytes,
		TypeRecord, TypeUnion, TypeRef:
		return true
	default:
		return false
	}
}

func kindName(kind FieldType) string {
	switch kind {
	case TypeNull:
		return "null"
	case TypeBoolean:
		return "boolean"
	case TypeInt:
		return "int"
	case TypeLong:
		return "long"
	case TypeString:
		return "string"
	case TypeBytes:
		return "bytes"
	case TypeRecord:
		return "record"
	case TypeUnion:
		return "union"
	case TypeRef:
		return "ref"
	default:
		return fmt.Sprintf("kind(%d)", int(kind))
	}
}

// noteDepth enforces the depth cap. The top-level schema is layer 1; entering
// a record or a named reference adds one layer. Non-positive MaxDepth means
// unlimited.
func (r *resolver) noteDepth(depth int) error {
	if r.cfg.MaxDepth > 0 && depth > r.cfg.MaxDepth {
		return schemaError(ErrDepthBudget, "schema-depth",
			fmt.Sprintf("depth %d exceeds MaxDepth %d", depth, r.cfg.MaxDepth))
	}
	if depth > r.maxDepth {
		r.maxDepth = depth
	}
	return nil
}

// childDepth computes the layer of a child schema reached from a node at
// parentDepth. A record or named reference entry adds exactly one layer.
func childDepth(writerChild, readerChild Schema, parentDepth int) int {
	depth := parentDepth
	if writerChild.Kind == TypeRecord || writerChild.Kind == TypeRef {
		depth = parentDepth + 1
	}
	if readerChild.Kind == TypeRecord || readerChild.Kind == TypeRef {
		if parentDepth+1 > depth {
			depth = parentDepth + 1
		}
	}
	return depth
}

// recordNameMatches applies the record name rule: the writer record name must
// equal the reader record name or one of the reader record aliases.
func recordNameMatches(writerName string, reader Schema) bool {
	if writerName == reader.Name {
		return true
	}
	for _, alias := range reader.Aliases {
		if alias == writerName {
			return true
		}
	}
	return false
}

// matchWriterField resolves one reader field against the writer fields. Exact
// name matching wins; only when it fails are the reader field aliases tried in
// declaration order. Comparison is case-sensitive and the result is independent
// of the writer field declaration order.
func matchWriterField(readerField Field, writerFields []Field) *Field {
	for index := range writerFields {
		if writerFields[index].Name == readerField.Name {
			return &writerFields[index]
		}
	}
	for _, alias := range readerField.Aliases {
		for index := range writerFields {
			if writerFields[index].Name == alias {
				return &writerFields[index]
			}
		}
	}
	return nil
}

// primitiveCompatible implements the primitive read rules: identical categories
// are readable and int widens to long. Every other cross-category pair is
// incompatible (including long->int narrowing and string<->bytes).
func primitiveCompatible(writer, reader FieldType) bool {
	if writer == reader {
		return true
	}
	return writer == TypeInt && reader == TypeLong
}

// resolveRecord builds the fixed reader-ordered field plan for one top-level
// record pair. All mapping and default decisions are made here, once.
func (r *resolver) resolveRecord(writer, reader Schema) (ResolutionPlan, error) {
	if err := r.noteDepth(1); err != nil {
		return ResolutionPlan{}, err
	}
	if !recordNameMatches(writer.Name, reader) {
		return ResolutionPlan{}, schemaError(ErrNameMismatch, "record:"+reader.Name,
			fmt.Sprintf("writer record name %q does not match reader name %q or aliases %v",
				writer.Name, reader.Name, reader.Aliases))
	}

	plan := ResolutionPlan{ReaderName: reader.Name, WriterName: writer.Name}
	for _, readerField := range reader.Fields {
		fieldPlan := FieldPlan{
			ReaderField: readerField.Name,
			ReaderKind:  readerField.Type.Kind,
			Default:     readerField.Default,
		}

		writerField := matchWriterField(readerField, writer.Fields)
		if writerField == nil {
			if !readerField.HasDefault {
				return ResolutionPlan{}, schemaError(ErrMissingDefault,
					"record:"+reader.Name+".field:"+readerField.Name,
					"no writer field matches by exact name or alias and the reader field declares no default")
			}
			fieldPlan.Defaulted = true
		} else {
			fieldPlan.WriterField = writerField.Name
			fieldPlan.WriterKind = writerField.Type.Kind

			fieldDepth := childDepth(writerField.Type, readerField.Type, 1)
			compatible, err := r.checkPair(writerField.Type, readerField.Type, fieldDepth,
				newNameStack(), newNameStack())
			if err != nil {
				return ResolutionPlan{}, err
			}
			if !compatible {
				return ResolutionPlan{}, schemaError(ErrTypeMismatch,
					"field:"+readerField.Name,
					fmt.Sprintf("writer kind %s is not readable as reader kind %s",
						kindName(writerField.Type.Kind), kindName(readerField.Type.Kind)))
			}
		}

		plan.Fields = append(plan.Fields, fieldPlan)
		if r.cfg.MaxFields > 0 && len(plan.Fields) > r.cfg.MaxFields {
			return ResolutionPlan{}, schemaError(ErrFieldBudget, "record:"+reader.Name,
				fmt.Sprintf("plan resolves %d fields but MaxFields is %d", len(plan.Fields), r.cfg.MaxFields))
		}
	}

	return plan, nil
}

// checkPair validates one writer/reader schema pair. It returns
// (false, nil) for an ordinary incompatibility and a non-nil error for
// structural, reference or budget failures.
func (r *resolver) checkPair(writer, reader Schema, depth int, writerStack, readerStack *nameStack) (bool, error) {
	if !validKind(writer.Kind) {
		return false, schemaError(ErrInvalidRequest, "writer",
			fmt.Sprintf("illegal schema kind %d", int(writer.Kind)))
	}
	if !validKind(reader.Kind) {
		return false, schemaError(ErrInvalidRequest, "reader",
			fmt.Sprintf("illegal schema kind %d", int(reader.Kind)))
	}
	if err := r.noteDepth(depth); err != nil {
		return false, err
	}

	if writer.Kind == TypeRef {
		return r.checkWriterRef(writer, reader, depth, writerStack, readerStack)
	}
	if reader.Kind == TypeRef {
		return r.checkReaderRef(writer, reader, depth, writerStack, readerStack)
	}

	switch writer.Kind {
	case TypeUnion:
		return r.checkUnionPair(writer, reader, depth, writerStack, readerStack)
	case TypeRecord:
		return r.checkRecordPair(writer, reader, depth, writerStack, readerStack)
	default:
		return primitiveCompatible(writer.Kind, reader.Kind), nil
	}
}

func (r *resolver) checkWriterRef(writer, reader Schema, depth int, writerStack, readerStack *nameStack) (bool, error) {
	target, recursiveLeaf, err := r.enterNamedRef(writer.Ref, writerStack)
	if err != nil {
		return false, err
	}
	if recursiveLeaf {
		return true, nil
	}
	defer writerStack.pop()
	return r.checkPair(target, reader, depth, writerStack, readerStack)
}

func (r *resolver) checkReaderRef(writer, reader Schema, depth int, writerStack, readerStack *nameStack) (bool, error) {
	target, recursiveLeaf, err := r.enterNamedRef(reader.Ref, readerStack)
	if err != nil {
		return false, err
	}
	if recursiveLeaf {
		return true, nil
	}
	defer readerStack.pop()
	return r.checkPair(writer, target, depth, writerStack, readerStack)
}

// enterNamedRef resolves one reference hop on one traversal side. The name is
// pushed while its definition is checked and popped by the caller. A back-edge
// to a record-backed definition is a recursive self-reference: the repeated
// occurrence is truncated as a recursive leaf. A back-edge inside a chain of
// pure reference nodes that never reaches a record is ErrNamedCycle.
func (r *resolver) enterNamedRef(name string, stack *nameStack) (Schema, bool, error) {
	target, ok := r.named[name]
	if !ok {
		return Schema{}, false, schemaError(ErrNamedUnknown, "ref:"+name,
			"named schema is not registered")
	}
	if index := stack.indexOf(name); index >= 0 {
		if r.isPureRefCycle(stack.names[index:]) {
			return Schema{}, false, schemaError(ErrNamedCycle, "ref:"+name,
				"pure reference chain loops before reaching a record definition")
		}
		return Schema{}, true, nil
	}
	stack.push(name)
	return target, false, nil
}

func (r *resolver) isPureRefCycle(cycleSegment []string) bool {
	for _, name := range cycleSegment {
		if definition, ok := r.named[name]; ok && definition.Kind != TypeRef {
			return false
		}
	}
	return true
}

// checkUnionPair enforces the union rules: both sides must be unions with at
// least one branch, branch counts are capped, and every writer branch selected
// by its writer index must find a compatible reader branch.
func (r *resolver) checkUnionPair(writer, reader Schema, depth int, writerStack, readerStack *nameStack) (bool, error) {
	if len(writer.Branches) == 0 || len(reader.Branches) == 0 {
		return false, schemaError(ErrInvalidRequest, "union", "union schemas must contain at least one branch")
	}
	if r.cfg.MaxBranches > 0 &&
		(len(writer.Branches) > r.cfg.MaxBranches || len(reader.Branches) > r.cfg.MaxBranches) {
		return false, schemaError(ErrBranchBudget, "union",
			fmt.Sprintf("writer has %d branches and reader has %d, MaxBranches is %d",
				len(writer.Branches), len(reader.Branches), r.cfg.MaxBranches))
	}

	for index, writerBranch := range writer.Branches {
		if index < 0 || index >= len(writer.Branches) {
			return false, schemaError(ErrUnionIndex, fmt.Sprintf("union[%d]", index),
				"writer branch index is out of range before compatibility is checked")
		}

		matched := false
		for _, readerBranch := range reader.Branches {
			branchDepth := childDepth(writerBranch, readerBranch, depth)
			compatible, err := r.checkPair(writerBranch, readerBranch, branchDepth,
				writerStack, readerStack)
			if err != nil {
				return false, err
			}
			if compatible {
				matched = true
				break
			}
		}
		if !matched {
			return false, schemaError(ErrUnionBranch, fmt.Sprintf("union.writer-branch[%d]", index),
				fmt.Sprintf("writer branch %s has no compatible reader branch", kindName(writerBranch.Kind)))
		}
	}
	return true, nil
}

// checkRecordPair validates a nested record pair. Name/alias rules and field
// type compatibility apply recursively so depth, reference and cycle bounds
// are enforced through the whole schema tree.
func (r *resolver) checkRecordPair(writer, reader Schema, depth int, writerStack, readerStack *nameStack) (bool, error) {
	if !recordNameMatches(writer.Name, reader) {
		return false, schemaError(ErrNameMismatch, "record:"+reader.Name,
			fmt.Sprintf("writer record name %q does not match reader name %q or aliases %v",
				writer.Name, reader.Name, reader.Aliases))
	}

	for _, readerField := range reader.Fields {
		writerField := matchWriterField(readerField, writer.Fields)
		if writerField == nil {
			if readerField.HasDefault {
				continue
			}
			return false, schemaError(ErrMissingDefault,
				"record:"+reader.Name+".field:"+readerField.Name,
				"nested reader field has no matching writer field and no default")
		}

		fieldDepth := childDepth(writerField.Type, readerField.Type, depth)
		compatible, err := r.checkPair(writerField.Type, readerField.Type, fieldDepth,
			writerStack, readerStack)
		if err != nil {
			return false, err
		}
		if !compatible {
			return false, schemaError(ErrTypeMismatch, "field:"+readerField.Name,
				fmt.Sprintf("writer kind %s is not readable as reader kind %s",
					kindName(writerField.Type.Kind), kindName(readerField.Type.Kind)))
		}
	}
	return true, nil
}
