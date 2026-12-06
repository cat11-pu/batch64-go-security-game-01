package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
}

// NewMlsGroupEpoch builds a group that has not been initialized yet.
func NewMlsGroupEpoch(cfg MlsConfig) *MlsGroupEpoch {
	return &MlsGroupEpoch{cfg: cfg}
}

// Config returns the bounds the group was built with.
func (g *MlsGroupEpoch) Config() MlsConfig {
	return g.cfg
}

// JoinFounder initializes the group at epoch zero with one member.
func (g *MlsGroupEpoch) JoinFounder(memberID string) error {
	return errNotImplemented
}

// ProposeAdd queues a proposal that adds one member.
func (g *MlsGroupEpoch) ProposeAdd(proposalID, memberID string) error {
	return errNotImplemented
}

// ProposeRemove queues a proposal that removes one member.
func (g *MlsGroupEpoch) ProposeRemove(proposalID, memberID string) error {
	return errNotImplemented
}

// CancelProposal drops one pending proposal.
func (g *MlsGroupEpoch) CancelProposal(proposalID string) error {
	return errNotImplemented
}

// Commit applies every pending proposal once, rejects stale epochs and advances
// the epoch by exactly one.
func (g *MlsGroupEpoch) Commit(epoch int, commitID string) (CommitResult, error) {
	return CommitResult{}, errNotImplemented
}

// State returns the current epoch, roster and key material.
func (g *MlsGroupEpoch) State() GroupState {
	return GroupState{}
}

// Members returns the current roster in ascending order.
func (g *MlsGroupEpoch) Members() []string {
	return nil
}

// PendingProposals returns pending proposals in insertion order.
func (g *MlsGroupEpoch) PendingProposals() []Proposal {
	return nil
}

// Epoch returns the current epoch number.
func (g *MlsGroupEpoch) Epoch() int {
	return 0
}

// KeyMaterialFor returns the key material of one current member.
func (g *MlsGroupEpoch) KeyMaterialFor(memberID string) (string, error) {
	return "", errNotImplemented
}

// Stats reports epoch, roster and commit counters.
func (g *MlsGroupEpoch) Stats() GroupStats {
	return GroupStats{}
}

// Snapshot exports the epoch, roster, removed members, pending proposals and
// applied commit identifiers.
func (g *MlsGroupEpoch) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole group state from a snapshot.
func (g *MlsGroupEpoch) Restore(data []byte) error {
	return errNotImplemented
}
