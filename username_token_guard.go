package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering senders and while validating tokens.
// Every validation mismatch is reported as ErrTokenRejected so callers cannot
// tell which check failed.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSenderExists   = errors.New("sender already registered")
	ErrSenderUnknown  = errors.New("sender unknown")
	ErrTokenRejected  = errors.New("token rejected")
	ErrBadSnapshot    = errors.New("malformed token guard snapshot")
)

// UsernameTokenConfig bounds how far a token creation time may drift from the
// module clock. A non-positive value disables the window check.
type UsernameTokenConfig struct {
	MaxSkew time.Duration
}

// UsernameToken is one sender credential: identity, creation time, nonce and
// password digest.
type UsernameToken struct {
	SenderID  string
	CreatedAt time.Time
	Nonce     string
	Digest    string
}

// TokenDecision reports the values of an accepted validation.
type TokenDecision struct {
	SenderID  string
	Nonce     string
	CreatedAt time.Time
	Accepted  bool
}

// TokenStats reports guard occupancy and cumulative decisions.
type TokenStats struct {
	Senders        int
	ConsumedNonces int
	Accepted       int
	Rejected       int
}

// UsernameTokenGuard owns registered senders, their passwords and the per
// sender nonce consumption table.
type UsernameTokenGuard struct {
	cfg UsernameTokenConfig
	now time.Time
	mu  sync.Mutex

	senders  map[string]*senderState
	accepted int
	rejected int
}

type senderState struct {
	Password string                    `json:"password"`
	Nonces   map[string]consumedRecord `json:"nonces"`
}

type consumedRecord struct {
	CreatedAt time.Time `json:"created_at"`
}

type snapshotPayload struct {
	Format   string                    `json:"format"`
	Version  int                       `json:"version"`
	Config   UsernameTokenConfig       `json:"config"`
	Senders  map[string]senderSnapshot `json:"senders"`
	Accepted int                       `json:"accepted"`
	Rejected int                       `json:"rejected"`
}

type senderSnapshot struct {
	Password string                    `json:"password"`
	Nonces   map[string]consumedRecord `json:"nonces"`
}

const (
	snapshotFormat  = "gsb-batch64-go-safety-auth-01"
	snapshotVersion = 1
)

// NewUsernameTokenGuard builds an empty guard with the given window bound.
func NewUsernameTokenGuard(cfg UsernameTokenConfig) *UsernameTokenGuard {
	return &UsernameTokenGuard{
		cfg:     cfg,
		senders: make(map[string]*senderState),
	}
}

// Config returns the window bound the guard was built with.
func (g *UsernameTokenGuard) Config() UsernameTokenConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the module clock used for creation-time window checks.
func (g *UsernameTokenGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// RegisterSender adds one sender and its password.
func (g *UsernameTokenGuard) RegisterSender(senderID, password string) error {
	if strings.TrimSpace(senderID) == "" || strings.TrimSpace(password) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.senders[senderID]; exists {
		return ErrSenderExists
	}
	g.senders[senderID] = &senderState{
		Password: password,
		Nonces:   make(map[string]consumedRecord),
	}
	return nil
}

// UnregisterSender removes one sender together with its consumed nonces.
func (g *UsernameTokenGuard) UnregisterSender(senderID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.senders[senderID]; !exists {
		return ErrSenderUnknown
	}
	delete(g.senders, senderID)
	return nil
}

// IssueToken builds a token for a registered sender with the supplied nonce
// and creation time.
func (g *UsernameTokenGuard) IssueToken(senderID, nonce string, created time.Time) (UsernameToken, error) {
	if strings.TrimSpace(senderID) == "" || strings.TrimSpace(nonce) == "" {
		return UsernameToken{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	sender, exists := g.senders[senderID]
	if !exists {
		return UsernameToken{}, ErrSenderUnknown
	}

	return UsernameToken{
		SenderID:  senderID,
		CreatedAt: created,
		Nonce:     nonce,
		Digest:    tokenDigest(nonce, created, sender.Password),
	}, nil
}

// ValidateToken checks the creation window, the digest and the nonce
// consumption table before accepting a token.
func (g *UsernameTokenGuard) ValidateToken(token UsernameToken) (TokenDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	sender, exists := g.senders[token.SenderID]
	if !exists {
		return g.rejectLocked()
	}

	if g.cfg.MaxSkew > 0 {
		lowerBound := g.now.Add(-g.cfg.MaxSkew)
		upperBound := g.now.Add(g.cfg.MaxSkew)
		if token.CreatedAt.Before(lowerBound) || token.CreatedAt.After(upperBound) {
			return g.rejectLocked()
		}
	}

	if token.Nonce == "" {
		return g.rejectLocked()
	}

	expectedDigest := tokenDigest(token.Nonce, token.CreatedAt, sender.Password)
	if subtle.ConstantTimeCompare([]byte(token.Digest), []byte(expectedDigest)) != 1 {
		return g.rejectLocked()
	}

	if _, consumed := sender.Nonces[token.Nonce]; consumed {
		return g.rejectLocked()
	}

	sender.Nonces[token.Nonce] = consumedRecord{CreatedAt: token.CreatedAt}
	g.accepted++
	return TokenDecision{
		SenderID:  token.SenderID,
		Nonce:     token.Nonce,
		CreatedAt: token.CreatedAt,
		Accepted:  true,
	}, nil
}

// PruneNonces drops consumption records created before the cutoff and reports
// how many records were removed.
func (g *UsernameTokenGuard) PruneNonces(cutoff time.Time) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for _, sender := range g.senders {
		for nonce, record := range sender.Nonces {
			if record.CreatedAt.Before(cutoff) {
				delete(sender.Nonces, nonce)
				removed++
			}
		}
	}
	return removed
}

// Stats reports senders, consumed nonces and cumulative decisions.
func (g *UsernameTokenGuard) Stats() TokenStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	consumedNonces := 0
	for _, sender := range g.senders {
		consumedNonces += len(sender.Nonces)
	}
	return TokenStats{
		Senders:        len(g.senders),
		ConsumedNonces: consumedNonces,
		Accepted:       g.accepted,
		Rejected:       g.rejected,
	}
}

// Snapshot exports senders, consumption records, counters and window config.
func (g *UsernameTokenGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Config:   g.cfg,
		Senders:  make(map[string]senderSnapshot, len(g.senders)),
		Accepted: g.accepted,
		Rejected: g.rejected,
	}
	for senderID, sender := range g.senders {
		nonces := make(map[string]consumedRecord, len(sender.Nonces))
		for nonce, record := range sender.Nonces {
			nonces[nonce] = record
		}
		payload.Senders[senderID] = senderSnapshot{
			Password: sender.Password,
			Nonces:   nonces,
		}
	}

	return json.Marshal(payload)
}

// Restore replaces the whole guard state from a snapshot.
func (g *UsernameTokenGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Accepted < 0 || payload.Rejected < 0 {
		return ErrBadSnapshot
	}

	restoredSenders := make(map[string]*senderState, len(payload.Senders))
	for senderID, sender := range payload.Senders {
		if senderID == "" || strings.TrimSpace(sender.Password) == "" {
			return ErrBadSnapshot
		}
		nonces := make(map[string]consumedRecord, len(sender.Nonces))
		for nonce, record := range sender.Nonces {
			if nonce == "" {
				return ErrBadSnapshot
			}
			nonces[nonce] = record
		}
		restoredSenders[senderID] = &senderState{
			Password: sender.Password,
			Nonces:   nonces,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = payload.Config
	g.senders = restoredSenders
	g.accepted = payload.Accepted
	g.rejected = payload.Rejected
	return nil
}

func (g *UsernameTokenGuard) rejectLocked() (TokenDecision, error) {
	g.rejected++
	return TokenDecision{}, ErrTokenRejected
}

func tokenDigest(nonce string, created time.Time, password string) string {
	digest := sha256.New()
	writeDigestField(digest, nonce)
	writeDigestField(digest, created.UTC().Format(time.RFC3339Nano))
	writeDigestField(digest, password)
	return hex.EncodeToString(digest.Sum(nil))
}

func writeDigestField(digest io.Writer, value string) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	_, _ = digest.Write(length[:])
	_, _ = io.WriteString(digest, value)
}
