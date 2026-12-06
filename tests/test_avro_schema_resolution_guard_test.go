package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-vuln-08"
)

func newSchemaGuard(depth, fields, branches, bytes int) *impl.AvroSchemaResolutionGuard {
	return impl.NewAvroSchemaResolutionGuard(impl.SchemaConfig{
		MaxDepth:        depth,
		MaxFields:       fields,
		MaxBranches:     branches,
		MaxDecodedBytes: bytes,
	})
}

func intSchema() impl.Schema { return impl.Schema{Kind: impl.TypeInt} }

func longSchema() impl.Schema { return impl.Schema{Kind: impl.TypeLong} }

func stringSchema() impl.Schema { return impl.Schema{Kind: impl.TypeString} }

func recordSchema(name string, fields ...impl.Field) impl.Schema {
	return impl.Schema{Kind: impl.TypeRecord, Name: name, Fields: fields}
}

func unionSchema(branches ...impl.Schema) impl.Schema {
	return impl.Schema{Kind: impl.TypeUnion, Branches: branches}
}

func field(name string, typ impl.Schema) impl.Field {
	return impl.Field{Name: name, Type: typ}
}

func TestConfigAndRegisterValidation(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	cfg := g.Config()
	if cfg.MaxDepth != 4 || cfg.MaxFields != 8 || cfg.MaxBranches != 4 || cfg.MaxDecodedBytes != 64 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if err := g.RegisterNamed("", recordSchema("A")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterNamed("A", recordSchema("A")); err != nil {
		t.Fatalf("RegisterNamed failed: %v", err)
	}
	if err := g.RegisterNamed("A", recordSchema("A")); !errors.Is(err, impl.ErrNamedConflict) {
		t.Fatalf("duplicate name error = %v, want ErrNamedConflict", err)
	}
	writer := recordSchema("W", field("x", impl.Schema{Kind: impl.TypeRef, Ref: "Missing"}))
	reader := recordSchema("W", field("x", impl.Schema{Kind: impl.TypeRef, Ref: "Missing"}))
	if _, err := g.Resolve(writer, reader); !errors.Is(err, impl.ErrNamedUnknown) {
		t.Fatalf("unknown ref error = %v, want ErrNamedUnknown", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Resolved != 0 {
		t.Fatalf("stats = %+v, want one rejected resolution", stats)
	}
}

func TestPrimitiveCompatibility(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	plan, err := g.Resolve(stringSchema(), stringSchema())
	if err != nil {
		t.Fatalf("Resolve(string, string) failed: %v", err)
	}
	if len(plan.Fields) != 0 {
		t.Fatalf("primitive plan fields = %d, want 0", len(plan.Fields))
	}
	cases := []struct {
		writer impl.Schema
		reader impl.Schema
		want   bool
	}{
		{intSchema(), longSchema(), true},
		{longSchema(), intSchema(), false},
		{stringSchema(), impl.Schema{Kind: impl.TypeBytes}, false},
		{impl.Schema{Kind: impl.TypeNull}, impl.Schema{Kind: impl.TypeNull}, true},
	}
	for i, c := range cases {
		got, err := g.Compatible(c.writer, c.reader)
		if err != nil {
			t.Fatalf("case %d Compatible failed: %v", i, err)
		}
		if got != c.want {
			t.Fatalf("case %d Compatible = %v, want %v", i, got, c.want)
		}
	}
	if _, err := g.Resolve(longSchema(), intSchema()); !errors.Is(err, impl.ErrTypeMismatch) {
		t.Fatalf("narrowing error = %v, want ErrTypeMismatch", err)
	}
}

func TestRecordNameAndReaderAlias(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := recordSchema("Order", field("id", intSchema()))
	reader := recordSchema("Purchase", field("id", intSchema()))
	reader.Aliases = []string{"Order"}
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve with an alias failed: %v", err)
	}
	if plan.ReaderName != "Purchase" || plan.WriterName != "Order" {
		t.Fatalf("plan names = %q/%q, want Purchase/Order", plan.ReaderName, plan.WriterName)
	}
	if len(plan.Fields) != 1 || plan.Fields[0].ReaderField != "id" || plan.Fields[0].WriterField != "id" {
		t.Fatalf("plan fields = %+v, want the id mapping", plan.Fields)
	}
	noAlias := recordSchema("Purchase", field("id", intSchema()))
	if _, err := g.Resolve(writer, noAlias); !errors.Is(err, impl.ErrNameMismatch) {
		t.Fatalf("missing alias error = %v, want ErrNameMismatch", err)
	}
}

func TestFieldPlanByNameAndAlias(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := recordSchema("R", field("name", stringSchema()), field("age", intSchema()))
	reader := recordSchema("R",
		impl.Field{Name: "full_name", Aliases: []string{"name"}, Type: stringSchema()},
		field("age", intSchema()),
	)
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(plan.Fields) != 2 {
		t.Fatalf("plan fields = %d, want 2", len(plan.Fields))
	}
	first := plan.Fields[0]
	if first.ReaderField != "full_name" || first.WriterField != "name" {
		t.Fatalf("first mapping = %+v, want full_name<-name", first)
	}
	if first.ReaderKind != impl.TypeString || first.WriterKind != impl.TypeString || first.Defaulted {
		t.Fatalf("first field kinds = %+v, want string to string without default", first)
	}
	second := plan.Fields[1]
	if second.ReaderField != "age" || second.WriterField != "age" {
		t.Fatalf("second mapping = %+v, want age<-age", second)
	}
	if second.ReaderKind != impl.TypeInt || second.WriterKind != impl.TypeInt {
		t.Fatalf("second field kinds = %+v, want int to int", second)
	}
}

func TestMissingFieldRequiresDefault(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := recordSchema("R", field("a", intSchema()))
	reader := recordSchema("R", field("a", intSchema()), field("extra", stringSchema()))
	if _, err := g.Resolve(writer, reader); !errors.Is(err, impl.ErrMissingDefault) {
		t.Fatalf("missing default error = %v, want ErrMissingDefault", err)
	}
	reader.Fields[1].HasDefault = true
	reader.Fields[1].Default = "anon"
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve with a default failed: %v", err)
	}
	if len(plan.Fields) != 2 || !plan.Fields[1].Defaulted || plan.Fields[1].Default != "anon" {
		t.Fatalf("defaulted field = %+v, want the anon default", plan.Fields)
	}
	values, err := g.Decode(plan, map[string]string{"a": "1"})
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if len(values) != 2 || values["a"] != "1" || values["extra"] != "anon" {
		t.Fatalf("decoded values = %v, want a=1 and extra=anon", values)
	}
}

func TestProjectionAndFieldBudget(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := recordSchema("R", field("a", intSchema()), field("b", intSchema()), field("c", stringSchema()))
	reader := recordSchema("R", field("a", intSchema()), field("b", intSchema()))
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(plan.Fields) != 2 {
		t.Fatalf("plan fields = %d, want 2", len(plan.Fields))
	}
	values, err := g.Decode(plan, map[string]string{"a": "1", "b": "2", "c": "3"})
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if len(values) != 2 || values["a"] != "1" || values["b"] != "2" {
		t.Fatalf("decoded values = %v, want a and b only", values)
	}
	if _, ok := values["c"]; ok {
		t.Fatal("projected away writer field c appeared in the output")
	}
	tight := newSchemaGuard(4, 1, 4, 64)
	if _, err := tight.Resolve(writer, reader); !errors.Is(err, impl.ErrFieldBudget) {
		t.Fatalf("field budget error = %v, want ErrFieldBudget", err)
	}
}

func TestFieldTypeMismatch(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := recordSchema("R", field("a", stringSchema()))
	reader := recordSchema("R", field("a", intSchema()))
	if _, err := g.Resolve(writer, reader); !errors.Is(err, impl.ErrTypeMismatch) {
		t.Fatalf("field mismatch error = %v, want ErrTypeMismatch", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected counter = %d, want 1", stats.Rejected)
	}
}

func TestUnionBranchResolutionAndBudget(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := unionSchema(intSchema(), stringSchema())
	reader := unionSchema(stringSchema(), intSchema())
	if _, err := g.Resolve(writer, reader); err != nil {
		t.Fatalf("union Resolve failed: %v", err)
	}
	three := unionSchema(intSchema(), stringSchema(), impl.Schema{Kind: impl.TypeBoolean})
	small := newSchemaGuard(4, 8, 2, 64)
	if _, err := small.Resolve(three, three); !errors.Is(err, impl.ErrBranchBudget) {
		t.Fatalf("branch budget error = %v, want ErrBranchBudget", err)
	}
	empty := impl.Schema{Kind: impl.TypeUnion}
	if _, err := g.Resolve(empty, empty); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty union error = %v, want ErrInvalidRequest", err)
	}
	incompatible := unionSchema(stringSchema())
	if _, err := g.Resolve(unionSchema(intSchema()), incompatible); !errors.Is(err, impl.ErrUnionBranch) {
		t.Fatalf("incompatible branch error = %v, want ErrUnionBranch", err)
	}
}

func TestSelectBranchRange(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	union := unionSchema(intSchema(), stringSchema())
	branch, err := g.SelectBranch(union, 0)
	if err != nil || branch.Kind != impl.TypeInt {
		t.Fatalf("branch 0 = %+v/%v, want int", branch, err)
	}
	branch, err = g.SelectBranch(union, 1)
	if err != nil || branch.Kind != impl.TypeString {
		t.Fatalf("branch 1 = %+v/%v, want string", branch, err)
	}
	if _, err := g.SelectBranch(union, -1); !errors.Is(err, impl.ErrUnionIndex) {
		t.Fatalf("negative index error = %v, want ErrUnionIndex", err)
	}
	if _, err := g.SelectBranch(union, 2); !errors.Is(err, impl.ErrUnionIndex) {
		t.Fatalf("past the end error = %v, want ErrUnionIndex", err)
	}
	if _, err := g.SelectBranch(intSchema(), 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("non union error = %v, want ErrInvalidRequest", err)
	}
}

func TestNamedReferenceResolution(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	address := recordSchema("Address", field("city", stringSchema()))
	if err := g.RegisterNamed("Address", address); err != nil {
		t.Fatalf("RegisterNamed failed: %v", err)
	}
	writer := recordSchema("Person", field("address", impl.Schema{Kind: impl.TypeRef, Ref: "Address"}))
	reader := recordSchema("Person", field("address", impl.Schema{Kind: impl.TypeRef, Ref: "Address"}))
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(plan.Fields) != 1 {
		t.Fatalf("plan fields = %d, want 1", len(plan.Fields))
	}
	resolved := plan.Fields[0]
	if resolved.ReaderField != "address" || resolved.WriterField != "address" {
		t.Fatalf("mapping = %+v, want address<-address", resolved)
	}
	if resolved.ReaderKind != impl.TypeRef || resolved.WriterKind != impl.TypeRef {
		t.Fatalf("kinds = %+v, want ref to ref", resolved)
	}
	values, err := g.Decode(plan, map[string]string{"address": "x"})
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if len(values) != 1 || values["address"] != "x" {
		t.Fatalf("decoded values = %v, want address=x", values)
	}
}

func TestRefCycleRejected(t *testing.T) {
	g := newSchemaGuard(8, 8, 4, 64)
	if err := g.RegisterNamed("A", impl.Schema{Kind: impl.TypeRef, Ref: "B"}); err != nil {
		t.Fatalf("RegisterNamed(A) failed: %v", err)
	}
	if err := g.RegisterNamed("B", impl.Schema{Kind: impl.TypeRef, Ref: "A"}); err != nil {
		t.Fatalf("RegisterNamed(B) failed: %v", err)
	}
	writer := recordSchema("W", field("x", impl.Schema{Kind: impl.TypeRef, Ref: "A"}))
	reader := recordSchema("W", field("x", impl.Schema{Kind: impl.TypeRef, Ref: "A"}))
	if _, err := g.Resolve(writer, reader); !errors.Is(err, impl.ErrNamedCycle) {
		t.Fatalf("cycle error = %v, want ErrNamedCycle", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected counter = %d, want 1", stats.Rejected)
	}
}

func TestDepthBudget(t *testing.T) {
	g := newSchemaGuard(2, 8, 4, 64)
	inner := recordSchema("R2", field("h", intSchema()))
	twoLevels := recordSchema("R1", field("f", inner))
	if _, err := g.Resolve(twoLevels, twoLevels); err != nil {
		t.Fatalf("document at the depth limit failed: %v", err)
	}
	threeLevels := recordSchema("R1", field("f", recordSchema("R2", field("g", recordSchema("R3", field("h", intSchema()))))))
	if _, err := g.Resolve(threeLevels, threeLevels); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("over depth error = %v, want ErrDepthBudget", err)
	}
}

func TestDecodeRequiresWriterValues(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := recordSchema("R", field("name", stringSchema()))
	reader := recordSchema("R", impl.Field{Name: "full_name", Aliases: []string{"name"}, Type: stringSchema()})
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, err := g.Decode(plan, map[string]string{}); !errors.Is(err, impl.ErrMissingValue) {
		t.Fatalf("missing value error = %v, want ErrMissingValue", err)
	}
	values, err := g.Decode(plan, map[string]string{"name": "x", "extra": "ignored"})
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if len(values) != 1 || values["full_name"] != "x" {
		t.Fatalf("decoded values = %v, want only full_name=x", values)
	}
}

func TestDecodeValueBudget(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 3)
	writer := recordSchema("R")
	reader := recordSchema("R", impl.Field{Name: "note", Type: stringSchema(), HasDefault: true, Default: "abcd"})
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, err := g.Decode(plan, map[string]string{}); !errors.Is(err, impl.ErrValueBudget) {
		t.Fatalf("over budget decode error = %v, want ErrValueBudget", err)
	}
	reader.Fields[0].Default = "abc"
	plan, err = g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve at the limit failed: %v", err)
	}
	values, err := g.Decode(plan, map[string]string{})
	if err != nil {
		t.Fatalf("decode at the limit failed: %v", err)
	}
	if len(values) != 1 || values["note"] != "abc" {
		t.Fatalf("decoded values = %v, want note=abc", values)
	}
}

func TestPlanFixedAndSnapshotRestore(t *testing.T) {
	g := newSchemaGuard(4, 8, 4, 64)
	writer := recordSchema("R", field("name", stringSchema()))
	reader := recordSchema("R",
		impl.Field{Name: "full_name", Aliases: []string{"name"}, Type: stringSchema()},
		impl.Field{Name: "note", Type: stringSchema(), HasDefault: true, Default: "old"},
	)
	plan, err := g.Resolve(writer, reader)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	reader.Fields[1].Default = "new"
	values, err := g.Decode(plan, map[string]string{"name": "x"})
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if values["note"] != "old" {
		t.Fatalf("note = %q, want the default captured at resolve time", values["note"])
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSchemaGuard(1, 1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	mid := restored.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot")} {
		if err := restored.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := restored.Stats(); after != mid {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, mid)
	}
	restored.ResetStats()
	if zero := (impl.SchemaStats{}); restored.Stats() != zero {
		t.Fatalf("stats after reset = %+v, want zero", restored.Stats())
	}
}
