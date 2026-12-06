package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while maintaining the public key trust graph.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrKeyExists         = errors.New("key already registered")
	ErrKeyNotFound       = errors.New("key not found")
	ErrAnchorNotFound    = errors.New("key is not a trust anchor")
	ErrSignatureNotFound = errors.New("signature not found")
	ErrSignatureRevoked  = errors.New("signature already revoked")
	ErrSignatureBudget   = errors.New("signature budget exhausted")
	ErrBadSnapshot       = errors.New("malformed trust graph snapshot")
)

// TrustConfig bounds how far trust may travel and how many active signatures
// one key may issue. Non-positive values disable the corresponding bound.
type TrustConfig struct {
	MaxDepth             int
	MaxSignaturesPerNode int
}

// KeyInfo describes one registered public key.
type KeyInfo struct {
	KeyID     string
	ExpiresAt time.Time
	Anchor    bool
}

// SignatureEdge is one directed certification from a signer to a target.
type SignatureEdge struct {
	SignerKeyID string
	TargetKeyID string
	Revoked     bool
}

// TrustResult reports whether a key is trusted and the path that established
// trust. Depth counts edges from the anchor; an anchor itself has depth zero.
type TrustResult struct {
	KeyID  string
	Valid  bool
	Depth  int
	Path   []string
	Reason string
}

// TrustGraphStats reports the current occupancy of the graph.
type TrustGraphStats struct {
	Keys              int
	Anchors           int
	ActiveSignatures  int
	RevokedSignatures int
	ValidKeys         int
}

const (
	snapshotFormat  = "gsb/batch64-go-safety-auth-16/openpgp-trust-graph"
	snapshotVersion = 1
)

// edgePair is the unique identity of a directed certification edge.
type edgePair struct {
	signerKeyID string
	targetKeyID string
}

// trustPath holds the shortest route to one key together with its depth.
type trustPath struct {
	depth int
	path  []string
}

// snapshotFile is the on-disk/on-wire representation of the whole graph.
type snapshotFile struct {
	Format  string         `json:"format"`
	Version int            `json:"version"`
	Keys    []snapshotKey  `json:"keys"`
	Edges   []snapshotEdge `json:"edges"`
}

type snapshotKey struct {
	KeyID     string    `json:"key_id"`
	ExpiresAt time.Time `json:"expires_at"`
	Anchor    bool      `json:"anchor"`
}

type snapshotEdge struct {
	SignerKeyID string `json:"signer_key_id"`
	TargetKeyID string `json:"target_key_id"`
	Revoked     bool   `json:"revoked"`
}

// OpenpgpTrustGraph owns registered keys, trust anchors and the directed
// signature edges between them. Every state mutation and every trust
// computation runs under mu so that evaluations never observe a half-written
// edge and revoke/evaluate pairs are serialized atomically.
type OpenpgpTrustGraph struct {
	cfg TrustConfig
	now time.Time
	mu  sync.Mutex

	keys  map[string]*KeyInfo
	edges map[edgePair]*SignatureEdge
}

// NewOpenpgpTrustGraph builds an empty graph with the given bounds.
func NewOpenpgpTrustGraph(cfg TrustConfig) *OpenpgpTrustGraph {
	return &OpenpgpTrustGraph{
		cfg:   cfg,
		now:   time.Now(),
		keys:  make(map[string]*KeyInfo),
		edges: make(map[edgePair]*SignatureEdge),
	}
}

// Config returns the bounds the graph was built with.
func (g *OpenpgpTrustGraph) Config() TrustConfig {
	return g.cfg
}

// SetNow moves the module clock used for key expiry checks.
func (g *OpenpgpTrustGraph) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

func hasIdentifier(id string) bool {
	return strings.TrimSpace(id) != ""
}

// AddKey registers one public key with its expiry instant. The expiry must be
// strictly after the current module clock.
func (g *OpenpgpTrustGraph) AddKey(keyID string, expiresAt time.Time) error {
	if !hasIdentifier(keyID) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if !expiresAt.After(g.now) {
		return ErrInvalidRequest
	}
	if _, exists := g.keys[keyID]; exists {
		return ErrKeyExists
	}

	g.keys[keyID] = &KeyInfo{KeyID: keyID, ExpiresAt: expiresAt}
	return nil
}

// AddTrustAnchor marks a registered key as a trust anchor. Repeating the call
// for the same key is accepted.
func (g *OpenpgpTrustGraph) AddTrustAnchor(keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	info, ok := g.keys[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	info.Anchor = true
	return nil
}

// RemoveTrustAnchor drops a trust anchor. The key itself stays registered.
// Removing an unknown key or a key that is not an anchor fails with
// ErrAnchorNotFound.
func (g *OpenpgpTrustGraph) RemoveTrustAnchor(keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	info, ok := g.keys[keyID]
	if !ok || !info.Anchor {
		return ErrAnchorNotFound
	}
	info.Anchor = false
	return nil
}

// AddSignature records one directed certification from signer to target. The
// same directed pair is stored once; repeating it is accepted without
// increasing any counter.
func (g *OpenpgpTrustGraph) AddSignature(signerKeyID, targetKeyID string) error {
	if !hasIdentifier(signerKeyID) || !hasIdentifier(targetKeyID) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.keys[signerKeyID]; !ok {
		return ErrKeyNotFound
	}
	if _, ok := g.keys[targetKeyID]; !ok {
		return ErrKeyNotFound
	}

	pair := edgePair{signerKeyID: signerKeyID, targetKeyID: targetKeyID}
	if _, exists := g.edges[pair]; exists {
		return nil
	}

	if g.cfg.MaxSignaturesPerNode > 0 {
		activeOutgoing := 0
		for edgeKey, edge := range g.edges {
			if edgeKey.signerKeyID == signerKeyID && !edge.Revoked {
				activeOutgoing++
			}
		}
		if activeOutgoing >= g.cfg.MaxSignaturesPerNode {
			return ErrSignatureBudget
		}
	}

	g.edges[pair] = &SignatureEdge{
		SignerKeyID: signerKeyID,
		TargetKeyID: targetKeyID,
	}
	return nil
}

// RevokeSignature immediately stops the certification from propagating trust.
// The edge record is retained so its revocation remains observable and can
// be persisted in snapshots.
func (g *OpenpgpTrustGraph) RevokeSignature(signerKeyID, targetKeyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.keys[signerKeyID]; !ok {
		return ErrKeyNotFound
	}
	if _, ok := g.keys[targetKeyID]; !ok {
		return ErrKeyNotFound
	}

	pair := edgePair{signerKeyID: signerKeyID, targetKeyID: targetKeyID}
	edge, ok := g.edges[pair]
	if !ok {
		return ErrSignatureNotFound
	}
	if edge.Revoked {
		return ErrSignatureRevoked
	}

	edge.Revoked = true
	return nil
}

// SignaturesOf returns the outgoing signature edges of one key, including
// revoked records with their Revoked flag set. The result is ordered by
// target identifier for stable output.
func (g *OpenpgpTrustGraph) SignaturesOf(keyID string) []SignatureEdge {
	g.mu.Lock()
	defer g.mu.Unlock()

	edges := make([]SignatureEdge, 0)
	for _, edge := range g.edges {
		if edge.SignerKeyID == keyID {
			edges = append(edges, *edge)
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		return edges[i].TargetKeyID < edges[j].TargetKeyID
	})
	return edges
}

// pathLess performs lexicographic comparison of two identifier paths.
func pathLess(a, b []string) bool {
	limit := len(a)
	if len(b) < limit {
		limit = len(b)
	}
	for i := 0; i < limit; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// computeTrustLocked propagates trust layer by layer from every live trust
// anchor along active, unexpired-signer edges. For every reachable key it
// keeps the shortest path and, among equal-depth paths, the lexicographically
// smallest one. Distance marks make cycles terminate and each key is expanded
// at most once. The caller must hold g.mu.
func (g *OpenpgpTrustGraph) computeTrustLocked() map[string]trustPath {
	now := g.now

	live := func(keyID string) bool {
		info, ok := g.keys[keyID]
		return ok && info.ExpiresAt.After(now)
	}

	outgoing := make(map[string][]string)
	for pair, edge := range g.edges {
		if edge.Revoked {
			continue
		}
		signer, ok := g.keys[pair.signerKeyID]
		if !ok || !signer.ExpiresAt.After(now) {
			continue
		}
		outgoing[pair.signerKeyID] = append(outgoing[pair.signerKeyID], pair.targetKeyID)
	}
	for signer := range outgoing {
		sort.Strings(outgoing[signer])
	}

	best := make(map[string]trustPath)
	distance := make(map[string]int)
	current := make([]string, 0)
	for keyID, info := range g.keys {
		if info.Anchor && info.ExpiresAt.After(now) {
			if _, seen := distance[keyID]; !seen {
				distance[keyID] = 0
				best[keyID] = trustPath{depth: 0, path: []string{keyID}}
				current = append(current, keyID)
			}
		}
	}
	sort.Strings(current)

	// depth is the edge depth of the current layer. When MaxDepth is
	// non-positive the loop never runs, so only live anchors are trusted.
	for depth := 0; depth < g.cfg.MaxDepth && len(current) > 0; depth++ {
		candidates := make(map[string][]string)
		for _, signer := range current {
			prefix := best[signer].path
			for _, target := range outgoing[signer] {
				if _, seen := distance[target]; seen {
					continue
				}
				if !live(target) {
					continue
				}

				candidate := make([]string, 0, len(prefix)+1)
				candidate = append(candidate, prefix...)
				candidate = append(candidate, target)
				if existing, ok := candidates[target]; !ok || pathLess(candidate, existing) {
					candidates[target] = candidate
				}
			}
		}

		nextCurrent := make([]string, 0, len(candidates))
		for target, candidatePath := range candidates {
			if _, seen := distance[target]; seen {
				continue
			}
			distance[target] = depth + 1
			best[target] = trustPath{depth: depth + 1, path: candidatePath}
			nextCurrent = append(nextCurrent, target)
		}
		sort.Strings(nextCurrent)
		current = nextCurrent
	}

	return best
}

// Evaluate walks the graph from the registered trust anchors and reports
// whether the key is reachable, unexpired and within the depth bound.
func (g *OpenpgpTrustGraph) Evaluate(keyID string) (TrustResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	info, registered := g.keys[keyID]
	if !registered {
		return TrustResult{}, ErrKeyNotFound
	}

	paths := g.computeTrustLocked()
	if route, ok := paths[keyID]; ok {
		return TrustResult{
			KeyID:  keyID,
			Valid:  true,
			Depth:  route.depth,
			Path:   append([]string(nil), route.path...),
			Reason: "",
		}, nil
	}

	reason := "no trust path from a valid trust anchor within the depth bound"
	if !info.ExpiresAt.After(g.now) {
		reason = "key expired"
	}
	return TrustResult{KeyID: keyID, Valid: false, Depth: 0, Path: nil, Reason: reason}, nil
}

// ValidKeys returns the trusted key identifiers in ascending order.
func (g *OpenpgpTrustGraph) ValidKeys() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	paths := g.computeTrustLocked()
	valid := make([]string, 0, len(paths))
	for keyID := range paths {
		valid = append(valid, keyID)
	}
	sort.Strings(valid)
	return valid
}

// Stats reports keys, anchors, signature counters and trusted keys.
func (g *OpenpgpTrustGraph) Stats() TrustGraphStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := TrustGraphStats{Keys: len(g.keys)}
	for _, info := range g.keys {
		if info.Anchor {
			stats.Anchors++
		}
	}
	for _, edge := range g.edges {
		if edge.Revoked {
			stats.RevokedSignatures++
		} else {
			stats.ActiveSignatures++
		}
	}
	stats.ValidKeys = len(g.computeTrustLocked())
	return stats
}

// Snapshot exports keys, anchors, expiry instants and every signature edge,
// including revoked ones. The payload is self-describing and deterministic.
func (g *OpenpgpTrustGraph) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotFile{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Keys:    make([]snapshotKey, 0, len(g.keys)),
		Edges:   make([]snapshotEdge, 0, len(g.edges)),
	}
	for _, info := range g.keys {
		snap.Keys = append(snap.Keys, snapshotKey{
			KeyID:     info.KeyID,
			ExpiresAt: info.ExpiresAt,
			Anchor:    info.Anchor,
		})
	}
	sort.Slice(snap.Keys, func(i, j int) bool {
		return snap.Keys[i].KeyID < snap.Keys[j].KeyID
	})

	for _, edge := range g.edges {
		snap.Edges = append(snap.Edges, snapshotEdge{
			SignerKeyID: edge.SignerKeyID,
			TargetKeyID: edge.TargetKeyID,
			Revoked:     edge.Revoked,
		})
	}
	sort.Slice(snap.Edges, func(i, j int) bool {
		if snap.Edges[i].SignerKeyID != snap.Edges[j].SignerKeyID {
			return snap.Edges[i].SignerKeyID < snap.Edges[j].SignerKeyID
		}
		return snap.Edges[i].TargetKeyID < snap.Edges[j].TargetKeyID
	})

	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole graph state from a snapshot. Empty or
// unrecognizable payloads are rejected with ErrBadSnapshot and leave the
// current graph untouched.
func (g *OpenpgpTrustGraph) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	keys := make(map[string]*KeyInfo, len(snap.Keys))
	for _, key := range snap.Keys {
		if !hasIdentifier(key.KeyID) {
			return ErrBadSnapshot
		}
		if _, duplicate := keys[key.KeyID]; duplicate {
			return ErrBadSnapshot
		}
		keys[key.KeyID] = &KeyInfo{
			KeyID:     key.KeyID,
			ExpiresAt: key.ExpiresAt,
			Anchor:    key.Anchor,
		}
	}

	edges := make(map[edgePair]*SignatureEdge, len(snap.Edges))
	for _, edge := range snap.Edges {
		if !hasIdentifier(edge.SignerKeyID) || !hasIdentifier(edge.TargetKeyID) {
			return ErrBadSnapshot
		}
		if _, ok := keys[edge.SignerKeyID]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := keys[edge.TargetKeyID]; !ok {
			return ErrBadSnapshot
		}
		pair := edgePair{signerKeyID: edge.SignerKeyID, targetKeyID: edge.TargetKeyID}
		if _, duplicate := edges[pair]; duplicate {
			return ErrBadSnapshot
		}
		edges[pair] = &SignatureEdge{
			SignerKeyID: edge.SignerKeyID,
			TargetKeyID: edge.TargetKeyID,
			Revoked:     edge.Revoked,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.keys = keys
	g.edges = edges
	return nil
}
