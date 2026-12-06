package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-03"
)

var brokerNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func newBroker(max int) *impl.AttributeQueryBroker {
	b := impl.NewAttributeQueryBroker(impl.BrokerConfig{MaxAttributesPerQuery: max})
	b.SetNow(brokerNow)
	return b
}

func mustPeer(t *testing.T, b *impl.AttributeQueryBroker, peerID string) {
	t.Helper()
	if err := b.RegisterPeer(peerID); err != nil {
		t.Fatalf("RegisterPeer(%q) failed: %v", peerID, err)
	}
}

func mustGrant(t *testing.T, b *impl.AttributeQueryBroker, peerID string, attributes []string) {
	t.Helper()
	if err := b.GrantAttributes(peerID, attributes); err != nil {
		t.Fatalf("GrantAttributes(%q, %v) failed: %v", peerID, attributes, err)
	}
}

func mustSubject(t *testing.T, b *impl.AttributeQueryBroker, subjectID string, attributes map[string][]string) {
	t.Helper()
	if err := b.RegisterSubject(subjectID, attributes); err != nil {
		t.Fatalf("RegisterSubject(%q) failed: %v", subjectID, err)
	}
}

func mustConfirm(t *testing.T, b *impl.AttributeQueryBroker, subjectID string) {
	t.Helper()
	if err := b.ConfirmSubject(subjectID, "assertion-"+subjectID); err != nil {
		t.Fatalf("ConfirmSubject(%q) failed: %v", subjectID, err)
	}
}

func mustQuery(t *testing.T, b *impl.AttributeQueryBroker, query impl.AttributeQuery) impl.AttributeResponse {
	t.Helper()
	response, err := b.Query(query)
	if err != nil {
		t.Fatalf("Query(%q) failed: %v", query.QueryID, err)
	}
	return response
}

func sameResponse(t *testing.T, got, want impl.AttributeResponse) {
	t.Helper()
	if got.QueryID != want.QueryID || got.PeerID != want.PeerID || got.SubjectID != want.SubjectID {
		t.Fatalf("response identity = %+v, want %+v", got, want)
	}
	if got.Signature != want.Signature {
		t.Fatalf("signature = %q, want %q", got.Signature, want.Signature)
	}
	if !got.IssuedAt.Equal(want.IssuedAt) {
		t.Fatalf("issued at = %v, want %v", got.IssuedAt, want.IssuedAt)
	}
	if len(got.Attributes) != len(want.Attributes) {
		t.Fatalf("attribute count = %d, want %d", len(got.Attributes), len(want.Attributes))
	}
	for i := range want.Attributes {
		if got.Attributes[i].Name != want.Attributes[i].Name {
			t.Fatalf("attribute %d name = %q, want %q", i, got.Attributes[i].Name, want.Attributes[i].Name)
		}
		if len(got.Attributes[i].Values) != len(want.Attributes[i].Values) {
			t.Fatalf("attribute %q value count = %d, want %d", want.Attributes[i].Name, len(got.Attributes[i].Values), len(want.Attributes[i].Values))
		}
		for j := range want.Attributes[i].Values {
			if got.Attributes[i].Values[j] != want.Attributes[i].Values[j] {
				t.Fatalf("attribute %q value %d = %q, want %q", want.Attributes[i].Name, j, got.Attributes[i].Values[j], want.Attributes[i].Values[j])
			}
		}
	}
}

func TestRegisterPeerValidatesAndRejectsDuplicates(t *testing.T) {
	b := newBroker(4)
	if err := b.RegisterPeer(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRequest", err)
	}
	mustPeer(t, b, "peer-a")
	if err := b.RegisterPeer("peer-a"); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	if stats := b.Stats(); stats.Peers != 1 {
		t.Fatalf("peers = %d, want 1", stats.Peers)
	}
}

func TestRegisterSubjectValidatesAndCopiesAttributes(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept"})
	attributes := map[string][]string{"dept": {"engineering"}}
	mustSubject(t, b, "alice", attributes)
	if err := b.RegisterSubject("alice", map[string][]string{"dept": {"sales"}}); !errors.Is(err, impl.ErrSubjectExists) {
		t.Fatalf("duplicate subject error = %v, want ErrSubjectExists", err)
	}
	delete(attributes, "dept")
	mustConfirm(t, b, "alice")
	response := mustQuery(t, b, impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "alice",
		Confirmation: "assertion-alice",
		Attributes:   []string{"dept"},
	})
	if len(response.Attributes) != 1 || response.Attributes[0].Name != "dept" {
		t.Fatalf("attributes = %+v, want the copied dept attribute", response.Attributes)
	}
	if stats := b.Stats(); stats.Subjects != 1 || stats.Confirmed != 1 {
		t.Fatalf("stats = %+v, want one subject and one confirmation", stats)
	}
}

func TestGrantAttributesRequiresKnownPeer(t *testing.T) {
	b := newBroker(4)
	if err := b.GrantAttributes("peer-ghost", []string{"dept"}); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown peer error = %v, want ErrPeerUnknown", err)
	}
	mustPeer(t, b, "peer-a")
	if err := b.GrantAttributes("peer-a", []string{"dept", " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank attribute error = %v, want ErrInvalidRequest", err)
	}
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustGrant(t, b, "peer-a", []string{"dept"})
}

func TestConfirmSubjectRequiresKnownSubjectAndAssertion(t *testing.T) {
	b := newBroker(4)
	if err := b.ConfirmSubject("alice", "assertion"); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("unknown subject error = %v, want ErrSubjectUnknown", err)
	}
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	if err := b.ConfirmSubject("alice", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank assertion error = %v, want ErrInvalidRequest", err)
	}
	mustConfirm(t, b, "alice")
	mustConfirm(t, b, "alice")
	if stats := b.Stats(); stats.Confirmed != 1 {
		t.Fatalf("confirmed subjects = %d, want 1", stats.Confirmed)
	}
}

func TestQueryRequiresConfirmedSubject(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	query := impl.AttributeQuery{QueryID: "q-1", PeerID: "peer-a", SubjectID: "alice", Confirmation: "assertion", Attributes: []string{"dept"}}
	if _, err := b.Query(query); !errors.Is(err, impl.ErrSubjectNotConfirmed) {
		t.Fatalf("unconfirmed query error = %v, want ErrSubjectNotConfirmed", err)
	}
	stats := b.Stats()
	if stats.Responses != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no response and one rejection", stats)
	}
	if _, ok := b.Lookup("q-1"); ok {
		t.Fatal("rejected query was cached")
	}
}

func TestQueryFiltersRequestedAndGrantedAttributes(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustSubject(t, b, "alice", map[string][]string{
		"dept":  {"engineering"},
		"title": {"sre"},
		"email": {"alice@example.test"},
	})
	mustConfirm(t, b, "alice")
	response := mustQuery(t, b, impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "alice",
		Confirmation: "assertion-alice",
		Attributes:   []string{"dept", "title", "email"},
	})
	if len(response.Attributes) != 1 {
		t.Fatalf("attributes = %+v, want only the granted dept attribute", response.Attributes)
	}
	if response.Attributes[0].Name != "dept" || len(response.Attributes[0].Values) != 1 || response.Attributes[0].Values[0] != "engineering" {
		t.Fatalf("dept attribute = %+v, want engineering", response.Attributes[0])
	}
	if response.Signature == "" {
		t.Fatal("response has an empty signature")
	}
	if stats := b.Stats(); stats.Responses != 1 {
		t.Fatalf("responses = %d, want 1", stats.Responses)
	}
}

func TestQuerySkipsAttributesSubjectDoesNotHold(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept", "title"})
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	mustConfirm(t, b, "alice")
	response := mustQuery(t, b, impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "alice",
		Confirmation: "assertion-alice",
		Attributes:   []string{"dept", "title"},
	})
	if len(response.Attributes) != 1 || response.Attributes[0].Name != "dept" {
		t.Fatalf("attributes = %+v, want only dept", response.Attributes)
	}
}

func TestQueryWithoutGrantsReturnsNoAttributes(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	mustConfirm(t, b, "alice")
	response := mustQuery(t, b, impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "alice",
		Confirmation: "assertion-alice",
		Attributes:   []string{"dept"},
	})
	if len(response.Attributes) != 0 {
		t.Fatalf("attributes = %+v, want an empty set", response.Attributes)
	}
	if response.Signature == "" {
		t.Fatal("response has an empty signature")
	}
	if _, ok := b.Lookup("q-1"); !ok {
		t.Fatal("empty answer was not cached")
	}
}

func TestQueryIsIdempotentPerQueryID(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	mustConfirm(t, b, "alice")
	query := impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "alice",
		Confirmation: "assertion-alice",
		Attributes:   []string{"dept"},
	}
	first := mustQuery(t, b, query)
	b.SetNow(brokerNow.Add(time.Hour))
	second := mustQuery(t, b, query)
	sameResponse(t, second, first)
	if stats := b.Stats(); stats.Responses != 1 {
		t.Fatalf("responses = %d, want 1", stats.Responses)
	}
}

func TestQueryRejectsConflictingReuse(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	mustSubject(t, b, "bob", map[string][]string{"dept": {"sales"}})
	mustConfirm(t, b, "alice")
	mustConfirm(t, b, "bob")
	original := mustQuery(t, b, impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "alice",
		Confirmation: "assertion-alice",
		Attributes:   []string{"dept"},
	})
	conflict := impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "bob",
		Confirmation: "assertion-bob",
		Attributes:   []string{"dept"},
	}
	if _, err := b.Query(conflict); !errors.Is(err, impl.ErrQueryConflict) {
		t.Fatalf("conflicting reuse error = %v, want ErrQueryConflict", err)
	}
	cached, ok := b.Lookup("q-1")
	if !ok {
		t.Fatal("original response disappeared after conflict")
	}
	sameResponse(t, cached, original)
	stats := b.Stats()
	if stats.Responses != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one response and one rejection", stats)
	}
}

func TestQueryRejectsOverBudget(t *testing.T) {
	b := newBroker(2)
	if got := b.Config().MaxAttributesPerQuery; got != 2 {
		t.Fatalf("Config().MaxAttributesPerQuery = %d, want 2", got)
	}
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"a", "b", "c"})
	mustSubject(t, b, "alice", map[string][]string{"a": {"1"}, "b": {"2"}, "c": {"3"}})
	mustConfirm(t, b, "alice")
	over := impl.AttributeQuery{QueryID: "q-1", PeerID: "peer-a", SubjectID: "alice", Confirmation: "assertion-alice", Attributes: []string{"a", "b", "c"}}
	if _, err := b.Query(over); !errors.Is(err, impl.ErrQueryBudget) {
		t.Fatalf("over budget error = %v, want ErrQueryBudget", err)
	}
	if _, ok := b.Lookup("q-1"); ok {
		t.Fatal("over budget query was cached")
	}
	within := impl.AttributeQuery{QueryID: "q-2", PeerID: "peer-a", SubjectID: "alice", Confirmation: "assertion-alice", Attributes: []string{"a", "b"}}
	response := mustQuery(t, b, within)
	if len(response.Attributes) != 2 {
		t.Fatalf("attributes = %+v, want 2", response.Attributes)
	}
}

func TestQueryRejectsBadInput(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	mustConfirm(t, b, "alice")
	cases := []impl.AttributeQuery{
		{QueryID: " ", PeerID: "peer-a", SubjectID: "alice"},
		{QueryID: "q-1", PeerID: " ", SubjectID: "alice"},
		{QueryID: "q-1", PeerID: "peer-a", SubjectID: " "},
	}
	for i, query := range cases {
		if _, err := b.Query(query); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	unknownPeer := impl.AttributeQuery{QueryID: "q-2", PeerID: "peer-ghost", SubjectID: "alice"}
	if _, err := b.Query(unknownPeer); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown peer error = %v, want ErrPeerUnknown", err)
	}
	unknownSubject := impl.AttributeQuery{QueryID: "q-3", PeerID: "peer-a", SubjectID: "bob"}
	if _, err := b.Query(unknownSubject); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("unknown subject error = %v, want ErrSubjectUnknown", err)
	}
	if stats := b.Stats(); stats.Responses != 0 {
		t.Fatalf("responses = %d, want 0", stats.Responses)
	}
}

func TestConcurrentQueryProducesSingleResponse(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	mustConfirm(t, b, "alice")
	query := impl.AttributeQuery{
		QueryID:      "q-1",
		PeerID:       "peer-a",
		SubjectID:    "alice",
		Confirmation: "assertion-alice",
		Attributes:   []string{"dept"},
	}

	const workers = 32
	var wg sync.WaitGroup
	responses := make(chan impl.AttributeResponse, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response, err := b.Query(query)
			responses <- response
			errs <- err
		}()
	}
	wg.Wait()
	close(responses)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent query error = %v", err)
		}
	}
	var signature string
	var issuedAt time.Time
	count := 0
	for response := range responses {
		if response.Signature == "" {
			t.Fatal("concurrent query returned an empty signature")
		}
		if signature == "" {
			signature = response.Signature
			issuedAt = response.IssuedAt
		}
		if response.Signature != signature || !response.IssuedAt.Equal(issuedAt) {
			t.Fatalf("concurrent responses diverged: %q/%v vs %q/%v", response.Signature, response.IssuedAt, signature, issuedAt)
		}
		count++
	}
	if count != workers {
		t.Fatalf("responses = %d, want %d", count, workers)
	}
	if stats := b.Stats(); stats.Responses != 1 {
		t.Fatalf("cached responses = %d, want 1", stats.Responses)
	}
}

func TestSnapshotRestorePreservesResponses(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustPeer(t, b, "peer-b")
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustGrant(t, b, "peer-b", []string{"title"})
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}, "title": {"sre"}})
	mustSubject(t, b, "bob", map[string][]string{"dept": {"sales"}})
	mustConfirm(t, b, "alice")
	mustConfirm(t, b, "bob")
	first := mustQuery(t, b, impl.AttributeQuery{
		QueryID: "q-1", PeerID: "peer-a", SubjectID: "alice", Confirmation: "assertion-alice", Attributes: []string{"dept"},
	})
	second := mustQuery(t, b, impl.AttributeQuery{
		QueryID: "q-2", PeerID: "peer-b", SubjectID: "alice", Confirmation: "assertion-alice", Attributes: []string{"title"},
	})
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBroker(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	keptFirst, ok := restored.Lookup("q-1")
	if !ok {
		t.Fatal("first response missing after restore")
	}
	sameResponse(t, keptFirst, first)
	keptSecond, ok := restored.Lookup("q-2")
	if !ok {
		t.Fatal("second response missing after restore")
	}
	sameResponse(t, keptSecond, second)
	refreshed := mustQuery(t, restored, impl.AttributeQuery{
		QueryID: "q-1", PeerID: "peer-a", SubjectID: "alice", Confirmation: "assertion-alice", Attributes: []string{"dept"},
	})
	sameResponse(t, refreshed, first)
	next := mustQuery(t, restored, impl.AttributeQuery{
		QueryID: "q-3", PeerID: "peer-b", SubjectID: "bob", Confirmation: "assertion-bob", Attributes: []string{"title", "dept"},
	})
	if len(next.Attributes) != 0 {
		t.Fatalf("attributes for ungranted dept = %+v, want an empty set", next.Attributes)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	b := newBroker(4)
	mustPeer(t, b, "peer-a")
	mustGrant(t, b, "peer-a", []string{"dept"})
	mustSubject(t, b, "alice", map[string][]string{"dept": {"engineering"}})
	mustConfirm(t, b, "alice")
	cached := mustQuery(t, b, impl.AttributeQuery{
		QueryID: "q-1", PeerID: "peer-a", SubjectID: "alice", Confirmation: "assertion-alice", Attributes: []string{"dept"},
	})
	before := b.Stats()
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	kept, ok := b.Lookup("q-1")
	if !ok {
		t.Fatal("cached response missing after bad restore")
	}
	sameResponse(t, kept, cached)
}
