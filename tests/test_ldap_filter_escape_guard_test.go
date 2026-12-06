package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-vuln-10"
)

func newFilterGuard(maxLength, maxDepth, maxAttributes, maxValue int) *impl.LdapFilterEscapeGuard {
	return impl.NewLdapFilterEscapeGuard(impl.FilterConfig{
		MaxFilterLength: maxLength,
		MaxDepth:        maxDepth,
		MaxAttributes:   maxAttributes,
		MaxValueLength:  maxValue,
	})
}

func mustAllowAttribute(t *testing.T, g *impl.LdapFilterEscapeGuard, name string) {
	t.Helper()
	if err := g.AllowAttribute(name); err != nil {
		t.Fatalf("AllowAttribute(%q) failed: %v", name, err)
	}
}

func mustAllowOption(t *testing.T, g *impl.LdapFilterEscapeGuard, option string) {
	t.Helper()
	if err := g.AllowOption(option); err != nil {
		t.Fatalf("AllowOption(%q) failed: %v", option, err)
	}
}

func TestAllowAttributeAndOptionValidation(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	if err := g.AllowAttribute(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank attribute error = %v, want ErrInvalidRequest", err)
	}
	mustAllowAttribute(t, g, "cn")
	if err := g.AllowAttribute("cn"); err != nil {
		t.Fatalf("idempotent AllowAttribute failed: %v", err)
	}
	if err := g.AllowOption(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank option error = %v, want ErrInvalidRequest", err)
	}
	mustAllowOption(t, g, "lang-en")
	if err := g.AllowOption("lang-en"); err != nil {
		t.Fatalf("idempotent AllowOption failed: %v", err)
	}
	stats := g.Stats()
	if stats.Attributes != 1 || stats.Options != 1 {
		t.Fatalf("stats = %+v, want one attribute and one option", stats)
	}
}

func TestEscapeValueSpecialCharacters(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	cases := []struct {
		raw  string
		want string
	}{
		{"a(b)c", `a\28b\29c`},
		{"a*b", `a\2ab`},
		{"a\\b", `a\5cb`},
		{"plain", "plain"},
		{"", ""},
	}
	for _, tc := range cases {
		got, err := g.EscapeValue(tc.raw)
		if err != nil {
			t.Fatalf("EscapeValue(%q) failed: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("EscapeValue(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestValidateValueRejectsNULAndBadEncoding(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 3)
	if err := g.ValidateValue("a\x00b"); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("NUL value error = %v, want ErrInvalidValue", err)
	}
	if err := g.ValidateValue(string([]byte{0xff, 0xfe})); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("invalid UTF-8 error = %v, want ErrInvalidValue", err)
	}
	if err := g.ValidateValue("abcd"); !errors.Is(err, impl.ErrValueTooLong) {
		t.Fatalf("oversize value error = %v, want ErrValueTooLong", err)
	}
	if err := g.ValidateValue("abc"); err != nil {
		t.Fatalf("valid value rejected: %v", err)
	}
}

func TestBuildEqualityFilter(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	filter, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn", Value: "Alice"})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if filter != "(cn=Alice)" {
		t.Fatalf("filter = %q, want (cn=Alice)", filter)
	}
	if stats := g.Stats(); stats.Built != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one built filter", stats)
	}
}

func TestBuildPresentFilter(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	filter, err := g.Build(impl.FilterPredicate{Kind: impl.FilterPresent, Attribute: "cn"})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if filter != "(cn=*)" {
		t.Fatalf("filter = %q, want (cn=*)", filter)
	}
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterPresent, Attribute: "cn", Value: "x"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("present with value error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Build(impl.FilterPredicate{
		Kind:      impl.FilterPresent,
		Attribute: "cn",
		Children:  []impl.FilterPredicate{{Kind: impl.FilterEqual, Attribute: "cn", Value: "x"}},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("present with children error = %v, want ErrInvalidRequest", err)
	}
}

func TestBuildAndOrNot(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	mustAllowAttribute(t, g, "sn")
	andFilter, err := g.Build(impl.FilterPredicate{
		Kind: impl.FilterAnd,
		Children: []impl.FilterPredicate{
			{Kind: impl.FilterEqual, Attribute: "cn", Value: "Alice"},
			{Kind: impl.FilterNot, Children: []impl.FilterPredicate{
				{Kind: impl.FilterEqual, Attribute: "sn", Value: "Bob"},
			}},
		},
	})
	if err != nil {
		t.Fatalf("Build(and) failed: %v", err)
	}
	if andFilter != "(&(cn=Alice)(!(sn=Bob)))" {
		t.Fatalf("and filter = %q", andFilter)
	}
	orFilter, err := g.Build(impl.FilterPredicate{
		Kind: impl.FilterOr,
		Children: []impl.FilterPredicate{
			{Kind: impl.FilterPresent, Attribute: "cn"},
			{Kind: impl.FilterEqual, Attribute: "sn", Value: "Lee"},
		},
	})
	if err != nil {
		t.Fatalf("Build(or) failed: %v", err)
	}
	if orFilter != "(|(cn=*)(sn=Lee))" {
		t.Fatalf("or filter = %q", orFilter)
	}
}

func TestBuildRejectsUnknownAttribute(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "mail", Value: "x"}); !errors.Is(err, impl.ErrAttributeNotAllowed) {
		t.Fatalf("unknown attribute error = %v, want ErrAttributeNotAllowed", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Built != 0 {
		t.Fatalf("stats = %+v, want one rejection and no build", stats)
	}
}

func TestBuildRejectsUnknownOption(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	mustAllowOption(t, g, "lang-en")
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn;lang-fr", Value: "Alice"}); !errors.Is(err, impl.ErrOptionNotAllowed) {
		t.Fatalf("unknown option error = %v, want ErrOptionNotAllowed", err)
	}
}

func TestBuildRejectsDepth(t *testing.T) {
	g := newFilterGuard(256, 2, 8, 64)
	mustAllowAttribute(t, g, "cn")
	_, err := g.Build(impl.FilterPredicate{
		Kind: impl.FilterAnd,
		Children: []impl.FilterPredicate{
			{Kind: impl.FilterNot, Children: []impl.FilterPredicate{
				{Kind: impl.FilterEqual, Attribute: "cn", Value: "Alice"},
			}},
		},
	})
	if !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("depth error = %v, want ErrDepthExceeded", err)
	}
}

func TestBuildRejectsFilterLength(t *testing.T) {
	g := newFilterGuard(12, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn", Value: "abcdefghij"}); !errors.Is(err, impl.ErrFilterTooLong) {
		t.Fatalf("length error = %v, want ErrFilterTooLong", err)
	}
}

func TestBuildRejectsAttributeBudget(t *testing.T) {
	g := newFilterGuard(256, 4, 1, 64)
	mustAllowAttribute(t, g, "cn")
	mustAllowAttribute(t, g, "sn")
	if _, err := g.Build(impl.FilterPredicate{
		Kind: impl.FilterAnd,
		Children: []impl.FilterPredicate{
			{Kind: impl.FilterEqual, Attribute: "cn", Value: "Alice"},
			{Kind: impl.FilterEqual, Attribute: "sn", Value: "Lee"},
		},
	}); !errors.Is(err, impl.ErrAttributeBudget) {
		t.Fatalf("attribute budget error = %v, want ErrAttributeBudget", err)
	}
}

func TestParseRoundTrip(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	filter, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn", Value: "a(b)c"})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	parsed, err := g.Parse(filter)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	want := impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn", Value: "a(b)c"}
	if !reflect.DeepEqual(parsed, want) {
		t.Fatalf("parsed = %+v, want %+v", parsed, want)
	}
	for _, bad := range []string{"(cn=abc", "(cn=abc))", "(cn=\\zz)"} {
		if _, err := g.Parse(bad); !errors.Is(err, impl.ErrInvalidFilter) {
			t.Fatalf("Parse(%q) error = %v, want ErrInvalidFilter", bad, err)
		}
	}
	shallow := newFilterGuard(256, 1, 8, 64)
	if _, err := shallow.Parse("(&(cn=a)(cn=b))"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("parse depth error = %v, want ErrDepthExceeded", err)
	}
}

func TestValidateChecksDescriptor(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	mustAllowOption(t, g, "lang-en")
	if err := g.Validate("(cn=Alice)"); err != nil {
		t.Fatalf("valid filter rejected: %v", err)
	}
	if err := g.Validate("(mail=Alice)"); !errors.Is(err, impl.ErrAttributeNotAllowed) {
		t.Fatalf("unknown attribute error = %v, want ErrAttributeNotAllowed", err)
	}
	if err := g.Validate("(cn;lang-en=Alice)"); err != nil {
		t.Fatalf("allowed option rejected: %v", err)
	}
	if err := g.Validate("(cn;lang-fr=Alice)"); !errors.Is(err, impl.ErrOptionNotAllowed) {
		t.Fatalf("unknown option error = %v, want ErrOptionNotAllowed", err)
	}
}

func TestStatsAndRejected(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn", Value: "Alice"}); err != nil {
		t.Fatalf("first Build failed: %v", err)
	}
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterPresent, Attribute: "cn"}); err != nil {
		t.Fatalf("second Build failed: %v", err)
	}
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "mail", Value: "x"}); !errors.Is(err, impl.ErrAttributeNotAllowed) {
		t.Fatalf("rejected Build error = %v, want ErrAttributeNotAllowed", err)
	}
	stats := g.Stats()
	if stats.Built != 2 || stats.Rejected != 1 || stats.Attributes != 1 {
		t.Fatalf("stats = %+v, want two built, one rejected and one attribute", stats)
	}
}

func TestSnapshotRestorePreservesFilterState(t *testing.T) {
	g := newFilterGuard(256, 4, 8, 64)
	mustAllowAttribute(t, g, "cn")
	mustAllowOption(t, g, "lang-en")
	if _, err := g.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn;lang-en", Value: "Alice"}); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLdapFilterEscapeGuard(impl.FilterConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.Validate("(cn;lang-en=Alice)"); err != nil {
		t.Fatalf("restored allow lists rejected a valid descriptor: %v", err)
	}
	if _, err := restored.Build(impl.FilterPredicate{Kind: impl.FilterEqual, Attribute: "cn", Value: "Bob"}); err != nil {
		t.Fatalf("Build after restore failed: %v", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Validate("(cn=Alice)"); err != nil {
		t.Fatalf("malformed restore discarded the allow lists: %v", err)
	}
}
