package task

import (
	"errors"
	"math/bits"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-net-06"
)

var challengeNow = time.Date(2026, 10, 8, 9, 15, 0, 0, time.UTC)

func newChallenge(maxPending, mismatchBudget int) *impl.QueryCaseChallenge {
	c := impl.NewQueryCaseChallenge(impl.ChallengeConfig{
		Seed:           20261008,
		MaxPending:     maxPending,
		MismatchBudget: mismatchBudget,
	})
	c.SetNow(challengeNow)
	return c
}

func mustBuild(t *testing.T, c *impl.QueryCaseChallenge, serverID, name string) impl.QueryChallenge {
	t.Helper()
	q, err := c.BuildQuery(serverID, name)
	if err != nil {
		t.Fatalf("BuildQuery(%q, %q) failed: %v", serverID, name, err)
	}
	return q
}

func flipFirstLetter(name string) string {
	buf := []byte(name)
	for i := 0; i < len(buf); i++ {
		switch {
		case buf[i] >= 'a' && buf[i] <= 'z':
			buf[i] = buf[i] - 'a' + 'A'
			return string(buf)
		case buf[i] >= 'A' && buf[i] <= 'Z':
			buf[i] = buf[i] - 'A' + 'a'
			return string(buf)
		}
	}
	return name
}

func TestBuildQueryValidatesInput(t *testing.T) {
	c := newChallenge(8, 2)
	if _, err := c.BuildQuery(" ", "example.test"); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank server error = %v, want ErrInvalidQuery", err)
	}
	if _, err := c.BuildQuery("192.0.2.1", "   "); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank name error = %v, want ErrInvalidQuery", err)
	}
	if _, err := c.BuildQuery("192.0.2.1", strings.Repeat("a", 65)); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("overlong name error = %v, want ErrInvalidQuery", err)
	}
	stats := c.Stats()
	if stats.Pending != 0 || stats.MasksIssued != 0 {
		t.Fatalf("stats after rejected builds = %+v, want an empty set", stats)
	}
}

func TestBuildQueryRandomizesCaseAndKeepsName(t *testing.T) {
	c := newChallenge(8, 2)
	const name = "Auth.Example.Test"
	q := mustBuild(t, c, "192.0.2.1", name)
	if q.QueryID == "" {
		t.Fatal("BuildQuery returned an empty query identifier")
	}
	if q.ServerID != "192.0.2.1" || q.OriginalName != name {
		t.Fatalf("query identity = %+v, want the original name and server", q)
	}
	if len(q.RandomizedName) != len(name) || !strings.EqualFold(q.RandomizedName, name) {
		t.Fatalf("randomized name = %q, want %q with only letter case changed", q.RandomizedName, name)
	}
	if q.RandomizedName == name {
		t.Fatalf("randomized name %q did not change any letter case", q.RandomizedName)
	}
	if q.Letters != 15 {
		t.Fatalf("letters = %d, want 15", q.Letters)
	}
	if got := bits.OnesCount64(q.Mask); got != q.Letters {
		t.Fatalf("mask bits = %d, want %d", got, q.Letters)
	}
	if q.Weak {
		t.Fatal("a fresh query against a strong server was marked weak")
	}
	if !q.CreatedAt.Equal(challengeNow) {
		t.Fatalf("created at = %v, want %v", q.CreatedAt, challengeNow)
	}
}

func TestBuildQueryNeverReusesMask(t *testing.T) {
	c := newChallenge(8, 2)
	const name = "Ptr.Record.Test"
	first := mustBuild(t, c, "192.0.2.1", name)
	second := mustBuild(t, c, "192.0.2.1", name)
	if first.QueryID == second.QueryID {
		t.Fatalf("two queries shared identifier %q", first.QueryID)
	}
	if first.Mask == second.Mask {
		t.Fatalf("two queries shared mask %b", first.Mask)
	}
	if first.RandomizedName == second.RandomizedName {
		t.Fatalf("two queries shared randomized name %q", first.RandomizedName)
	}
	if stats := c.Stats(); stats.Pending != 2 || stats.MasksIssued != 2 {
		t.Fatalf("stats = %+v, want two pending queries and two masks", stats)
	}
}

func TestPendingTracksOutstandingQuery(t *testing.T) {
	c := newChallenge(8, 2)
	q := mustBuild(t, c, "192.0.2.1", "Auth.Example.Test")
	stored, ok := c.Pending(q.QueryID)
	if !ok || stored.RandomizedName != q.RandomizedName || stored.Mask != q.Mask {
		t.Fatalf("Pending = %+v/%v, want %+v", stored, ok, q)
	}
	if _, ok := c.Pending("q-missing"); ok {
		t.Fatal("Pending reported an unknown query identifier")
	}
	if _, err := c.VerifyReply(impl.Reply{
		QueryID:      q.QueryID,
		ServerID:     q.ServerID,
		QuestionName: q.RandomizedName,
	}); err != nil {
		t.Fatalf("VerifyReply failed: %v", err)
	}
	if _, ok := c.Pending(q.QueryID); ok {
		t.Fatal("an accepted query is still reported as pending")
	}
}

func TestVerifyReplyAcceptsExactEcho(t *testing.T) {
	c := newChallenge(8, 2)
	q := mustBuild(t, c, "192.0.2.1", "Auth.Example.Test")
	verdict, err := c.VerifyReply(impl.Reply{
		QueryID:      q.QueryID,
		ServerID:     q.ServerID,
		QuestionName: q.RandomizedName,
		ReplyCode:    0,
	})
	if err != nil {
		t.Fatalf("VerifyReply failed: %v", err)
	}
	if !verdict.Accepted || verdict.QueryID != q.QueryID || verdict.Reason == "" {
		t.Fatalf("verdict = %+v, want an accepted verdict with a reason", verdict)
	}
	stats := c.Stats()
	if stats.Accepted != 1 || stats.Dropped != 0 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one accepted query and none pending", stats)
	}
	state, ok := c.WeakState("192.0.2.1")
	if !ok || state.Accepted != 1 || state.Dropped != 0 {
		t.Fatalf("server state = %+v/%v, want one accepted answer", state, ok)
	}
}

func TestVerifyReplyDropsCaseFoldedEcho(t *testing.T) {
	c := newChallenge(8, 2)
	q := mustBuild(t, c, "192.0.2.1", "Auth.Example.Test")
	verdict, err := c.VerifyReply(impl.Reply{
		QueryID:      q.QueryID,
		ServerID:     q.ServerID,
		QuestionName: flipFirstLetter(q.RandomizedName),
	})
	if err != nil {
		t.Fatalf("VerifyReply failed: %v", err)
	}
	if verdict.Accepted {
		t.Fatalf("verdict = %+v, want the case-folded answer dropped", verdict)
	}
	if verdict.Reason == "" {
		t.Fatal("dropped verdict carried no reason")
	}
	stats := c.Stats()
	if stats.Accepted != 0 || stats.Dropped != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one dropped query", stats)
	}
	state, ok := c.WeakState("192.0.2.1")
	if !ok || state.Dropped != 1 || state.Accepted != 0 {
		t.Fatalf("server state = %+v/%v, want one dropped answer", state, ok)
	}
}

func TestVerifyReplyRejectsUnknownQuery(t *testing.T) {
	c := newChallenge(8, 2)
	if _, err := c.VerifyReply(impl.Reply{QueryID: "q-missing", ServerID: "192.0.2.1", QuestionName: "a.test"}); !errors.Is(err, impl.ErrUnknownQuery) {
		t.Fatalf("unknown query error = %v, want ErrUnknownQuery", err)
	}
	if _, err := c.VerifyReply(impl.Reply{}); !errors.Is(err, impl.ErrUnknownQuery) {
		t.Fatalf("empty query error = %v, want ErrUnknownQuery", err)
	}
	if stats := c.Stats(); stats.Accepted != 0 || stats.Dropped != 0 {
		t.Fatalf("stats after unknown replies = %+v, want no movement", stats)
	}
}

func TestVerifyReplyDropsServerMismatch(t *testing.T) {
	c := newChallenge(8, 2)
	q := mustBuild(t, c, "192.0.2.1", "Auth.Example.Test")
	verdict, err := c.VerifyReply(impl.Reply{
		QueryID:      q.QueryID,
		ServerID:     "198.51.100.7",
		QuestionName: q.RandomizedName,
	})
	if err != nil {
		t.Fatalf("VerifyReply failed: %v", err)
	}
	if verdict.Accepted {
		t.Fatalf("verdict = %+v, want an answer from another server dropped", verdict)
	}
	if stats := c.Stats(); stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want one dropped answer", stats)
	}
}

func TestPendingBudgetCapsOutstandingQueries(t *testing.T) {
	c := newChallenge(2, 2)
	first := mustBuild(t, c, "192.0.2.1", "Auth.Example.Test")
	second := mustBuild(t, c, "192.0.2.1", "Mail.Example.Test")
	if _, err := c.BuildQuery("192.0.2.1", "Ptr.Example.Test"); !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("third build error = %v, want ErrPendingBudget", err)
	}
	if stats := c.Stats(); stats.Pending != 2 {
		t.Fatalf("stats at the pending bound = %+v, want two pending queries", stats)
	}
	if _, err := c.VerifyReply(impl.Reply{QueryID: first.QueryID, ServerID: first.ServerID, QuestionName: first.RandomizedName}); err != nil {
		t.Fatalf("VerifyReply failed: %v", err)
	}
	if _, err := c.BuildQuery("192.0.2.1", "Ptr.Example.Test"); err != nil {
		t.Fatalf("build after freeing budget failed: %v", err)
	}
	if stats := c.Stats(); stats.Pending != 2 || stats.Accepted != 1 {
		t.Fatalf("stats after refill = %+v, want two pending and one accepted", stats)
	}
	if second.QueryID == "" {
		t.Fatal("second query identifier is empty")
	}
}

func TestMarkWeakStopsRandomization(t *testing.T) {
	c := newChallenge(8, 2)
	const name = "Auth.Example.Test"
	if err := c.MarkWeak("192.0.2.53", "name echo collapsed"); err != nil {
		t.Fatalf("MarkWeak failed: %v", err)
	}
	q := mustBuild(t, c, "192.0.2.53", name)
	if !q.Weak {
		t.Fatalf("query = %+v, want the weak marker", q)
	}
	if q.Mask != 0 || q.RandomizedName != name {
		t.Fatalf("weak query = %+v, want the original name and an empty mask", q)
	}
	state, ok := c.WeakState("192.0.2.53")
	if !ok || !state.Weakened || state.WeakReason != "name echo collapsed" {
		t.Fatalf("weak state = %+v/%v, want the recorded reason", state, ok)
	}
	if stats := c.Stats(); stats.WeakServers != 1 {
		t.Fatalf("stats = %+v, want one weak server", stats)
	}
}

func TestMarkWeakIsIdempotent(t *testing.T) {
	c := newChallenge(8, 2)
	if err := c.MarkWeak("192.0.2.53", "first reason"); err != nil {
		t.Fatalf("first MarkWeak failed: %v", err)
	}
	if err := c.MarkWeak("192.0.2.53", "second reason"); err != nil {
		t.Fatalf("repeated MarkWeak failed: %v", err)
	}
	state, ok := c.WeakState("192.0.2.53")
	if !ok || !state.Weakened || state.WeakReason != "first reason" {
		t.Fatalf("weak state after repeat = %+v/%v, want the first reason kept", state, ok)
	}
	if stats := c.Stats(); stats.WeakServers != 1 {
		t.Fatalf("stats = %+v, want one weak server", stats)
	}
}

func TestMasksAreDeterministicAcrossInstances(t *testing.T) {
	cfg := impl.ChallengeConfig{Seed: 424242, MaxPending: 8, MismatchBudget: 2}
	left := impl.NewQueryCaseChallenge(cfg)
	right := impl.NewQueryCaseChallenge(cfg)
	left.SetNow(challengeNow)
	right.SetNow(challengeNow)
	for _, name := range []string{"Auth.Example.Test", "Ptr.Record.Test", "Mail.Example.Test"} {
		a := mustBuild(t, left, "192.0.2.1", name)
		b := mustBuild(t, right, "192.0.2.1", name)
		if a.QueryID != b.QueryID || a.Mask != b.Mask || a.RandomizedName != b.RandomizedName {
			t.Fatalf("same seed and order diverged for %q: %+v vs %+v", name, a, b)
		}
	}
}

func TestSnapshotRestorePreservesChallenges(t *testing.T) {
	c := newChallenge(8, 2)
	accepted := mustBuild(t, c, "192.0.2.1", "Auth.Example.Test")
	if _, err := c.VerifyReply(impl.Reply{QueryID: accepted.QueryID, ServerID: accepted.ServerID, QuestionName: accepted.RandomizedName}); err != nil {
		t.Fatalf("VerifyReply failed: %v", err)
	}
	pending := mustBuild(t, c, "192.0.2.2", "Mail.Example.Test")
	if err := c.MarkWeak("192.0.2.53", "name echo collapsed"); err != nil {
		t.Fatalf("MarkWeak failed: %v", err)
	}
	wantStats := c.Stats()
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewQueryCaseChallenge(impl.ChallengeConfig{Seed: 9, MaxPending: 1, MismatchBudget: 9})
	restored.SetNow(challengeNow.Add(3 * time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != c.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), c.Config())
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("restored stats = %+v, want %+v", got, wantStats)
	}
	if _, ok := restored.Pending(accepted.QueryID); ok {
		t.Fatal("a decided query came back as pending after restore")
	}
	stored, ok := restored.Pending(pending.QueryID)
	if !ok || stored.RandomizedName != pending.RandomizedName || stored.Mask != pending.Mask {
		t.Fatalf("restored pending query = %+v/%v, want %+v", stored, ok, pending)
	}
	verdict, err := restored.VerifyReply(impl.Reply{QueryID: pending.QueryID, ServerID: pending.ServerID, QuestionName: pending.RandomizedName})
	if err != nil || !verdict.Accepted {
		t.Fatalf("verify after restore = %+v/%v, want an accepted verdict", verdict, err)
	}
	state, ok := restored.WeakState("192.0.2.53")
	if !ok || !state.Weakened {
		t.Fatalf("restored weak state = %+v/%v, want the marker kept", state, ok)
	}
	weakQuery, err := restored.BuildQuery("192.0.2.53", "Ptr.Record.Test")
	if err != nil {
		t.Fatalf("build on restored weak server failed: %v", err)
	}
	if weakQuery.Mask != 0 || weakQuery.RandomizedName != "Ptr.Record.Test" {
		t.Fatalf("weak query after restore = %+v, want no randomization", weakQuery)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	c := newChallenge(8, 2)
	q := mustBuild(t, c, "192.0.2.1", "Auth.Example.Test")
	before := c.Stats()
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	stored, ok := c.Pending(q.QueryID)
	if !ok || stored.RandomizedName != q.RandomizedName {
		t.Fatalf("pending query after bad restore = %+v/%v, want %+v", stored, ok, q)
	}
}

func TestConcurrentBuildQueryKeepsMasksUnique(t *testing.T) {
	c := newChallenge(64, 2)
	const workers = 32
	var wg sync.WaitGroup
	queries := make(chan impl.QueryChallenge, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q, err := c.BuildQuery("192.0.2.1", "Load.Example.Test")
			if err != nil {
				errs <- err
				return
			}
			queries <- q
		}()
	}
	wg.Wait()
	close(errs)
	close(queries)
	for err := range errs {
		t.Fatalf("concurrent build error = %v, want nil", err)
	}
	ids := make(map[string]bool, workers)
	masks := make(map[uint64]bool, workers)
	for q := range queries {
		if ids[q.QueryID] {
			t.Fatalf("duplicate query identifier %q", q.QueryID)
		}
		if masks[q.Mask] {
			t.Fatalf("duplicate mask %b", q.Mask)
		}
		ids[q.QueryID] = true
		masks[q.Mask] = true
	}
	if len(ids) != workers {
		t.Fatalf("built queries = %d, want %d", len(ids), workers)
	}
	if stats := c.Stats(); stats.Pending != workers || stats.MasksIssued != workers {
		t.Fatalf("stats after concurrent builds = %+v, want %d masks", stats, workers)
	}
}
