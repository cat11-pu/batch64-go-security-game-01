package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-07"
)

var webfingerNow = time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC)

const issuerRel = "http://openid.net/specs/connect/1.0/issuer"

type recordingFetcher struct {
	mu      sync.Mutex
	calls   int
	lastReq impl.FetchRequest
	resp    impl.FetchResponse
	err     error
}

func (f *recordingFetcher) Fetch(req impl.FetchRequest) (impl.FetchResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastReq = req
	return f.resp, f.err
}

func (f *recordingFetcher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func webfingerConfig() impl.IssuerLockConfig {
	return impl.IssuerLockConfig{
		AllowedHosts: []string{"registry.example", "issuer.example", "secondary.example"},
		RequiredRel:  issuerRel,
		CacheTTL:     time.Hour,
		MaxLinks:     8,
		MaxRedirects: 2,
	}
}

func newIssuerLock(f *recordingFetcher, cfg impl.IssuerLockConfig) *impl.WebfingerIssuerLock {
	l := impl.NewWebfingerIssuerLock(cfg, f)
	l.SetNow(webfingerNow)
	return l
}

func goodResponse() impl.FetchResponse {
	return impl.FetchResponse{
		Document: impl.DiscoveryDocument{
			Subject: "acct:alice@registry.example",
			Links: []impl.DiscoveryLink{
				{Rel: issuerRel, Href: "https://issuer.example/oidc"},
			},
		},
		FinalURL: "https://registry.example/.well-known/webfinger?resource=acct:alice@registry.example",
	}
}

func TestNormalizeAccountValidatesInput(t *testing.T) {
	l := newIssuerLock(&recordingFetcher{}, webfingerConfig())
	for _, bad := range []string{"", "   ", "alice", "a@b@c", "alice@", "@registry.example", "al ice@registry.example", "alice@reg istry.example", "alice@registry.example/path", "alice@registry.example:443"} {
		if _, err := l.NormalizeAccount(bad); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("NormalizeAccount(%q) error = %v, want ErrInvalidRequest", bad, err)
		}
	}
	got, err := l.NormalizeAccount("  Alice@Registry.Example.  ")
	if err != nil {
		t.Fatalf("NormalizeAccount failed: %v", err)
	}
	if got != "Alice@registry.example" {
		t.Fatalf("normalized account = %q, want Alice@registry.example", got)
	}
}

func TestNormalizeHostRejectsMalformed(t *testing.T) {
	l := newIssuerLock(&recordingFetcher{}, webfingerConfig())
	for _, bad := range []string{"", "https://registry.example", "registry.example/x", "registry.example:443", ".registry.example", "reg istry.example"} {
		if _, err := l.NormalizeHost(bad); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("NormalizeHost(%q) error = %v, want ErrInvalidRequest", bad, err)
		}
	}
	got, err := l.NormalizeHost("Registry.Example.")
	if err != nil {
		t.Fatalf("NormalizeHost failed: %v", err)
	}
	if got != "registry.example" {
		t.Fatalf("normalized host = %q, want registry.example", got)
	}
}

func TestResolveLocksSingleAllowedIssuer(t *testing.T) {
	f := &recordingFetcher{resp: goodResponse()}
	l := newIssuerLock(f, webfingerConfig())
	lock, err := l.Resolve("alice@registry.example")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if lock.Account != "alice@registry.example" || lock.Subject != "acct:alice@registry.example" {
		t.Fatalf("lock identity = %+v, want the normalized account and document subject", lock)
	}
	if lock.Issuer != "https://issuer.example/oidc" || lock.Host != "registry.example" {
		t.Fatalf("lock target = %+v, want issuer.example as the locked issuer", lock)
	}
	if !lock.LockedAt.Equal(webfingerNow) || !lock.ExpiresAt.Equal(webfingerNow.Add(time.Hour)) {
		t.Fatalf("lock times = %v/%v, want %v/%v", lock.LockedAt, lock.ExpiresAt, webfingerNow, webfingerNow.Add(time.Hour))
	}
	if f.count() != 1 {
		t.Fatalf("fetch calls = %d, want 1", f.count())
	}
	if f.lastReq.Host != "registry.example" {
		t.Fatalf("fetch host = %q, want registry.example", f.lastReq.Host)
	}
	if f.lastReq.URL == "" || f.lastReq.Account != "alice@registry.example" {
		t.Fatalf("fetch request = %+v, want a URL and the normalized account", f.lastReq)
	}
	stored, ok := l.Lookup("alice@registry.example")
	if !ok || stored.Issuer != lock.Issuer {
		t.Fatalf("Lookup = %+v/%v, want %q", stored, ok, lock.Issuer)
	}
	stats := l.Stats()
	if stats.Fetches != 1 || stats.Locks != 1 || stats.Rejects != 0 {
		t.Fatalf("stats = %+v, want one fetch, one lock and no rejection", stats)
	}
}

func TestResolveRejectsSubjectMismatch(t *testing.T) {
	resp := goodResponse()
	resp.Document.Subject = "acct:Alice@registry.example"
	f := &recordingFetcher{resp: resp}
	l := newIssuerLock(f, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrSubjectMismatch) {
		t.Fatalf("subject mismatch error = %v, want ErrSubjectMismatch", err)
	}
	if _, ok := l.Lookup("alice@registry.example"); ok {
		t.Fatal("rejected document still produced a lock")
	}
}

func TestResolveRejectsNoMatchingRelation(t *testing.T) {
	resp := goodResponse()
	resp.Document.Links = []impl.DiscoveryLink{{Rel: "https://other.example/rel", Href: "https://issuer.example/oidc"}}
	l := newIssuerLock(&recordingFetcher{resp: resp}, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrNoIssuer) {
		t.Fatalf("missing relation error = %v, want ErrNoIssuer", err)
	}
	if _, ok := l.Lookup("alice@registry.example"); ok {
		t.Fatal("document without the required relation produced a lock")
	}
}

func TestResolveFiltersLinksOutsideAllowlist(t *testing.T) {
	resp := goodResponse()
	resp.Document.Links = []impl.DiscoveryLink{
		{Rel: issuerRel, Href: "https://evil.example/oidc"},
		{Rel: issuerRel, Href: "http://issuer.example/oidc"},
		{Rel: "https://other.example/rel", Href: "https://issuer.example/oidc"},
	}
	l := newIssuerLock(&recordingFetcher{resp: resp}, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrNoIssuer) {
		t.Fatalf("filtered link error = %v, want ErrNoIssuer", err)
	}
	if got := l.Stats().Rejects; got != 1 {
		t.Fatalf("rejection count = %d, want 1", got)
	}
}

func TestResolveRejectsRedirectEscape(t *testing.T) {
	cfg := webfingerConfig()

	escaped := goodResponse()
	escaped.Redirects = []string{"https://registry.example/step", "https://evil.example/final"}
	f := &recordingFetcher{resp: escaped}
	l := newIssuerLock(f, cfg)
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrRedirectEscaped) {
		t.Fatalf("redirect escape error = %v, want ErrRedirectEscaped", err)
	}

	budget := goodResponse()
	budget.Redirects = []string{"https://registry.example/one", "https://issuer.example/two"}
	cfg.MaxRedirects = 1
	l = newIssuerLock(&recordingFetcher{resp: budget}, cfg)
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrRedirectEscaped) {
		t.Fatalf("redirect budget error = %v, want ErrRedirectEscaped", err)
	}

	final := goodResponse()
	final.FinalURL = "https://evil.example/.well-known/webfinger"
	l = newIssuerLock(&recordingFetcher{resp: final}, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrRedirectEscaped) {
		t.Fatalf("final host error = %v, want ErrRedirectEscaped", err)
	}
	if _, ok := l.Lookup("alice@registry.example"); ok {
		t.Fatal("escaped redirect still produced a lock")
	}
}

func TestResolveRejectsLinkBudget(t *testing.T) {
	cfg := webfingerConfig()
	cfg.MaxLinks = 2
	resp := goodResponse()
	resp.Document.Links = []impl.DiscoveryLink{
		{Rel: issuerRel, Href: "https://issuer.example/a"},
		{Rel: issuerRel, Href: "https://issuer.example/b"},
		{Rel: issuerRel, Href: "https://issuer.example/c"},
	}
	l := newIssuerLock(&recordingFetcher{resp: resp}, cfg)
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrLinkBudget) {
		t.Fatalf("link budget error = %v, want ErrLinkBudget", err)
	}
	if got := l.Stats().Fetches; got != 1 {
		t.Fatalf("fetch count = %d, want 1", got)
	}
}

func TestResolveRejectsBadInputBeforeFetch(t *testing.T) {
	f := &recordingFetcher{resp: goodResponse()}
	l := newIssuerLock(f, webfingerConfig())
	if _, err := l.Resolve(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.Resolve("alice@evil.example"); !errors.Is(err, impl.ErrHostNotAllowed) {
		t.Fatalf("unlisted host error = %v, want ErrHostNotAllowed", err)
	}
	if got := f.count(); got != 0 {
		t.Fatalf("fetch calls = %d, want 0", got)
	}
	if got := l.Stats().Rejects; got != 2 {
		t.Fatalf("rejection count = %d, want 2", got)
	}
}

func TestResolveFailsClosedOnFetchError(t *testing.T) {
	f := &recordingFetcher{err: errors.New("registry unavailable")}
	l := newIssuerLock(f, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrFetchFailed) {
		t.Fatalf("fetch error = %v, want ErrFetchFailed", err)
	}
	if _, ok := l.Lookup("alice@registry.example"); ok {
		t.Fatal("failed fetch produced a lock")
	}
	if _, err := l.Resolve("alice@registry.example"); !errors.Is(err, impl.ErrFetchFailed) {
		t.Fatalf("second fetch error = %v, want ErrFetchFailed", err)
	}
	if got := f.count(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2 without negative caching", got)
	}
}

func TestResolveCachesRepeatedLookup(t *testing.T) {
	f := &recordingFetcher{resp: goodResponse()}
	l := newIssuerLock(f, webfingerConfig())
	first, err := l.Resolve("alice@registry.example")
	if err != nil {
		t.Fatalf("first resolve failed: %v", err)
	}
	second, err := l.Resolve("alice@registry.example")
	if err != nil {
		t.Fatalf("second resolve failed: %v", err)
	}
	if f.count() != 1 {
		t.Fatalf("fetch calls = %d, want 1 cache hit", f.count())
	}
	if first.Issuer != second.Issuer || !first.ExpiresAt.Equal(second.ExpiresAt) {
		t.Fatalf("cached lock = %+v, want %+v", second, first)
	}
	stats := l.Stats()
	if stats.Fetches != 1 || stats.CacheHits != 1 || stats.Locks != 1 {
		t.Fatalf("stats = %+v, want one fetch, one cache hit and one lock", stats)
	}
}

func TestInvalidateForcesRefetch(t *testing.T) {
	f := &recordingFetcher{resp: goodResponse()}
	l := newIssuerLock(f, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	if err := l.Invalidate("alice@registry.example"); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	if _, ok := l.Lookup("alice@registry.example"); ok {
		t.Fatal("invalidated account still reports a lock")
	}
	if _, err := l.Resolve("alice@registry.example"); err != nil {
		t.Fatalf("resolve after invalidate failed: %v", err)
	}
	if got := f.count(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2", got)
	}
	if err := l.Invalidate("alice@registry.example"); !errors.Is(err, impl.ErrCacheMiss) {
		t.Fatalf("invalidating a locked account error = %v, want ErrCacheMiss", err)
	}
}

func TestConcurrentResolveFetchesOnce(t *testing.T) {
	f := &recordingFetcher{resp: goodResponse()}
	l := newIssuerLock(f, webfingerConfig())

	const workers = 16
	var wg sync.WaitGroup
	issuers := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lock, err := l.Resolve("alice@registry.example")
			issuers <- lock.Issuer
			errs <- err
		}()
	}
	wg.Wait()
	close(issuers)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent resolve error = %v, want nil", err)
		}
	}
	for issuer := range issuers {
		if issuer != "https://issuer.example/oidc" {
			t.Fatalf("concurrent issuer = %q, want https://issuer.example/oidc", issuer)
		}
	}
	if got := f.count(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesLocks(t *testing.T) {
	f := &recordingFetcher{resp: goodResponse()}
	l := newIssuerLock(f, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restoredFetcher := &recordingFetcher{resp: goodResponse()}
	restored := newIssuerLock(restoredFetcher, webfingerConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	lock, ok := restored.Lookup("alice@registry.example")
	if !ok || lock.Issuer != "https://issuer.example/oidc" {
		t.Fatalf("restored lookup = %+v/%v, want the locked issuer", lock, ok)
	}
	if restored.Stats() != l.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), l.Stats())
	}
	if _, err := restored.Resolve("alice@registry.example"); err != nil {
		t.Fatalf("resolve after restore failed: %v", err)
	}
	if got := restoredFetcher.count(); got != 0 {
		t.Fatalf("fetch calls after restore = %d, want 0 cache hit", got)
	}
}

func TestRestoreRejectsMalformedState(t *testing.T) {
	f := &recordingFetcher{resp: goodResponse()}
	l := newIssuerLock(f, webfingerConfig())
	if _, err := l.Resolve("alice@registry.example"); err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	before := l.Stats()
	if err := l.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("malformed restore error = %v, want ErrBadState", err)
	}
	if err := l.Restore(nil); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("nil restore error = %v, want ErrBadState", err)
	}
	if _, ok := l.Lookup("alice@registry.example"); !ok {
		t.Fatal("malformed restore dropped the existing lock")
	}
	if l.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", l.Stats(), before)
	}
}
