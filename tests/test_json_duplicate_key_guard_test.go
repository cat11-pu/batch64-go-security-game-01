package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-vuln-07"
)

func newJsonGuard(depth, keys, bytes int) *impl.JsonDuplicateKeyGuard {
	return impl.NewJsonDuplicateKeyGuard(impl.JsonConfig{
		MaxDepth:         depth,
		MaxKeysPerObject: keys,
		MaxDecodedBytes:  bytes,
	})
}

func objectInfo(doc impl.JsonDocument, path string) (impl.ObjectInfo, bool) {
	for _, object := range doc.Objects {
		if object.Path == path {
			return object, true
		}
	}
	return impl.ObjectInfo{}, false
}

func keyNames(object impl.ObjectInfo) []string {
	names := make([]string, 0, len(object.Keys))
	for _, key := range object.Keys {
		names = append(names, key.Normalized)
	}
	return names
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestConfigAndEmptyInput(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	cfg := g.Config()
	if cfg.MaxDepth != 4 || cfg.MaxKeysPerObject != 8 || cfg.MaxDecodedBytes != 64 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	for _, payload := range [][]byte{nil, {}} {
		if _, err := g.Parse(payload); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Parse(%v) error = %v, want ErrInvalidRequest", payload, err)
		}
	}
	if stats := g.Stats(); stats.Parsed != 2 || stats.Rejected != 2 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want two rejected parses", stats)
	}
}

func TestDecodeKeyEscapes(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	cases := []struct {
		literal string
		want    string
	}{
		{`plain`, "plain"},
		{`a\tb`, "a\tb"},
		{`\u0041`, "A"},
		{`\/`, "/"},
		{`\\`, `\`},
		{`\"`, `"`},
	}
	for _, c := range cases {
		record, err := g.DecodeKey(c.literal)
		if err != nil {
			t.Fatalf("DecodeKey(%q) failed: %v", c.literal, err)
		}
		if record.Raw != c.literal || record.Decoded != c.want || record.Normalized != c.want {
			t.Fatalf("DecodeKey(%q) = %+v, want raw %q normalized %q", c.literal, record, c.literal, c.want)
		}
		if record.Offset != 0 {
			t.Fatalf("DecodeKey(%q) offset = %d, want 0", c.literal, record.Offset)
		}
	}
	canonical, err := g.CanonicalKey(`\u0041`)
	if err != nil || canonical != "A" {
		t.Fatalf("CanonicalKey = %q/%v, want A", canonical, err)
	}
}

func TestDecodeKeyInvalidEscape(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	for _, literal := range []string{`\q`, `\u12`, `\u12g4`, `\`} {
		if _, err := g.DecodeKey(literal); !errors.Is(err, impl.ErrInvalidEscape) {
			t.Fatalf("DecodeKey(%q) error = %v, want ErrInvalidEscape", literal, err)
		}
	}
}

func TestDecodeKeyIncompleteSurrogate(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	for _, literal := range []string{`\ud83d`, `\ude00`, `\ud83dx`} {
		if _, err := g.DecodeKey(literal); !errors.Is(err, impl.ErrInvalidSurrogate) {
			t.Fatalf("DecodeKey(%q) error = %v, want ErrInvalidSurrogate", literal, err)
		}
	}
}

func TestDecodeKeyRejectsControlAndBadEncoding(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	if _, err := g.DecodeKey("a\x01b"); !errors.Is(err, impl.ErrControlCharacter) {
		t.Fatalf("raw control error = %v, want ErrControlCharacter", err)
	}
	if _, err := g.DecodeKey("a\x7fb"); !errors.Is(err, impl.ErrControlCharacter) {
		t.Fatalf("delete character error = %v, want ErrControlCharacter", err)
	}
	if _, err := g.DecodeKey(string([]byte{0xc0, 0x80})); !errors.Is(err, impl.ErrInvalidEncoding) {
		t.Fatalf("overlong encoding error = %v, want ErrInvalidEncoding", err)
	}
	if _, err := g.Parse([]byte("{\"a\x01\":1}")); !errors.Is(err, impl.ErrControlCharacter) {
		t.Fatalf("parse control error = %v, want ErrControlCharacter", err)
	}
	if _, err := g.Parse([]byte{'{', '"', 0xff, '"', ':', '1', '}'}); !errors.Is(err, impl.ErrInvalidEncoding) {
		t.Fatalf("parse bad encoding error = %v, want ErrInvalidEncoding", err)
	}
}

func TestParseBuildsObjectTable(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	doc, err := g.Parse([]byte(`{"a":1,"b":[1,2,{"c":true}]}`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(doc.Objects) != 2 {
		t.Fatalf("objects = %d, want 2", len(doc.Objects))
	}
	root, ok := objectInfo(doc, "$")
	if !ok {
		t.Fatal("root object missing from the table")
	}
	if root.Depth != 1 || !equalStrings(keyNames(root), []string{"a", "b"}) {
		t.Fatalf("root = %+v, want depth 1 with keys a,b", root)
	}
	nested, ok := objectInfo(doc, "$.b[2]")
	if !ok {
		t.Fatal("nested object missing from the table")
	}
	if nested.Depth != 3 || !equalStrings(keyNames(nested), []string{"c"}) {
		t.Fatalf("nested = %+v, want depth 3 with key c", nested)
	}
	if doc.MaxDepth != 3 || doc.KeyCount != 3 || doc.DecodedBytes != 3 {
		t.Fatalf("document = %+v, want depth 3 and three bytes of keys", doc)
	}
	if stats := g.Stats(); stats.Parsed != 1 || stats.Accepted != 1 || stats.MaxDepth != 3 {
		t.Fatalf("stats = %+v, want one accepted parse at depth 3", stats)
	}
}

func TestParseRejectsEscapedDuplicate(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	_, err := g.Parse([]byte(`{"a":1,"\u0061":2}`))
	if !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("error = %v, want ErrDuplicateKey", err)
	}
	var keyErr *impl.JsonKeyError
	if !errors.As(err, &keyErr) {
		t.Fatalf("error %v is not a JsonKeyError", err)
	}
	if keyErr.Path != "$" || keyErr.Key != "a" {
		t.Fatalf("key error = %+v, want the root object key a", keyErr)
	}
	if stats := g.Stats(); stats.Duplicates != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one duplicate rejection", stats)
	}
}

func TestParseRejectsLiteralDuplicate(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	_, err := g.Parse([]byte(`{"x":1,"x":2}`))
	if !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("error = %v, want ErrDuplicateKey", err)
	}
	var keyErr *impl.JsonKeyError
	if !errors.As(err, &keyErr) {
		t.Fatalf("error %v is not a JsonKeyError", err)
	}
	if keyErr.Key != "x" || keyErr.Offset <= 0 {
		t.Fatalf("key error = %+v, want key x at a positive offset", keyErr)
	}
}

func TestNestedObjectsKeepSeparateKeyTables(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	doc, err := g.Parse([]byte(`{"a":{"b":1},"c":{"d":2}}`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(doc.Objects) != 3 {
		t.Fatalf("objects = %d, want 3", len(doc.Objects))
	}
	for path, key := range map[string]string{"$": "a", "$.a": "b", "$.c": "d"} {
		object, ok := objectInfo(doc, path)
		if !ok {
			t.Fatalf("object %q missing from the table", path)
		}
		if !equalStrings(keyNames(object), []string{key}) {
			t.Fatalf("object %q keys = %v, want [%s]", path, keyNames(object), key)
		}
	}
	if doc.MaxDepth != 2 {
		t.Fatalf("max depth = %d, want 2", doc.MaxDepth)
	}
}

func TestKeyBudgetPerObject(t *testing.T) {
	g := newJsonGuard(8, 2, 64)
	if _, err := g.Parse([]byte(`{"a":1,"b":2}`)); err != nil {
		t.Fatalf("object at the key limit failed: %v", err)
	}
	if _, err := g.Parse([]byte(`{"a":1,"b":2,"c":3}`)); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("over budget error = %v, want ErrKeyBudget", err)
	}
	stats := g.Stats()
	if stats.Parsed != 2 || stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one acceptance and one rejection", stats)
	}
}

func TestDepthBudget(t *testing.T) {
	g := newJsonGuard(2, 8, 64)
	if _, err := g.Parse([]byte(`{"a":{"b":1}}`)); err != nil {
		t.Fatalf("document at the depth limit failed: %v", err)
	}
	if _, err := g.Parse([]byte(`{"a":{"b":{"c":1}}}`)); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("over depth error = %v, want ErrDepthBudget", err)
	}
}

func TestDecodedByteBudget(t *testing.T) {
	g := newJsonGuard(4, 8, 3)
	doc, err := g.Parse([]byte(`{"abc":1}`))
	if err != nil {
		t.Fatalf("document at the byte limit failed: %v", err)
	}
	if doc.DecodedBytes != 3 {
		t.Fatalf("decoded bytes = %d, want 3", doc.DecodedBytes)
	}
	if _, err := g.Parse([]byte(`{"abcd":1}`)); !errors.Is(err, impl.ErrByteBudget) {
		t.Fatalf("long key error = %v, want ErrByteBudget", err)
	}
	if _, err := g.Parse([]byte(`{"ab":1,"cd":2}`)); !errors.Is(err, impl.ErrByteBudget) {
		t.Fatalf("summed keys error = %v, want ErrByteBudget", err)
	}
}

func TestMalformedJson(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	payloads := []string{
		`{"a":1`,
		`{"a" 1}`,
		`{"a":1,}`,
		`{"a":1}x`,
		`{"a":"oops}`,
	}
	for _, payload := range payloads {
		if _, err := g.Parse([]byte(payload)); !errors.Is(err, impl.ErrMalformedJson) {
			t.Fatalf("Parse(%q) error = %v, want ErrMalformedJson", payload, err)
		}
	}
	if _, err := g.Parse([]byte(`"hello"`)); err != nil {
		t.Fatalf("top level string was rejected: %v", err)
	}
	if _, err := g.Parse([]byte(`[1,2,3]`)); err != nil {
		t.Fatalf("top level array was rejected: %v", err)
	}
}

func TestKeysAtPath(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	data := []byte(`{"a":{"x":1,"y":2},"b":3}`)
	rootKeys, err := g.KeysAt(data, "$")
	if err != nil {
		t.Fatalf("KeysAt($) failed: %v", err)
	}
	if !equalStrings(keyNames(impl.ObjectInfo{Keys: rootKeys}), []string{"a", "b"}) {
		t.Fatalf("root keys = %+v, want a,b", rootKeys)
	}
	nestedKeys, err := g.KeysAt(data, "$.a")
	if err != nil {
		t.Fatalf("KeysAt($.a) failed: %v", err)
	}
	if !equalStrings(keyNames(impl.ObjectInfo{Keys: nestedKeys}), []string{"x", "y"}) {
		t.Fatalf("nested keys = %+v, want x,y", nestedKeys)
	}
	if _, err := g.KeysAt(data, "$.b"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("non object path error = %v, want ErrPathNotFound", err)
	}
	if _, err := g.KeysAt(data, "$.z"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown path error = %v, want ErrPathNotFound", err)
	}
	if _, err := g.KeysAt(data, "bad"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad path syntax error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.KeysAt([]byte("{"), "$"); !errors.Is(err, impl.ErrMalformedJson) {
		t.Fatalf("malformed document error = %v, want ErrMalformedJson", err)
	}
}

func TestStatsAndSnapshotRestore(t *testing.T) {
	g := newJsonGuard(4, 8, 64)
	for i := 0; i < 2; i++ {
		if _, err := g.Parse([]byte(`{"a":1}`)); err != nil {
			t.Fatalf("valid Parse failed: %v", err)
		}
	}
	if _, err := g.Parse([]byte(`{"a":1,"a":2}`)); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("duplicate Parse error = %v, want ErrDuplicateKey", err)
	}
	if _, err := g.Parse([]byte(`{"a":`)); !errors.Is(err, impl.ErrMalformedJson) {
		t.Fatalf("malformed Parse error = %v, want ErrMalformedJson", err)
	}
	stats := g.Stats()
	if stats.Parsed != 4 || stats.Accepted != 2 || stats.Rejected != 2 || stats.Duplicates != 1 {
		t.Fatalf("stats = %+v, want two accepted and two rejected parses", stats)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJsonGuard(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != stats {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), stats)
	}
	if _, err := restored.Parse([]byte(`{"z":1}`)); err != nil {
		t.Fatalf("Parse after restore failed: %v", err)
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
	if zero := (impl.JsonStats{}); restored.Stats() != zero {
		t.Fatalf("stats after reset = %+v, want zero", restored.Stats())
	}
}
