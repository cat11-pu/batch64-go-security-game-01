package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-vuln-09"
)

func zzAcceptConfig() impl.JailConfig {
	return impl.JailConfig{
		AllowedProtocols: []string{"https"},
		AllowedHosts:     []string{"docs.example.test"},
		MaxIncludes:      8,
		MaxDepth:         8,
		MaxTemplateDepth: 4,
		MaxOutputBytes:   4096,
	}
}

func zzMustRegister(t *testing.T, j *impl.XsltExtensionJail, ss impl.Stylesheet) {
	t.Helper()
	if err := j.RegisterStylesheet(ss); err != nil {
		t.Fatalf("RegisterStylesheet(%q) failed: %v", ss.Name, err)
	}
}

// TestZZAcceptanceReport reproduces the four delivery items requested by the
// task acceptance section and logs the concrete observed values.
func TestZZAcceptanceReport(t *testing.T) {
	// 1) Same file identity referenced through two include targets.
	dedup := impl.NewXsltExtensionJail(zzAcceptConfig())
	zzMustRegister(t, dedup, impl.Stylesheet{Name: "dup-a", Identity: "shared-file-id"})
	zzMustRegister(t, dedup, impl.Stylesheet{Name: "dup-b", Identity: "shared-file-id"})
	zzMustRegister(t, dedup, impl.Stylesheet{
		Name:     "dedup-root",
		Identity: "dedup-root-id",
		Includes: []string{"dup-a", "dup-b"},
	})
	dedupCompiled, err := dedup.Compile("dedup-root")
	if err != nil {
		t.Fatalf("dedup compile failed: %v", err)
	}
	t.Logf("ZZ_ACCEPT item1 duplicate_identity_include_count=%d (expect 1)", dedupCompiled.IncludeCount)
	if dedupCompiled.IncludeCount != 1 {
		t.Fatalf("include count = %d, want 1", dedupCompiled.IncludeCount)
	}

	// 2) Extension checking on the import chain, with two prefix aliases.
	importJail := impl.NewXsltExtensionJail(zzAcceptConfig())
	if err := importJail.RegisterNamespace("urn:ext"); err != nil {
		t.Fatal(err)
	}
	zzMustRegister(t, importJail, impl.Stylesheet{
		Name:     "imported",
		Identity: "imported-id",
		Prefixes: map[string]string{"ext": "urn:ext", "alias": "urn:ext"},
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
			{Prefix: "alias", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
		},
	})
	zzMustRegister(t, importJail, impl.Stylesheet{
		Name:     "import-root",
		Identity: "import-root-id",
		Imports:  []string{"imported"},
	})
	if _, err := importJail.Compile("import-root"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("import chain before function whitelist: err=%v, want ErrExtensionDenied", err)
	}
	t.Logf("ZZ_ACCEPT item2 import_chain_extension_before_registration=ErrExtensionDenied (clean root itself)")
	if err := importJail.RegisterExtensionFunction("urn:ext", "f", 1); err != nil {
		t.Fatal(err)
	}
	importCompiled, err := importJail.Compile("import-root")
	if err != nil {
		t.Fatalf("import chain after registration failed: %v", err)
	}
	t.Logf("ZZ_ACCEPT item2 import_chain_extension_after_registration=allowed extension_count=%d", importCompiled.ExtensionCount)
	if importCompiled.ExtensionCount != 2 {
		t.Fatalf("import extension count = %d, want 2 (two aliased calls)", importCompiled.ExtensionCount)
	}

	// A prefix alias pointing at an unregistered namespace is rejected even
	// though the same jail has a registered namespace and matching function.
	aliasJail := impl.NewXsltExtensionJail(zzAcceptConfig())
	if err := aliasJail.RegisterNamespace("urn:ext"); err != nil {
		t.Fatal(err)
	}
	if err := aliasJail.RegisterExtensionFunction("urn:ext", "f", 1); err != nil {
		t.Fatal(err)
	}
	zzMustRegister(t, aliasJail, impl.Stylesheet{
		Name:     "bad-alias",
		Identity: "bad-alias-id",
		Prefixes: map[string]string{"ext": "urn:ext", "ghost": "urn:unregistered"},
		Extensions: []impl.ExtensionCall{
			{Prefix: "ghost", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
		},
	})
	if _, err := aliasJail.Compile("bad-alias"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("unregistered alias namespace: err=%v, want ErrExtensionDenied", err)
	}
	t.Logf("ZZ_ACCEPT item2 prefix_alias_to_unregistered_namespace=ErrExtensionDenied")

	// Script/reflect calls inside an imported sheet stay blocked.
	scriptJail := impl.NewXsltExtensionJail(zzAcceptConfig())
	if err := scriptJail.RegisterNamespace("urn:ext"); err != nil {
		t.Fatal(err)
	}
	if err := scriptJail.RegisterExtensionFunction("urn:ext", "f", 0); err != nil {
		t.Fatal(err)
	}
	zzMustRegister(t, scriptJail, impl.Stylesheet{
		Name:     "script-imported",
		Identity: "script-imported-id",
		Prefixes: map[string]string{"ext": "urn:ext"},
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 0, Kind: impl.ExtensionScript},
		},
	})
	zzMustRegister(t, scriptJail, impl.Stylesheet{
		Name:     "script-root",
		Identity: "script-root-id",
		Imports:  []string{"script-imported"},
	})
	if _, err := scriptJail.Compile("script-root"); !errors.Is(err, impl.ErrExtensionDenied) {
		t.Fatalf("script in import chain: err=%v, want ErrExtensionDenied", err)
	}
	t.Logf("ZZ_ACCEPT item2 script_in_import_chain=ErrExtensionDenied (whitelisted name does not help)")

	// A document load inside an imported sheet is checked as well.
	impDocJail := impl.NewXsltExtensionJail(zzAcceptConfig())
	zzMustRegister(t, impDocJail, impl.Stylesheet{
		Name:     "doc-imported",
		Identity: "doc-imported-id",
		DocumentLoads: []impl.DocumentCall{
			{URI: "https://evil.example.test/from-import.xml", IsLiteral: true},
		},
	})
	zzMustRegister(t, impDocJail, impl.Stylesheet{
		Name:     "doc-import-root",
		Identity: "doc-import-root-id",
		Imports:  []string{"doc-imported"},
	})
	if _, err := impDocJail.Compile("doc-import-root"); !errors.Is(err, impl.ErrDocumentLoadDenied) {
		t.Fatalf("document load in import chain: err=%v, want ErrDocumentLoadDenied", err)
	}
	t.Logf("ZZ_ACCEPT item3 document_load_in_import_chain=ErrDocumentLoadDenied")

	// 3) Document load addresses and the rejected address list.
	docJail := impl.NewXsltExtensionJail(zzAcceptConfig())
	docCases := []struct {
		name   string
		uri    string
		lit    bool
		want   error
		reason string
	}{
		{name: "doc-ok", uri: "https://docs.example.test/ok.xml", lit: true, want: nil, reason: "allowed literal"},
		{name: "doc-case", uri: "HTTPS://DOCS.EXAMPLE.TEST/Case.XML", lit: true, want: nil, reason: "case-folded protocol/host"},
		{name: "doc-entity-ok", uri: "https://docs.example.test/&#101;ntity.xml", lit: true, want: nil, reason: "numeric entity expands inside allowed host"},
		{name: "doc-variable", uri: "https://docs.example.test/variable.xml", lit: false, want: impl.ErrDocumentLoadDenied, reason: "non-literal variable address"},
		{name: "doc-proto", uri: "http://docs.example.test/proto.xml", lit: true, want: impl.ErrDocumentLoadDenied, reason: "protocol http not allowed"},
		{name: "doc-host", uri: "https://evil.example.test/host.xml", lit: true, want: impl.ErrDocumentLoadDenied, reason: "host evil.example.test not allowed"},
		{name: "doc-entity-host", uri: "https://&#101;vil.example.test/entity-host.xml", lit: true, want: impl.ErrDocumentLoadDenied, reason: "entity expansion reveals evil.example.test host"},
		{name: "doc-unknown-entity", uri: "https://docs.example.test/&secret;", lit: true, want: impl.ErrDocumentLoadDenied, reason: "undeclared named entity"},
	}
	rejected := make([]string, 0)
	for _, tc := range docCases {
		zzMustRegister(t, docJail, impl.Stylesheet{
			Name:          tc.name,
			Identity:      tc.name + "-id",
			DocumentLoads: []impl.DocumentCall{{URI: tc.uri, IsLiteral: tc.lit}},
		})
		_, err := docJail.Compile(tc.name)
		if tc.want == nil {
			if err != nil {
				t.Fatalf("document case %s (%s) unexpected error: %v", tc.name, tc.reason, err)
			}
			continue
		}
		if !errors.Is(err, tc.want) {
			t.Fatalf("document case %s (%s): err=%v, want %v", tc.name, tc.reason, err, tc.want)
		}
		rejected = append(rejected, fmt.Sprintf("%q [%s]", tc.uri, tc.reason))
	}
	t.Logf("ZZ_ACCEPT item3 document_rejected_address_count=%d", len(rejected))
	for _, entry := range rejected {
		t.Logf("ZZ_ACCEPT item3 rejected_address=%s", entry)
	}
	if len(rejected) != 5 {
		t.Fatalf("rejected address count = %d, want 5", len(rejected))
	}

	// 4) One real transform: linear chain main -> t1 -> t2 with {{input}}.
	tplJail := impl.NewXsltExtensionJail(zzAcceptConfig())
	zzMustRegister(t, tplJail, impl.Stylesheet{
		Name:     "tpl-root",
		Identity: "tpl-root-id",
		Templates: []impl.Template{
			{Name: "main", Text: "Start:{{input}}", Apply: []string{"t1"}},
			{Name: "t1", Text: "a", Apply: []string{"t2"}},
			{Name: "t2", Text: "b"},
		},
	})
	tplCompiled, err := tplJail.Compile("tpl-root")
	if err != nil {
		t.Fatalf("template compile failed: %v", err)
	}
	output, err := tplJail.Transform(tplCompiled, []byte("Z"))
	if err != nil {
		t.Fatalf("transform failed: %v", err)
	}
	// Activation depths: main=1, t1=2, t2=3; MaxTemplateDepth=4.
	t.Logf("ZZ_ACCEPT item4 transform_max_template_depth=3 output_bytes=%d output=%q", len(output), string(output))
	if string(output) != "Start:Zab" || len(output) != 9 {
		t.Fatalf("transform output = %q (%d bytes), want %q (9 bytes)", output, len(output), "Start:Zab")
	}

	// Depth cap closes the chain when MaxTemplateDepth is 2 (t2 at depth 3).
	shallow := impl.NewXsltExtensionJail(impl.JailConfig{
		AllowedProtocols: []string{"https"}, AllowedHosts: []string{"docs.example.test"},
		MaxIncludes: 8, MaxDepth: 8, MaxTemplateDepth: 2, MaxOutputBytes: 4096,
	})
	zzMustRegister(t, shallow, impl.Stylesheet{
		Name:     "tpl-root",
		Identity: "tpl-root-id",
		Templates: []impl.Template{
			{Name: "main", Text: "Start:{{input}}", Apply: []string{"t1"}},
			{Name: "t1", Text: "a", Apply: []string{"t2"}},
			{Name: "t2", Text: "b"},
		},
	})
	shallowCompiled, err := shallow.Compile("tpl-root")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := shallow.Transform(shallowCompiled, []byte("Z")); !errors.Is(err, impl.ErrTemplateDepth) || out != nil {
		t.Fatalf("depth cap: out=%q err=%v, want nil + ErrTemplateDepth", out, err)
	}

	// Output budget boundary: exactly MaxOutputBytes is allowed, one more fails
	// with nil result.
	for _, limit := range []int{9, 8} {
		budgetJail := impl.NewXsltExtensionJail(impl.JailConfig{
			AllowedProtocols: []string{"https"}, AllowedHosts: []string{"docs.example.test"},
			MaxIncludes: 8, MaxDepth: 8, MaxTemplateDepth: 4, MaxOutputBytes: limit,
		})
		zzMustRegister(t, budgetJail, impl.Stylesheet{
			Name:     "tpl-root",
			Identity: "tpl-root-id",
			Templates: []impl.Template{
				{Name: "main", Text: "Start:{{input}}", Apply: []string{"t1"}},
				{Name: "t1", Text: "a", Apply: []string{"t2"}},
				{Name: "t2", Text: "b"},
			},
		})
		bc, err := budgetJail.Compile("tpl-root")
		if err != nil {
			t.Fatal(err)
		}
		out, err := budgetJail.Transform(bc, []byte("Z"))
		if limit == 9 {
			if err != nil || string(out) != "Start:Zab" {
				t.Fatalf("exact budget %d: out=%q err=%v", limit, out, err)
			}
		} else {
			if !errors.Is(err, impl.ErrOutputBudget) || out != nil {
				t.Fatalf("over budget %d: out=%q err=%v, want nil + ErrOutputBudget", limit, out, err)
			}
		}
	}
}

// TestZZSnapshotRoundTripAndConcurrency exercises snapshot/restore fidelity,
// malformed-payload atomicity and concurrent compile/snapshot/restore use.
func TestZZSnapshotRoundTripAndConcurrency(t *testing.T) {
	j := impl.NewXsltExtensionJail(zzAcceptConfig())
	if err := j.RegisterNamespace("urn:ext"); err != nil {
		t.Fatal(err)
	}
	if err := j.RegisterExtensionFunction("urn:ext", "f", 1); err != nil {
		t.Fatal(err)
	}
	zzMustRegister(t, j, impl.Stylesheet{
		Name:     "inc",
		Identity: "inc-id",
		Prefixes: map[string]string{"ext": "urn:ext"},
		Extensions: []impl.ExtensionCall{
			{Prefix: "ext", LocalName: "f", ArgCount: 1, Kind: impl.ExtensionFunction},
		},
		DocumentLoads: []impl.DocumentCall{
			{URI: "https://docs.example.test/inc.xml", IsLiteral: true},
		},
		Templates: []impl.Template{{Name: "part", Text: "inc-part"}},
	})
	zzMustRegister(t, j, impl.Stylesheet{
		Name:     "root",
		Identity: "root-id",
		Includes: []string{"inc"},
		Templates: []impl.Template{
			{Name: "main", Text: "root:{{input}}", Apply: []string{"part"}},
		},
	})
	compiled, err := j.Compile("root")
	if err != nil {
		t.Fatalf("initial compile failed: %v", err)
	}
	out, err := j.Transform(compiled, []byte("X"))
	if err != nil || string(out) != "root:Xinc-part" {
		t.Fatalf("initial transform = %q/%v, want root:Xinc-part", out, err)
	}

	statsBefore := j.Stats()
	configBefore := j.Config()
	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("snapshot failed: %v", err)
	}

	// Round trip into a differently-configured empty jail.
	restored := impl.NewXsltExtensionJail(impl.JailConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), configBefore) {
		t.Fatalf("restored config %+v != %+v", restored.Config(), configBefore)
	}
	if restored.Stats() != statsBefore {
		t.Fatalf("restored stats %+v != %+v", restored.Stats(), statsBefore)
	}
	restoredCompiled, err := restored.Compile("root")
	if err != nil {
		t.Fatalf("compile after restore failed: %v", err)
	}
	if restoredCompiled.IncludeCount != 1 || restoredCompiled.ExtensionCount != 1 || restoredCompiled.DocumentCount != 1 {
		t.Fatalf("restored compiled = %+v", restoredCompiled)
	}
	restoredOut, err := restored.Transform(restoredCompiled, []byte("X"))
	if err != nil || string(restoredOut) != "root:Xinc-part" {
		t.Fatalf("transform after restore = %q/%v", restoredOut, err)
	}
	// Re-compiling the restored root must not inflate the distinct count.
	if restored.Stats() != statsBefore {
		t.Fatalf("stats after restored recompile %+v != %+v", restored.Stats(), statsBefore)
	}

	// Empty and corrupt payloads are rejected and leave state intact.
	for _, bad := range [][]byte{nil, []byte(""), []byte("not-a-snapshot"), []byte(`{"format":"nope","version":1}`), []byte(`{"format":"` + implSnapshotFormatHint() + `","version":99}`)} {
		if err := j.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) err=%v, want ErrBadSnapshot", bad, err)
		}
	}
	if _, ok := j.LookupStylesheet("root"); !ok {
		t.Fatal("failed restore discarded the stylesheet store")
	}
	if j.Stats() != statsBefore {
		t.Fatalf("stats changed after rejected restores: %+v vs %+v", j.Stats(), statsBefore)
	}

	// Concurrent compile / transform / snapshot / restore / registration.
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iteration := 0; iteration < 40; iteration++ {
				switch iteration % 6 {
				case 0:
					_ = j.Stats()
				case 1:
					_ = j.NamespaceRegistered("urn:ext")
				case 2:
					if _, ok := j.LookupStylesheet("root"); !ok {
						t.Errorf("concurrent LookupStylesheet(root) missing")
						return
					}
				case 3:
					cc, compileErr := j.Compile("root")
					if compileErr == nil {
						if _, transformErr := j.Transform(cc, []byte("X")); transformErr != nil {
							t.Errorf("concurrent transform: %v", transformErr)
						}
					}
				case 4:
					snap, snapErr := j.Snapshot()
					if snapErr == nil {
						_ = j.Restore(snap)
					}
				case 5:
					name := fmt.Sprintf("stress-sheet-%d-%d", worker, iteration)
					_ = j.RegisterStylesheet(impl.Stylesheet{Name: name, Identity: name + "-id"})
				}
			}
		}(worker)
	}
	wg.Wait()

	// Restore the pristine snapshot and verify the original state and counts.
	if err := j.Restore(data); err != nil {
		t.Fatalf("final restore failed: %v", err)
	}
	if j.Stats() != statsBefore {
		t.Fatalf("final stats %+v != %+v", j.Stats(), statsBefore)
	}
	if _, ok := j.LookupStylesheet("stress-sheet-0-0"); ok {
		t.Fatal("stress registration survived the pristine restore")
	}
	finalCompiled, err := j.Compile("root")
	if err != nil {
		t.Fatalf("final compile failed: %v", err)
	}
	if finalCompiled.IncludeCount != 1 {
		t.Fatalf("final include count = %d, want 1", finalCompiled.IncludeCount)
	}
}

// TestZZDefensiveCopiesAndAtomicFailure verifies registration copies and that
// a failed compile publishes neither a result cache entry nor a success count.
func TestZZDefensiveCopiesAndAtomicFailure(t *testing.T) {
	j := impl.NewXsltExtensionJail(zzAcceptConfig())
	prefixes := map[string]string{"ext": "urn:ext"}
	ss := impl.Stylesheet{
		Name:     "mutable",
		Identity: "mutable-id",
		Prefixes: prefixes,
		Includes: []string{"missing-target"},
	}
	if err := j.RegisterStylesheet(ss); err != nil {
		t.Fatal(err)
	}
	prefixes["ext"] = "urn:tampered"
	ss.Includes[0] = "tampered-target"
	got, ok := j.LookupStylesheet("mutable")
	if !ok {
		t.Fatal("lookup failed")
	}
	if got.Prefixes["ext"] != "urn:ext" || len(got.Includes) != 1 || got.Includes[0] != "missing-target" {
		t.Fatalf("registration did not defensively copy: %+v", got)
	}
	got.Prefixes["ext"] = "urn:evil"
	if again, _ := j.LookupStylesheet("mutable"); again.Prefixes["ext"] != "urn:ext" {
		t.Fatal("LookupStylesheet did not return a copy")
	}

	before := j.Stats()
	if _, err := j.Compile("mutable"); !errors.Is(err, impl.ErrIncludeNotFound) {
		t.Fatalf("compile err=%v, want ErrIncludeNotFound", err)
	}
	after := j.Stats()
	if after.Compiled != before.Compiled || after.Rejected != before.Rejected+1 {
		t.Fatalf("stats after failed compile: before=%+v after=%+v", before, after)
	}
}

// implSnapshotFormatHint returns the marker prefix used by the implementation
// without relying on an exported constant.
func implSnapshotFormatHint() string {
	return "gsb/batch64-go-safety-vuln-09/xslt-extension-jail"
}
