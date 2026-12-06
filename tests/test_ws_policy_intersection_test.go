package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-auth-12"
)

func newWS() *impl.WsPolicyIntersection {
	return impl.NewWsPolicyIntersection(impl.PolicyConfig{MaxAlternatives: 8, MaxAssertions: 8})
}

func wsAssertion(name string, required bool, kv ...string) impl.Assertion {
	params := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		params[kv[i]] = kv[i+1]
	}
	return impl.Assertion{Name: name, Required: required, Parameters: params}
}

func wsAlt(name string, assertions ...impl.Assertion) impl.Alternative {
	return impl.Alternative{Name: name, Assertions: assertions}
}

func mustRegister(t *testing.T, w *impl.WsPolicyIntersection, name string, strength int) {
	t.Helper()
	if err := w.RegisterAssertion(name, strength); err != nil {
		t.Fatalf("RegisterAssertion(%q, %d) failed: %v", name, strength, err)
	}
}

func mustParse(t *testing.T, w *impl.WsPolicyIntersection, name string, alts ...impl.Alternative) {
	t.Helper()
	if _, err := w.ParsePolicy(name, alts); err != nil {
		t.Fatalf("ParsePolicy(%q) failed: %v", name, err)
	}
}

func mustIntersect(t *testing.T, w *impl.WsPolicyIntersection, policyA, policyB string) impl.IntersectionResult {
	t.Helper()
	result, err := w.Intersect(policyA, policyB)
	if err != nil {
		t.Fatalf("Intersect(%q, %q) failed: %v", policyA, policyB, err)
	}
	return result
}

func TestRegisterAssertionValidatesAndSortsNames(t *testing.T) {
	w := newWS()
	if err := w.RegisterAssertion(" ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank assertion error = %v, want ErrInvalidRequest", err)
	}
	if err := w.RegisterAssertion("transport", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative strength error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "encryption", 3)
	mustRegister(t, w, "auth", 5)
	if err := w.RegisterAssertion("auth", 5); !errors.Is(err, impl.ErrAssertionRegistered) {
		t.Fatalf("duplicate assertion error = %v, want ErrAssertionRegistered", err)
	}
	got := w.KnownAssertions()
	want := []string{"auth", "encryption", "transport"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("KnownAssertions = %v, want %v", got, want)
	}
	if stats := w.Stats(); stats.KnownAssertions != 3 {
		t.Fatalf("known assertions = %d, want 3", stats.KnownAssertions)
	}
}

func TestParsePolicyValidatesDocumentShape(t *testing.T) {
	w := newWS()
	if _, err := w.ParsePolicy(" ", []impl.Alternative{wsAlt("a", wsAssertion("transport", true))}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank document error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.ParsePolicy("empty", nil); !errors.Is(err, impl.ErrEmptyPolicy) {
		t.Fatalf("empty policy error = %v, want ErrEmptyPolicy", err)
	}
	if _, err := w.ParsePolicy("blank-alt", []impl.Alternative{wsAlt(" ", wsAssertion("transport", true))}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank alternative error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := w.ParsePolicy("dup-alt", []impl.Alternative{wsAlt("same", wsAssertion("transport", true)), wsAlt("same", wsAssertion("auth", true))}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("duplicate alternative error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := w.ParsePolicy("blank-assertion", []impl.Alternative{wsAlt("a", wsAssertion(" ", true))}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank assertion error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := w.ParsePolicy("blank-param", []impl.Alternative{wsAlt("a", wsAssertion("transport", true, " ", "x"))}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank parameter key error = %v, want ErrInvalidPolicy", err)
	}
	mustParse(t, w, "policy-a", wsAlt("edge", wsAssertion("transport", true)))
	if _, err := w.ParsePolicy("policy-a", []impl.Alternative{wsAlt("edge", wsAssertion("transport", true))}); !errors.Is(err, impl.ErrDocumentExists) {
		t.Fatalf("duplicate document error = %v, want ErrDocumentExists", err)
	}
	doc, ok := w.Document("policy-a")
	if !ok || doc.Name != "policy-a" || len(doc.Alternatives) != 1 {
		t.Fatalf("Document = %+v/%v, want one alternative", doc, ok)
	}
	if stats := w.Stats(); stats.Documents != 1 || stats.Alternatives != 1 || stats.Assertions != 1 {
		t.Fatalf("stats = %+v, want one document with one alternative", stats)
	}
}

func TestParsePolicyEnforcesBudgets(t *testing.T) {
	w := impl.NewWsPolicyIntersection(impl.PolicyConfig{MaxAlternatives: 1, MaxAssertions: 1})
	if _, err := w.ParsePolicy("two-alts", []impl.Alternative{
		wsAlt("a", wsAssertion("transport", true)),
		wsAlt("b", wsAssertion("auth", true)),
	}); !errors.Is(err, impl.ErrPolicyBudget) {
		t.Fatalf("alternative budget error = %v, want ErrPolicyBudget", err)
	}
	if _, ok := w.Document("two-alts"); ok {
		t.Fatal("rejected document was registered")
	}
	if _, err := w.ParsePolicy("two-assertions", []impl.Alternative{
		wsAlt("a", wsAssertion("transport", true), wsAssertion("auth", true)),
	}); !errors.Is(err, impl.ErrPolicyBudget) {
		t.Fatalf("assertion budget error = %v, want ErrPolicyBudget", err)
	}
	unbounded := impl.NewWsPolicyIntersection(impl.PolicyConfig{})
	if _, err := unbounded.ParsePolicy("wide", []impl.Alternative{
		wsAlt("a", wsAssertion("transport", true), wsAssertion("auth", true)),
		wsAlt("b", wsAssertion("encryption", true), wsAssertion("audit", true)),
	}); err != nil {
		t.Fatalf("unbounded ParsePolicy failed: %v", err)
	}
}

func TestDocumentAndDropDocument(t *testing.T) {
	w := newWS()
	if _, ok := w.Document("policy-a"); ok {
		t.Fatal("Document reported an unknown policy")
	}
	if err := w.DropDocument("policy-a"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("drop unknown document error = %v, want ErrDocumentNotFound", err)
	}
	mustParse(t, w, "policy-a", wsAlt("edge", wsAssertion("transport", true)))
	doc, ok := w.Document("policy-a")
	if !ok || len(doc.Alternatives) != 1 || doc.Alternatives[0].Name != "edge" {
		t.Fatalf("Document = %+v/%v, want the edge alternative", doc, ok)
	}
	if err := w.DropDocument("policy-a"); err != nil {
		t.Fatalf("DropDocument failed: %v", err)
	}
	if _, ok := w.Document("policy-a"); ok {
		t.Fatal("dropped document is still registered")
	}
	mustParse(t, w, "policy-a", wsAlt("fresh", wsAssertion("auth", true)))
	if stats := w.Stats(); stats.Documents != 1 || stats.Alternatives != 1 {
		t.Fatalf("stats after drop and reparse = %+v, want one document", stats)
	}
}

func TestIntersectRequiresBothDocuments(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	if _, err := w.Intersect("policy-a", "policy-b"); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("missing documents error = %v, want ErrPolicyNotFound", err)
	}
	mustParse(t, w, "policy-a", wsAlt("edge", wsAssertion("transport", true)))
	if _, err := w.Intersect("policy-a", "policy-b"); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("missing second document error = %v, want ErrPolicyNotFound", err)
	}
	if _, err := w.Intersect("policy-b", "policy-a"); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("missing first document error = %v, want ErrPolicyNotFound", err)
	}
	if stats := w.Stats(); stats.Intersections != 3 || stats.Failures != 3 {
		t.Fatalf("stats = %+v, want three failed intersections", stats)
	}
}

func TestIntersectSelectsHighestStrength(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "encryption", 3)
	mustRegister(t, w, "auth", 5)
	mustParse(t, w, "policy-a",
		wsAlt("low", wsAssertion("transport", true)),
		wsAlt("high", wsAssertion("encryption", true), wsAssertion("auth", true)),
	)
	mustParse(t, w, "policy-b",
		wsAlt("low", wsAssertion("transport", true)),
		wsAlt("high", wsAssertion("encryption", true), wsAssertion("auth", true)),
	)
	result := mustIntersect(t, w, "policy-a", "policy-b")
	if result.Alternative.Name != "high+high" {
		t.Fatalf("selected alternative = %q, want high+high", result.Alternative.Name)
	}
	if result.IndexA != 1 || result.IndexB != 1 {
		t.Fatalf("selected indexes = %d/%d, want 1/1", result.IndexA, result.IndexB)
	}
	if result.Strength != 8 || result.Matched != 2 || len(result.Alternative.Assertions) != 2 {
		t.Fatalf("result = %+v, want strength 8 over two assertions", result)
	}
	if result.PolicyA != "policy-a" || result.PolicyB != "policy-b" {
		t.Fatalf("result policy names = %q/%q, want policy-a/policy-b", result.PolicyA, result.PolicyB)
	}
}

func TestIntersectBreaksStrengthTiesByAssertionCount(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "auth", 5)
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "encryption", 3)
	mustParse(t, w, "policy-a",
		wsAlt("single", wsAssertion("auth", true)),
		wsAlt("pair", wsAssertion("transport", true), wsAssertion("encryption", true)),
	)
	mustParse(t, w, "policy-b",
		wsAlt("single", wsAssertion("auth", true)),
		wsAlt("pair", wsAssertion("transport", true), wsAssertion("encryption", true)),
	)
	result := mustIntersect(t, w, "policy-a", "policy-b")
	if result.Alternative.Name != "pair+pair" {
		t.Fatalf("selected alternative = %q, want pair+pair", result.Alternative.Name)
	}
	if result.Strength != 5 || result.Matched != 2 || result.IndexA != 1 || result.IndexB != 1 {
		t.Fatalf("result = %+v, want a two-assertion candidate with strength 5", result)
	}
}

func TestIntersectFailsWhenNothingIsShared(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "encryption", 3)
	mustParse(t, w, "policy-a", wsAlt("edge", wsAssertion("transport", true)))
	mustParse(t, w, "policy-b", wsAlt("edge", wsAssertion("encryption", true)))
	if _, err := w.Intersect("policy-a", "policy-b"); !errors.Is(err, impl.ErrEmptyIntersection) {
		t.Fatalf("empty intersection error = %v, want ErrEmptyIntersection", err)
	}
	if stats := w.Stats(); stats.Failures != 1 {
		t.Fatalf("failures = %d, want 1", stats.Failures)
	}
}

func TestIntersectSkipsAlternativesWithUnknownRequiredAssertions(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustParse(t, w, "policy-a",
		wsAlt("unusable", wsAssertion("unregistered-required", true), wsAssertion("transport", true)),
		wsAlt("usable", wsAssertion("transport", true)),
	)
	mustParse(t, w, "policy-b", wsAlt("edge", wsAssertion("transport", true)))
	result := mustIntersect(t, w, "policy-a", "policy-b")
	if result.IndexA != 1 || result.Alternative.Name != "usable+edge" {
		t.Fatalf("result = %+v, want the usable alternative at index 1", result)
	}
	if result.Strength != 2 || result.Matched != 1 {
		t.Fatalf("result = %+v, want strength 2 over one assertion", result)
	}
}

func TestIntersectRejectsParameterMismatch(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "encryption", 3)
	mustParse(t, w, "policy-a", wsAlt("edge", wsAssertion("encryption", true, "alg", "aes")))
	mustParse(t, w, "policy-b", wsAlt("edge", wsAssertion("encryption", true, "alg", "chacha")))
	if _, err := w.Intersect("policy-a", "policy-b"); !errors.Is(err, impl.ErrEmptyIntersection) {
		t.Fatalf("parameter mismatch error = %v, want ErrEmptyIntersection", err)
	}
	if err := w.DropDocument("policy-b"); err != nil {
		t.Fatalf("DropDocument failed: %v", err)
	}
	mustParse(t, w, "policy-b", wsAlt("edge", wsAssertion("encryption", true, "alg", "aes")))
	result := mustIntersect(t, w, "policy-a", "policy-b")
	if len(result.Alternative.Assertions) != 1 {
		t.Fatalf("assertions = %+v, want one", result.Alternative.Assertions)
	}
	if got := result.Alternative.Assertions[0].Parameters["alg"]; got != "aes" {
		t.Fatalf("parameter alg = %q, want aes", got)
	}
}

func TestCandidatesOrderAndIntersectAgreement(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "encryption", 3)
	mustRegister(t, w, "auth", 5)
	mustParse(t, w, "policy-a",
		wsAlt("low", wsAssertion("transport", true)),
		wsAlt("high", wsAssertion("encryption", true), wsAssertion("auth", true)),
	)
	mustParse(t, w, "policy-b",
		wsAlt("low", wsAssertion("transport", true)),
		wsAlt("high", wsAssertion("encryption", true), wsAssertion("auth", true)),
	)
	candidates, err := w.Candidates("policy-a", "policy-b")
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("candidates = %d, want 2 alternative combinations", len(candidates))
	}
	for i := 1; i < len(candidates); i++ {
		if candidates[i-1].Strength < candidates[i].Strength {
			t.Fatalf("candidates not ordered by strength: %+v", candidates)
		}
	}
	if candidates[0].Alternative.Name != "high+high" || candidates[0].Strength != 8 {
		t.Fatalf("first candidate = %+v, want high+high with strength 8", candidates[0])
	}
	selected := mustIntersect(t, w, "policy-a", "policy-b")
	if !reflect.DeepEqual(selected, candidates[0]) {
		t.Fatalf("Intersect = %+v, want first candidate %+v", selected, candidates[0])
	}
}

func TestIntersectionContainsOnlySharedAssertions(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "audit", 1)
	mustParse(t, w, "policy-a", wsAlt("edge", wsAssertion("transport", true), wsAssertion("audit", true)))
	mustParse(t, w, "policy-b", wsAlt("edge", wsAssertion("transport", true)))
	result := mustIntersect(t, w, "policy-a", "policy-b")
	if len(result.Alternative.Assertions) != 1 {
		t.Fatalf("assertions = %+v, want only the shared assertion", result.Alternative.Assertions)
	}
	if result.Alternative.Assertions[0].Name != "transport" {
		t.Fatalf("shared assertion = %q, want transport", result.Alternative.Assertions[0].Name)
	}
	if result.Strength != 2 || result.Matched != 1 {
		t.Fatalf("result = %+v, want strength 2 over one assertion", result)
	}
}

func TestStatsTrackDocumentsAndCalls(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "auth", 5)
	mustParse(t, w, "policy-a",
		wsAlt("one", wsAssertion("transport", true)),
		wsAlt("two", wsAssertion("auth", true)),
	)
	mustIntersect(t, w, "policy-a", "policy-a")
	if _, err := w.Intersect("policy-a", "policy-missing"); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("missing document error = %v, want ErrPolicyNotFound", err)
	}
	stats := w.Stats()
	if stats.Documents != 1 || stats.Alternatives != 2 || stats.Assertions != 2 {
		t.Fatalf("stats = %+v, want one document with two alternatives", stats)
	}
	if stats.KnownAssertions != 2 || stats.Intersections != 2 || stats.Failures != 1 {
		t.Fatalf("call stats = %+v, want two calls and one failure", stats)
	}
}

func TestSnapshotRestorePreservesOrderAndSelection(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustRegister(t, w, "encryption", 3)
	mustRegister(t, w, "auth", 5)
	mustParse(t, w, "policy-a",
		wsAlt("low", wsAssertion("transport", true)),
		wsAlt("high", wsAssertion("encryption", true), wsAssertion("auth", true)),
	)
	mustParse(t, w, "policy-b",
		wsAlt("low", wsAssertion("transport", true)),
		wsAlt("high", wsAssertion("encryption", true), wsAssertion("auth", true)),
	)
	before := mustIntersect(t, w, "policy-a", "policy-b")
	beforeCandidates, err := w.Candidates("policy-a", "policy-b")
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	beforeStats := w.Stats()
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewWsPolicyIntersection(impl.PolicyConfig{MaxAlternatives: 1, MaxAssertions: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.KnownAssertions(); !reflect.DeepEqual(got, []string{"auth", "encryption", "transport"}) {
		t.Fatalf("restored assertions = %v", got)
	}
	after := mustIntersect(t, restored, "policy-a", "policy-b")
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("selection after restore = %+v, want %+v", after, before)
	}
	afterCandidates, err := restored.Candidates("policy-a", "policy-b")
	if err != nil {
		t.Fatalf("Candidates after restore failed: %v", err)
	}
	if !reflect.DeepEqual(afterCandidates, beforeCandidates) {
		t.Fatalf("candidates after restore = %+v, want %+v", afterCandidates, beforeCandidates)
	}
	if got := restored.Stats(); got.Documents != beforeStats.Documents || got.Alternatives != beforeStats.Alternatives || got.Assertions != beforeStats.Assertions || got.KnownAssertions != beforeStats.KnownAssertions {
		t.Fatalf("restored stats = %+v, want config counts of %+v", got, beforeStats)
	}
	if err := restored.DropDocument("policy-b"); err != nil {
		t.Fatalf("DropDocument after restore failed: %v", err)
	}
	mustParse(t, restored, "policy-c", wsAlt("edge", wsAssertion("transport", true)))
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	w := newWS()
	mustRegister(t, w, "transport", 2)
	mustParse(t, w, "policy-a", wsAlt("edge", wsAssertion("transport", true)))
	mustParse(t, w, "policy-b", wsAlt("edge", wsAssertion("transport", true)))
	before := w.Stats()
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if after := w.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, ok := w.Document("policy-a"); !ok {
		t.Fatal("document disappeared after bad restore")
	}
	result := mustIntersect(t, w, "policy-a", "policy-b")
	if result.Alternative.Name != "edge+edge" || result.Strength != 2 {
		t.Fatalf("intersection after bad restore = %+v, want edge+edge with strength 2", result)
	}
}
