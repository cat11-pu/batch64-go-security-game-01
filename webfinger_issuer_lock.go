package task

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
)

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
	allowed map[string]struct{}
	cache   map[string]IssuerLock
	revoked map[string]struct{}
	flights map[string]*resolveFlight
	stats   WebfingerStats
}

type resolveFlight struct {
	done chan struct{}
	lock IssuerLock
	err  error
}

type snapshotFormat struct {
	Version int                   `json:"version"`
	Locks   map[string]IssuerLock `json:"locks"`
	Revoked map[string]struct{}   `json:"revoked"`
	Stats   WebfingerStats        `json:"stats"`
}

// NewWebfingerIssuerLock builds an empty lock table around the given fetcher.
func NewWebfingerIssuerLock(cfg IssuerLockConfig, fetcher Fetcher) *WebfingerIssuerLock {
	w := &WebfingerIssuerLock{
		cfg:     cfg,
		fetcher: fetcher,
		allowed: make(map[string]struct{}),
		cache:   make(map[string]IssuerLock),
		revoked: make(map[string]struct{}),
		flights: make(map[string]*resolveFlight),
	}
	for _, host := range cfg.AllowedHosts {
		normalized, err := w.NormalizeHost(host)
		if err != nil {
			continue
		}
		w.allowed[normalized] = struct{}{}
	}
	return w
}

// Config returns the configuration the module was built with.
func (w *WebfingerIssuerLock) Config() IssuerLockConfig {
	return w.cfg
}

// SetNow moves the module clock used for cache expiry.
func (w *WebfingerIssuerLock) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
}

// NormalizeHost lowercases a host, drops the trailing dot and folds full-width
// characters to their half-width form.
func (w *WebfingerIssuerLock) NormalizeHost(host string) (string, error) {
	host = foldFullWidth(host)
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	if !validHost(host) {
		return "", ErrInvalidRequest
	}
	return host, nil
}

// NormalizeAccount normalises the host part of an account and keeps the local
// part untouched.
func (w *WebfingerIssuerLock) NormalizeAccount(account string) (string, error) {
	account = strings.TrimSpace(account)
	if account == "" || strings.Count(account, "@") != 1 {
		return "", ErrInvalidRequest
	}
	local, host, ok := strings.Cut(account, "@")
	if !ok || local == "" || host == "" || hasWhitespace(local) || hasWhitespace(host) {
		return "", ErrInvalidRequest
	}
	normalizedHost, err := w.NormalizeHost(host)
	if err != nil {
		return "", err
	}
	return local + "@" + normalizedHost, nil
}

// HostAllowed reports whether the normalised host appears on the allowlist.
func (w *WebfingerIssuerLock) HostAllowed(host string) bool {
	normalized, err := w.NormalizeHost(host)
	if err != nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.allowed[normalized]
	return ok
}

// Resolve fetches the discovery document for one account, filters its links
// and locks the single remaining issuer.
func (w *WebfingerIssuerLock) Resolve(account string) (IssuerLock, error) {
	normalized, err := w.NormalizeAccount(account)
	if err != nil {
		w.countReject()
		return IssuerLock{}, err
	}

	w.mu.Lock()
	if lock, ok := w.cache[normalized]; ok && !w.now.After(lock.ExpiresAt) {
		w.stats.CacheHits++
		w.mu.Unlock()
		return lock, nil
	} else if ok {
		delete(w.cache, normalized)
	}
	if flight, ok := w.flights[normalized]; ok {
		w.mu.Unlock()
		<-flight.done
		return flight.lock, flight.err
	}
	flight := &resolveFlight{done: make(chan struct{})}
	w.flights[normalized] = flight
	w.mu.Unlock()

	lock, resolveErr := w.resolveDocument(normalized)

	w.mu.Lock()
	delete(w.flights, normalized)
	if resolveErr == nil {
		w.cache[normalized] = lock
		w.stats.Locks++
	} else {
		w.stats.Rejects++
	}
	flight.lock = lock
	flight.err = resolveErr
	close(flight.done)
	w.mu.Unlock()

	return lock, resolveErr
}

// Lookup returns the unexpired lock of one account.
func (w *WebfingerIssuerLock) Lookup(account string) (IssuerLock, bool) {
	normalized, err := w.NormalizeAccount(account)
	if err != nil {
		return IssuerLock{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	lock, ok := w.cache[normalized]
	if !ok {
		return IssuerLock{}, false
	}
	if w.now.After(lock.ExpiresAt) {
		delete(w.cache, normalized)
		return IssuerLock{}, false
	}
	return lock, true
}

// Invalidate drops the cached lock of one account.
func (w *WebfingerIssuerLock) Invalidate(account string) error {
	normalized, err := w.NormalizeAccount(account)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.revoked[normalized]; ok {
		return ErrCacheMiss
	}
	if _, ok := w.cache[normalized]; !ok {
		return ErrCacheMiss
	}
	delete(w.cache, normalized)
	w.revoked[normalized] = struct{}{}
	return nil
}

// Stats reports fetches, cache hits, rejections and locks.
func (w *WebfingerIssuerLock) Stats() WebfingerStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}

// Snapshot serialises the cache, locks and counters.
func (w *WebfingerIssuerLock) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	locks := make(map[string]IssuerLock, len(w.cache))
	for key, lock := range w.cache {
		locks[key] = lock
	}
	revoked := make(map[string]struct{}, len(w.revoked))
	for key := range w.revoked {
		revoked[key] = struct{}{}
	}
	return json.Marshal(snapshotFormat{Version: 1, Locks: locks, Revoked: revoked, Stats: w.stats})
}

// Restore replaces the cache, locks and counters from a snapshot.
func (w *WebfingerIssuerLock) Restore(data []byte) error {
	var state snapshotFormat
	if len(data) == 0 {
		return ErrBadState
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadState
	}
	if state.Version != 1 || state.Locks == nil || state.Revoked == nil {
		return ErrBadState
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cache = state.Locks
	w.revoked = state.Revoked
	w.stats = state.Stats
	return nil
}

func (w *WebfingerIssuerLock) resolveDocument(account string) (IssuerLock, error) {
	_, host, _ := strings.Cut(account, "@")

	w.mu.Lock()
	_, allowed := w.allowed[host]
	w.mu.Unlock()
	if !allowed {
		return IssuerLock{}, ErrHostNotAllowed
	}

	req := FetchRequest{
		Host:    host,
		Account: account,
		URL:     "https://" + host + "/.well-known/webfinger?resource=" + url.QueryEscape("acct:"+account),
	}

	w.mu.Lock()
	w.stats.Fetches++
	w.mu.Unlock()
	resp, err := w.fetcher.Fetch(req)
	if err != nil {
		return IssuerLock{}, ErrFetchFailed
	}

	if err := w.validateRedirects(resp); err != nil {
		return IssuerLock{}, err
	}

	document := resp.Document
	if w.cfg.MaxLinks > 0 && len(document.Links) > w.cfg.MaxLinks {
		return IssuerLock{}, ErrLinkBudget
	}

	expectedSubject := "acct:" + account
	if document.Subject != expectedSubject {
		return IssuerLock{}, ErrSubjectMismatch
	}

	matches := make([]DiscoveryLink, 0, len(document.Links))
	for _, link := range document.Links {
		if link.Rel != w.cfg.RequiredRel {
			continue
		}
		target, parseErr := url.Parse(link.Href)
		if parseErr != nil || target.Scheme != "https" || !w.HostAllowed(target.Hostname()) {
			continue
		}
		matches = append(matches, link)
	}

	if len(matches) == 0 {
		return IssuerLock{}, ErrNoIssuer
	}
	if len(matches) > 1 {
		return IssuerLock{}, ErrMultipleIssuers
	}

	now := w.currentTime()
	return IssuerLock{
		Account:   account,
		Subject:   document.Subject,
		Issuer:    matches[0].Href,
		Host:      host,
		LockedAt:  now,
		ExpiresAt: now.Add(w.cfg.CacheTTL),
	}, nil
}

func (w *WebfingerIssuerLock) validateRedirects(resp FetchResponse) error {
	if len(resp.Redirects) > w.cfg.MaxRedirects {
		return ErrRedirectEscaped
	}
	for _, hop := range resp.Redirects {
		if err := w.checkURLHost(hop); err != nil {
			return err
		}
	}
	if resp.FinalURL != "" {
		if err := w.checkURLHost(resp.FinalURL); err != nil {
			return err
		}
	}
	return nil
}

func (w *WebfingerIssuerLock) checkURLHost(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || !w.HostAllowed(parsed.Hostname()) {
		return ErrRedirectEscaped
	}
	return nil
}

func (w *WebfingerIssuerLock) currentTime() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *WebfingerIssuerLock) countReject() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stats.Rejects++
}

func hasWhitespace(value string) bool {
	for _, r := range value {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' {
			return true
		}
	}
	return false
}

func validHost(host string) bool {
	if host == "" {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return false
		}
		for _, r := range label {
			switch {
			case r >= 'a' && r <= 'z':
			case r >= '0' && r <= '9':
			case r == '-':
			default:
				return false
			}
		}
	}
	return true
}

func foldFullWidth(value string) string {
	var builder strings.Builder
	builder.Grow(len(value))
	for _, r := range value {
		switch {
		case r == '\u3000':
			builder.WriteRune(' ')
		case r >= '\uFF01' && r <= '\uFF5E':
			builder.WriteRune(r - 0xFEE0)
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}
