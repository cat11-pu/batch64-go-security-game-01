package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while normalising accounts, fetching discovery documents
// and locking the single issuer of a subject.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrHostNotAllowed  = errors.New("host is not on the allowlist")
	ErrRedirectEscaped = errors.New("redirect leaves the allowlisted hosts")
	ErrSubjectMismatch = errors.New("document subject does not match the query")
	ErrNoIssuer        = errors.New("no issuer link survived filtering")
	ErrMultipleIssuers = errors.New("more than one issuer link survived filtering")
	ErrLinkBudget      = errors.New("discovery link budget exhausted")
	ErrFetchFailed     = errors.New("discovery document could not be fetched")
	ErrCacheMiss       = errors.New("no cached issuer lock")
	ErrBadState        = errors.New("malformed issuer lock state")
)

// DiscoveryLink is one link of a discovery document.
type DiscoveryLink struct {
	Rel  string
	Href string
}

// DiscoveryDocument is the document returned by the registry host.
type DiscoveryDocument struct {
	Subject string
	Links   []DiscoveryLink
}

// FetchRequest is handed to the fetcher. URL is built by the module and Host
// is the already normalised registry host.
type FetchRequest struct {
	Host    string
	Account string
	URL     string
}

// FetchResponse carries the document, the redirect chain and the final URL.
type FetchResponse struct {
	Document  DiscoveryDocument
	Redirects []string
	FinalURL  string
}

// Fetcher retrieves one discovery document. It performs no filtering.
type Fetcher interface {
	Fetch(req FetchRequest) (FetchResponse, error)
}

// FetchFunc adapts a plain function to the Fetcher interface.
type FetchFunc func(req FetchRequest) (FetchResponse, error)

// Fetch calls the wrapped function.
func (f FetchFunc) Fetch(req FetchRequest) (FetchResponse, error) {
	return f(req)
}

// IssuerLockConfig carries the allowlist, the required link relation, the
// cache lifetime and the two budgets.
type IssuerLockConfig struct {
	AllowedHosts []string
	RequiredRel  string
	CacheTTL     time.Duration
	MaxLinks     int
	MaxRedirects int
}

// IssuerLock is the single issuer locked for one normalised account.
type IssuerLock struct {
	Account   string
	Subject   string
	Issuer    string
	Host      string
	LockedAt  time.Time
	ExpiresAt time.Time
}

// WebfingerStats reports fetches, cache hits, rejections and locks.
type WebfingerStats struct {
	Fetches   int
	CacheHits int
	Rejects   int
	Locks     int
}

// WebfingerIssuerLock owns the discovery cache and the issuer locks.
type WebfingerIssuerLock struct {
	cfg     IssuerLockConfig
	fetcher Fetcher
	now     time.Time
	mu      sync.Mutex
}

// NewWebfingerIssuerLock builds an empty lock table around the given fetcher.
func NewWebfingerIssuerLock(cfg IssuerLockConfig, fetcher Fetcher) *WebfingerIssuerLock {
	return &WebfingerIssuerLock{cfg: cfg, fetcher: fetcher}
}

// Config returns the configuration the module was built with.
func (w *WebfingerIssuerLock) Config() IssuerLockConfig {
	return w.cfg
}

// SetNow moves the module clock used for cache expiry.
func (w *WebfingerIssuerLock) SetNow(now time.Time) {
	w.now = now
}

// NormalizeHost lowercases a host, drops the trailing dot and folds full-width
// characters to their half-width form.
func (w *WebfingerIssuerLock) NormalizeHost(host string) (string, error) {
	return "", errNotImplemented
}

// NormalizeAccount normalises the host part of an account and keeps the local
// part untouched.
func (w *WebfingerIssuerLock) NormalizeAccount(account string) (string, error) {
	return "", errNotImplemented
}

// HostAllowed reports whether the normalised host appears on the allowlist.
func (w *WebfingerIssuerLock) HostAllowed(host string) bool {
	return false
}

// Resolve fetches the discovery document for one account, filters its links
// and locks the single remaining issuer.
func (w *WebfingerIssuerLock) Resolve(account string) (IssuerLock, error) {
	return IssuerLock{}, errNotImplemented
}

// Lookup returns the unexpired lock of one account.
func (w *WebfingerIssuerLock) Lookup(account string) (IssuerLock, bool) {
	return IssuerLock{}, false
}

// Invalidate drops the cached lock of one account.
func (w *WebfingerIssuerLock) Invalidate(account string) error {
	return errNotImplemented
}

// Stats reports fetches, cache hits, rejections and locks.
func (w *WebfingerIssuerLock) Stats() WebfingerStats {
	return WebfingerStats{}
}

// Snapshot serialises the cache, locks and counters.
func (w *WebfingerIssuerLock) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the cache, locks and counters from a snapshot.
func (w *WebfingerIssuerLock) Restore(data []byte) error {
	return errNotImplemented
}
