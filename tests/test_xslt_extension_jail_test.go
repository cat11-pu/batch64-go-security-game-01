package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-vuln-09"
)

func newJail(maxIncludes, maxDepth, maxTemplateDepth, maxOutput int) *impl.XsltExtensionJail {
	return impl.NewXsltExtensionJail(impl.JailConfig{
		AllowedProtocols: []string{"https"},
		AllowedHosts:     []string{"docs.example.test"},
		MaxIncludes:      maxIncludes,
		MaxDepth:         maxDepth,
		MaxTemplateDepth: maxTemplateDepth,
		MaxOutputBytes:   maxOutput,
	})
}

func mustRegisterSheet(t *testing.T, j *impl.XsltExtensionJail, ss impl.Stylesheet) {
	t.Helper()
	if err := j.RegisterStylesheet(ss); err != nil {
		t.Fatalf("RegisterStylesheet(%q) failed: %v", ss.Name, err)
	}
}

func TestRegisterStylesheetValidates(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	if err := j.RegisterStylesheet(impl.Stylesheet{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank stylesheet error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterStylesheet(impl.Stylesheet{Name: "root"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identity error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "root", Identity: "root-id"})
	if err := j.RegisterStylesheet(impl.Stylesheet{Name: "root", Identity: "root-id"}); !errors.Is(err, impl.ErrDuplicateStylesheet) {
		t.Fatalf("duplicate stylesheet error = %v, want ErrDuplicateStylesheet", err)
	}
	if _, ok := j.LookupStylesheet("ghost"); ok {
		t.Fatal("LookupStylesheet found an unregistered stylesheet")
	}
	if got, ok := j.LookupStylesheet("root"); !ok || got.Identity != "root-id" {
		t.Fatalf("LookupStylesheet(root) = %+v/%v, want root-id", got, ok)
	}
	if stats := j.Stats(); stats.Stylesheets != 1 {
		t.Fatalf("stats = %+v, want one stylesheet", stats)
	}
}

func TestNamespaceAndFunctionRegistration(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	if err := j.RegisterNamespace(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterNamespace("urn:ext"); err != nil {
		t.Fatalf("RegisterNamespace failed: %v", err)
	}
	if err := j.RegisterNamespace("urn:ext"); err != nil {
		t.Fatalf("idempotent RegisterNamespace failed: %v", err)
	}
	if j.NamespaceRegistered("urn:other") {
		t.Fatal("NamespaceRegistered reported an unregistered namespace")
	}
	if !j.NamespaceRegistered("urn:ext") {
		t.Fatal("NamespaceRegistered missed urn:ext")
	}
	if err := j.RegisterExtensionFunction("urn:other", "f", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unregistered namespace error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank function error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative arity error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 2); err != nil {
		t.Fatalf("RegisterExtensionFunction failed: %v", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 2); err != nil {
		t.Fatalf("idempotent function registration failed: %v", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 3); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("conflicting arity error = %v, want ErrExtensionDenied", err)
	}
	if stats := j.Stats(); stats.Namespaces != 1 || stats.Functions != 1 {
		t.Fatalf("stats = %+v, want one namespace and one function", stats)
	}
}

func TestCompileUnknownStylesheet(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	if _, err := j.Compile("ghost"); !errors.Is(err, impl.ErrStylesheetNotFound) {
		t.Fatalf("Compile(ghost) error = %v, want ErrStylesheetNotFound", err)
	}
	if stats := j.Stats(); stats.Compiled != 0 {
		t.Fatalf("compiled = %d, want 0", stats.Compiled)
	}
}

func TestCompileSimpleStylesheet(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	mustRegisterSheet(t, j, impl.Stylesheet{
		Name:      "root",
		Identity:  "root-id",
		Templates: []impl.Template{{Name: "main", Text: "ok"}},
	})
	compiled, err := j.Compile("root")
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if compiled.Name != "root" || compiled.IncludeCount != 0 || compiled.ExtensionCount != 0 || compiled.DocumentCount != 0 {
		t.Fatalf("compiled = %+v, want a bare root", compiled)
	}
	if stats := j.Stats(); stats.Compiled != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one compile and no rejections", stats)
	}
}

func TestCompileMissingInclude(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "root", Identity: "root-id", Includes: []string{"ghost"}})
	if _, err := j.Compile("root"); !errors.Is(err, impl.ErrIncludeNotFound) {
		t.Fatalf("Compile error = %v, want ErrIncludeNotFound", err)
	}
}

func TestCompileIncludeCycle(t *testing.T) {
	j := newJail(8, 8, 4, 1024)
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "a", Identity: "a-id", Includes: []string{"b"}})
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "b", Identity: "b-id", Includes: []string{"a"}})
	if _, err := j.Compile("a"); !errors.Is(err, impl.ErrIncludeCycle) {
		t.Fatalf("Compile(a) error = %v, want ErrIncludeCycle", err)
	}
	if _, err := j.Compile("b"); !errors.Is(err, impl.ErrIncludeCycle) {
		t.Fatalf("Compile(b) error = %v, want ErrIncludeCycle", err)
	}
}

func TestCompileDedupesIncludesByIdentity(t *testing.T) {
	j := newJail(8, 8, 4, 1024)
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "a", Identity: "shared-id"})
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "b", Identity: "shared-id"})
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "root", Identity: "root-id", Includes: []string{"a", "b"}})
	compiled, err := j.Compile("root")
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if compiled.IncludeCount != 1 {
		t.Fatalf("include count = %d, want 1 after identity de-duplication", compiled.IncludeCount)
	}
}

func TestCompileIncludeBudget(t *testing.T) {
	j := newJail(1, 8, 4, 1024)
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "a", Identity: "a-id"})
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "b", Identity: "b-id"})
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "root", Identity: "root-id", Includes: []string{"a", "b"}})
	if _, err := j.Compile("root"); !errors.Is(err, impl.ErrIncludeBudget) {
		t.Fatalf("Compile error = %v, want ErrIncludeBudget", err)
	}
}

func TestCompileIncludeDepth(t *testing.T) {
	j := newJail(8, 1, 4, 1024)
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "b", Identity: "b-id"})
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "a", Identity: "a-id", Includes: []string{"b"}})
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "root", Identity: "root-id", Includes: []string{"a"}})
	if _, err := j.Compile("root"); !errors.Is(err, impl.ErrIncludeDepth) {
		t.Fatalf("Compile error = %v, want ErrIncludeDepth", err)
	}
}

func TestExtensionNamespaceDenied(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	unmapped := impl.Stylesheet{
		Name:     "unmapped",
		Identity: "unmapped-id",
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
		},
	}
	mustRegisterSheet(t, j, unmapped)
	if _, err := j.Compile("unmapped"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("unmapped prefix error = %v, want ErrExtensionDenied", err)
	}
	if err := j.RegisterNamespace("urn:ext"); err != nil {
		t.Fatalf("RegisterNamespace failed: %v", err)
	}
	mapped := impl.Stylesheet{
		Name:     "mapped",
		Identity: "mapped-id",
		Prefixes: map[string]string{"ext": "urn:ext"},
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
		},
	}
	mustRegisterSheet(t, j, mapped)
	if _, err := j.Compile("mapped"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("unregistered function error = %v, want ErrExtensionDenied", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 1); err != nil {
		t.Fatalf("RegisterExtensionFunction failed: %v", err)
	}
	compiled, err := j.Compile("mapped")
	if err != nil {
		t.Fatalf("Compile after registration failed: %v", err)
	}
	if compiled.ExtensionCount != 1 {
		t.Fatalf("extension count = %d, want 1", compiled.ExtensionCount)
	}
	if stats := j.Stats(); stats.Compiled != 1 {
		t.Fatalf("compiled = %d, want 1", stats.Compiled)
	}
}

func TestExtensionScriptAndReflectDenied(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	if err := j.RegisterNamespace("urn:ext"); err != nil {
		t.Fatalf("RegisterNamespace failed: %v", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 0); err != nil {
		t.Fatalf("RegisterExtensionFunction failed: %v", err)
	}
	prefixes := map[string]string{"ext": "urn:ext"}
	script := impl.Stylesheet{
		Name:     "script",
		Identity: "script-id",
		Prefixes: prefixes,
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 0, Kind: impl.ExtensionScript},
		},
	}
	reflectCall := impl.Stylesheet{
		Name:     "reflect",
		Identity: "reflect-id",
		Prefixes: prefixes,
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 0, Kind: impl.ExtensionReflect},
		},
	}
	mustRegisterSheet(t, j, script)
	mustRegisterSheet(t, j, reflectCall)
	if _, err := j.Compile("script"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("script extension error = %v, want ErrExtensionDenied", err)
	}
	if _, err := j.Compile("reflect"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("reflect extension error = %v, want ErrExtensionDenied", err)
	}
}

func TestExtensionInIncludedStylesheetChecked(t *testing.T) {
	j := newJail(8, 8, 4, 1024)
	if err := j.RegisterNamespace("urn:ext"); err != nil {
		t.Fatalf("RegisterNamespace failed: %v", err)
	}
	include := impl.Stylesheet{
		Name:     "include",
		Identity: "include-id",
		Prefixes: map[string]string{"ext": "urn:ext"},
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
		},
	}
	mustRegisterSheet(t, j, include)
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "root", Identity: "root-id", Includes: []string{"include"}})
	if _, err := j.Compile("root"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("include extension error = %v, want ErrExtensionDenied", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 1); err != nil {
		t.Fatalf("RegisterExtensionFunction failed: %v", err)
	}
	compiled, err := j.Compile("root")
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if compiled.IncludeCount != 1 || compiled.ExtensionCount != 1 {
		t.Fatalf("compiled = %+v, want one include and one extension", compiled)
	}
}

func TestDocumentLoadLiteralAndHostChecks(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	allowed := impl.Stylesheet{
		Name:     "allowed",
		Identity: "allowed-id",
		DocumentLoads: []impl.DocumentCall{
			{URI: "https://docs.example.test/a.xml", IsLiteral: true},
		},
	}
	variable := impl.Stylesheet{
		Name:     "variable",
		Identity: "variable-id",
		DocumentLoads: []impl.DocumentCall{
			{URI: "https://docs.example.test/a.xml", IsLiteral: false},
		},
	}
	badProtocol := impl.Stylesheet{
		Name:     "bad-protocol",
		Identity: "bad-protocol-id",
		DocumentLoads: []impl.DocumentCall{
			{URI: "http://docs.example.test/a.xml", IsLiteral: true},
		},
	}
	badHost := impl.Stylesheet{
		Name:     "bad-host",
		Identity: "bad-host-id",
		DocumentLoads: []impl.DocumentCall{
			{URI: "https://evil.example.test/a.xml", IsLiteral: true},
		},
	}
	mustRegisterSheet(t, j, allowed)
	mustRegisterSheet(t, j, variable)
	mustRegisterSheet(t, j, badProtocol)
	mustRegisterSheet(t, j, badHost)
	compiled, err := j.Compile("allowed")
	if err != nil {
		t.Fatalf("Compile(allowed) failed: %v", err)
	}
	if compiled.DocumentCount != 1 {
		t.Fatalf("document count = %d, want 1", compiled.DocumentCount)
	}
	if _, err := j.Compile("variable"); !errors.Is(err, impl.ErrDocumentLoadDenied) {
		t.Fatalf("variable document error = %v, want ErrDocumentLoadDenied", err)
	}
	if _, err := j.Compile("bad-protocol"); !errors.Is(err, impl.ErrDocumentLoadDenied) {
		t.Fatalf("bad protocol error = %v, want ErrDocumentLoadDenied", err)
	}
	if _, err := j.Compile("bad-host"); !errors.Is(err, impl.ErrDocumentLoadDenied) {
		t.Fatalf("bad host error = %v, want ErrDocumentLoadDenied", err)
	}
}

func TestTransformOutputAndTemplateDepth(t *testing.T) {
	j := newJail(4, 3, 4, 1024)
	mustRegisterSheet(t, j, impl.Stylesheet{
		Name:     "root",
		Identity: "root-id",
		Templates: []impl.Template{
			{Name: "main", Text: "A", Apply: []string{"child"}},
			{Name: "child", Text: "B"},
		},
	})
	compiled, err := j.Compile("root")
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	out, err := j.Transform(compiled, nil)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if string(out) != "AB" {
		t.Fatalf("transform output = %q, want AB", out)
	}

	mustRegisterSheet(t, j, impl.Stylesheet{
		Name:      "substitute",
		Identity:  "substitute-id",
		Templates: []impl.Template{{Name: "main", Text: "x{{input}}y"}},
	})
	subCompiled, err := j.Compile("substitute")
	if err != nil {
		t.Fatalf("Compile(substitute) failed: %v", err)
	}
	out, err = j.Transform(subCompiled, []byte("Q"))
	if err != nil {
		t.Fatalf("Transform(substitute) failed: %v", err)
	}
	if string(out) != "xQy" {
		t.Fatalf("substituted output = %q, want xQy", out)
	}

	tight := newJail(4, 3, 4, 3)
	mustRegisterSheet(t, tight, impl.Stylesheet{
		Name:      "big",
		Identity:  "big-id",
		Templates: []impl.Template{{Name: "main", Text: "abcdef"}},
	})
	bigCompiled, err := tight.Compile("big")
	if err != nil {
		t.Fatalf("Compile(big) failed: %v", err)
	}
	if out, err := tight.Transform(bigCompiled, nil); !errors.Is(err, impl.ErrOutputBudget) || out != nil {
		t.Fatalf("output budget = %q/%v, want nil and ErrOutputBudget", out, err)
	}

	shallow := newJail(4, 3, 1, 1024)
	mustRegisterSheet(t, shallow, impl.Stylesheet{
		Name:     "deep",
		Identity: "deep-id",
		Templates: []impl.Template{
			{Name: "main", Text: "A", Apply: []string{"child"}},
			{Name: "child", Text: "B"},
		},
	})
	deepCompiled, err := shallow.Compile("deep")
	if err != nil {
		t.Fatalf("Compile(deep) failed: %v", err)
	}
	if _, err := shallow.Transform(deepCompiled, nil); !errors.Is(err, impl.ErrTemplateDepth) {
		t.Fatalf("template depth error = %v, want ErrTemplateDepth", err)
	}
}

func TestSnapshotRestorePreservesJail(t *testing.T) {
	j := newJail(8, 8, 4, 1024)
	if err := j.RegisterNamespace("urn:ext"); err != nil {
		t.Fatalf("RegisterNamespace failed: %v", err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 1); err != nil {
		t.Fatalf("RegisterExtensionFunction failed: %v", err)
	}
	mustRegisterSheet(t, j, impl.Stylesheet{Name: "include", Identity: "include-id"})
	mustRegisterSheet(t, j, impl.Stylesheet{
		Name:     "root",
		Identity: "root-id",
		Prefixes: map[string]string{"ext": "urn:ext"},
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
		},
		Includes: []string{"include"},
	})
	if _, err := j.Compile("root"); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewXsltExtensionJail(impl.JailConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), j.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), j.Config())
	}
	if !restored.NamespaceRegistered("urn:ext") {
		t.Fatal("restored jail lost the extension namespace")
	}
	if _, ok := restored.LookupStylesheet("root"); !ok {
		t.Fatal("restored jail lost the root stylesheet")
	}
	compiled, err := restored.Compile("root")
	if err != nil {
		t.Fatalf("Compile after restore failed: %v", err)
	}
	if compiled.IncludeCount != 1 || compiled.ExtensionCount != 1 {
		t.Fatalf("compiled after restore = %+v, want one include and one extension", compiled)
	}
	if restored.Stats() != j.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), j.Stats())
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.LookupStylesheet("root"); !ok {
		t.Fatal("malformed restore discarded the stylesheet store")
	}
}
