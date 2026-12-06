package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Proposal kinds accepted by the group state.
const (
	ProposalAdd    = "add"
	ProposalRemove = "remove"
)

// Errors reported while collecting proposals and applying commits.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrGroupExists      = errors.New("group already initialized")
	ErrGroupNotReady    = errors.New("group not initialized")
	ErrProposalExists   = errors.New("proposal already pending")
	ErrProposalNotFound = errors.New("proposal not found")
	ErrProposalBudget   = errors.New("proposal budget exhausted")
	ErrEpochStale       = errors.New("commit does not reference the current epoch")
	ErrCommitDuplicate  = errors.New("commit already applied")
	ErrNoProposals      = errors.New("no pending proposals")
	ErrCommitRejected   = errors.New("commit rejected")
	ErrMemberLimit      = errors.New("member limit reached")
	ErrLastMember       = errors.New("group must keep at least one member")
	ErrMemberNotFound   = errors.New("member not found")
	ErrMemberRemoved    = errors.New("member was removed")
	ErrBadSnapshot      = errors.New("malformed group snapshot")
)

// MlsConfig bounds group size and the number of pending proposals. Non-positive
// values disable the corresponding bound.
type MlsConfig struct {
	MaxMembers   int
	MaxProposals int
}

// Proposal is one pending membership change.
type Proposal struct {
	ID       string
	Kind     string
	MemberID string
}

// GroupState is a read-only view of the current epoch.
type GroupState struct {
	Epoch       int
	Members     []string
	Pending     int
	KeyMaterial string
}

// CommitResult reports the epoch and membership produced by one commit.
type CommitResult struct {
	Epoch       int
	CommitID    string
	Applied     []string
	Members     []string
	KeyMaterial string
}

// GroupStats reports epoch, roster and commit counters.
type GroupStats struct {
	Epoch   int
	Members int
	Pending int
	Commits int
}

// MlsGroupEpoch owns the epoch counter, the member roster, pending proposals
// and the key material handed to current members.
type MlsGroupEpoch struct {
	cfg MlsConfig
	mu  sync.Mutex

	initialized bool
	epoch       int
	members     map[string]struct{}
	removed     map[string]struct{}
	pending     []Proposal
	pendingIDs  map[string]struct{}
	commits     map[string]struct{}
	commitCount int
}

// NewMlsGroupEpoch builds a group that has not been initialized yet.
func NewMlsGroupEpoch(cfg MlsConfig) *MlsGroupEpoch {
	return &MlsGroupEpoch{
		cfg:        cfg,
		members:    make(map[string]struct{}),
		removed:    make(map[string]struct{}),
		pendingIDs: make(map[string]struct{}),
		commits:    make(map[string]struct{}),
	}
}

// Config returns the bounds the group was built with.
func (g *MlsGroupEpoch) Config() MlsConfig {
	return g.cfg
}

// JoinFounder initializes the group at epoch zero with one member.
func (g *MlsGroupEpoch) JoinFounder(memberID string) error {
	if strings.TrimSpace(memberID) == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.initialized {
		return ErrGroupExists
	}
	g.initialized = true
	g.epoch = 0
	g.members[memberID] = struct{}{}
	return nil
}

// ProposeAdd queues a proposal that adds one member.
func (g *MlsGroupEpoch) ProposeAdd(proposalID, memberID string) error {
	return g.propose(Proposal{ID: proposalID, Kind: ProposalAdd, MemberID: memberID})
}

// ProposeRemove queues a proposal that removes one member.
func (g *MlsGroupEpoch) ProposeRemove(proposalID, memberID string) error {
	return g.propose(Proposal{ID: proposalID, Kind: ProposalRemove, MemberID: memberID})
}

func (g *MlsGroupEpoch) propose(p Proposal) error {
	if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.MemberID) == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.initialized {
		return ErrGroupNotReady
	}
	if _, ok := g.pendingIDs[p.ID]; ok {
		return ErrProposalExists
	}
	if g.cfg.MaxProposals > 0 && len(g.pending) >= g.cfg.MaxProposals {
		return ErrProposalBudget
	}
	g.pending = append(g.pending, p)
	g.pendingIDs[p.ID] = struct{}{}
	return nil
}

// CancelProposal drops one pending proposal.
func (g *MlsGroupEpoch) CancelProposal(proposalID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.initialized {
		return ErrGroupNotReady
	}
	if _, ok := g.pendingIDs[proposalID]; !ok {
		return ErrProposalNotFound
	}
	for i, p := range g.pending {
		if p.ID == proposalID {
			g.pending = append(g.pending[:i], g.pending[i+1:]...)
			break
		}
	}
	delete(g.pendingIDs, proposalID)
	return nil
}

// Commit applies every pending proposal once, rejects stale epochs and advances
// the epoch by exactly one.
func (g *MlsGroupEpoch) Commit(epoch int, commitID string) (CommitResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.initialized {
		return CommitResult{}, ErrGroupNotReady
	}
	if epoch != g.epoch {
		return CommitResult{}, ErrEpochStale
	}
	if commitID == "" {
		return CommitResult{}, ErrInvalidRequest
	}
	if _, ok := g.commits[commitID]; ok {
		return CommitResult{}, ErrCommitDuplicate
	}
	if len(g.pending) == 0 {
		return CommitResult{}, ErrNoProposals
	}

	next := make(map[string]struct{}, len(g.members))
	for id := range g.members {
		next[id] = struct{}{}
	}
	applied := make([]string, 0, len(g.pending))
	for _, p := range g.pending {
		switch p.Kind {
		case ProposalAdd:
			if _, ok := next[p.MemberID]; ok {
				return CommitResult{}, ErrCommitRejected
			}
			next[p.MemberID] = struct{}{}
		case ProposalRemove:
			if _, ok := next[p.MemberID]; !ok {
				return CommitResult{}, ErrCommitRejected
			}
			delete(next, p.MemberID)
		default:
			return CommitResult{}, ErrCommitRejected
		}
		applied = append(applied, p.ID)
	}
	if g.cfg.MaxMembers > 0 && len(next) > g.cfg.MaxMembers {
		return CommitResult{}, ErrMemberLimit
	}
	if len(next) == 0 {
		return CommitResult{}, ErrLastMember
	}

	for _, p := range g.pending {
		if p.Kind == ProposalRemove {
			g.removed[p.MemberID] = struct{}{}
		} else if p.Kind == ProposalAdd {
			delete(g.removed, p.MemberID)
		}
	}
	g.members = next
	g.pending = nil
	g.pendingIDs = make(map[string]struct{})
	g.commits[commitID] = struct{}{}
	g.commitCount++
	g.epoch++

	roster := sortedMembers(g.members)
	return CommitResult{
		Epoch:       g.epoch,
		CommitID:    commitID,
		Applied:     applied,
		Members:     roster,
		KeyMaterial: deriveKeyMaterial(g.epoch, roster),
	}, nil
}

// State returns the current epoch, roster and key material.
func (g *MlsGroupEpoch) State() GroupState {
	g.mu.Lock()
	defer g.mu.Unlock()
	roster := sortedMembers(g.members)
	return GroupState{
		Epoch:       g.epoch,
		Members:     roster,
		Pending:     len(g.pending),
		KeyMaterial: deriveKeyMaterial(g.epoch, roster),
	}
}

// Members returns the current roster in ascending order.
func (g *MlsGroupEpoch) Members() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return sortedMembers(g.members)
}

// PendingProposals returns pending proposals in insertion order.
func (g *MlsGroupEpoch) PendingProposals() []Proposal {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]Proposal, len(g.pending))
	copy(out, g.pending)
	return out
}

// Epoch returns the current epoch number.
func (g *MlsGroupEpoch) Epoch() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.epoch
}

// KeyMaterialFor returns the key material of one current member.
func (g *MlsGroupEpoch) KeyMaterialFor(memberID string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.initialized {
		return "", ErrGroupNotReady
	}
	if _, ok := g.members[memberID]; ok {
		return deriveKeyMaterial(g.epoch, sortedMembers(g.members)), nil
	}
	if _, ok := g.removed[memberID]; ok {
		return "", ErrMemberRemoved
	}
	return "", ErrMemberNotFound
}

// Stats reports epoch, roster and commit counters.
func (g *MlsGroupEpoch) Stats() GroupStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GroupStats{
		Epoch:   g.epoch,
		Members: len(g.members),
		Pending: len(g.pending),
		Commits: g.commitCount,
	}
}

type groupSnapshot struct {
	Config      MlsConfig  `json:"config"`
	Initialized bool       `json:"initialized"`
	Epoch       int        `json:"epoch"`
	Members     []string   `json:"members"`
	Removed     []string   `json:"removed"`
	Pending     []Proposal `json:"pending"`
	Commits     []string   `json:"commits"`
	CommitCount int        `json:"commit_count"`
}

// Snapshot exports the epoch, roster, removed members, pending proposals and
// applied commit identifiers.
func (g *MlsGroupEpoch) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := groupSnapshot{
		Config:      g.cfg,
		Initialized: g.initialized,
		Epoch:       g.epoch,
		Members:     sortedMembers(g.members),
		Removed:     sortedMembers(g.removed),
		Pending:     append([]Proposal(nil), g.pending...),
		CommitCount: g.commitCount,
	}
	for id := range g.commits {
		snap.Commits = append(snap.Commits, id)
	}
	sort.Strings(snap.Commits)
	return json.Marshal(snap)
}

// Restore replaces the whole group state from a snapshot.
func (g *MlsGroupEpoch) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap groupSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Epoch < 0 || snap.CommitCount < 0 {
		return ErrBadSnapshot
	}
	if snap.Initialized && len(snap.Members) == 0 {
		return ErrBadSnapshot
	}
	members := make(map[string]struct{}, len(snap.Members))
	for _, id := range snap.Members {
		if strings.TrimSpace(id) == "" {
			return ErrBadSnapshot
		}
		if _, ok := members[id]; ok {
			return ErrBadSnapshot
		}
		members[id] = struct{}{}
	}
	removed := make(map[string]struct{}, len(snap.Removed))
	for _, id := range snap.Removed {
		if strings.TrimSpace(id) == "" {
			return ErrBadSnapshot
		}
		if _, ok := members[id]; ok {
			return ErrBadSnapshot
		}
		removed[id] = struct{}{}
	}
	pending := make([]Proposal, 0, len(snap.Pending))
	pendingIDs := make(map[string]struct{}, len(snap.Pending))
	for _, p := range snap.Pending {
		if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.MemberID) == "" {
			return ErrBadSnapshot
		}
		if p.Kind != ProposalAdd && p.Kind != ProposalRemove {
			return ErrBadSnapshot
		}
		if _, ok := pendingIDs[p.ID]; ok {
			return ErrBadSnapshot
		}
		pendingIDs[p.ID] = struct{}{}
		pending = append(pending, p)
	}
	commits := make(map[string]struct{}, len(snap.Commits))
	for _, id := range snap.Commits {
		if id == "" {
			return ErrBadSnapshot
		}
		commits[id] = struct{}{}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.initialized = snap.Initialized
	g.epoch = snap.Epoch
	g.members = members
	g.removed = removed
	g.pending = pending
	g.pendingIDs = pendingIDs
	g.commits = commits
	g.commitCount = snap.CommitCount
	return nil
}

func sortedMembers(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func deriveKeyMaterial(epoch int, members []string) string {
	h := sha256.New()
	h.Write([]byte("mls-group-epoch\x00"))
	h.Write([]byte(strings.Join(members, "\x00")))
	h.Write([]byte{0})
	var epochBuf [8]byte
	for i := 0; i < 8; i++ {
		epochBuf[i] = byte(uint64(epoch) >> (8 * i))
	}
	h.Write(epochBuf[:])
	return hex.EncodeToString(h.Sum(nil))
}
