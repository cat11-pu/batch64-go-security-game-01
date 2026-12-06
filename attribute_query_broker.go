package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering peers and subjects and while answering
// attribute queries.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrPeerExists          = errors.New("peer already registered")
	ErrPeerUnknown         = errors.New("peer unknown")
	ErrSubjectExists       = errors.New("subject already registered")
	ErrSubjectUnknown      = errors.New("subject unknown")
	ErrSubjectNotConfirmed = errors.New("subject not confirmed")
	ErrQueryBudget         = errors.New("attribute query over budget")
	ErrQueryConflict       = errors.New("query id reused with another request")
	ErrBadSnapshot         = errors.New("malformed attribute query snapshot")
)

// BrokerConfig bounds how many attribute names one query may request. A
// non-positive value means no bound.
type BrokerConfig struct {
	MaxAttributesPerQuery int
}

// AttributeValue is one attribute of an answer with its values in their
// original order.
type AttributeValue struct {
	Name   string
	Values []string
}

// AttributeQuery is one request for a subject's attributes.
type AttributeQuery struct {
	QueryID      string
	PeerID       string
	SubjectID    string
	Confirmation string
	Attributes   []string
}

// AttributeResponse is one signed answer. Repeating the same query id returns
// the same signature and issuance time.
type AttributeResponse struct {
	QueryID    string
	PeerID     string
	SubjectID  string
	Attributes []AttributeValue
	Signature  string
	IssuedAt   time.Time
}

// BrokerStats reports broker occupancy and cumulative answers.
type BrokerStats struct {
	Peers     int
	Subjects  int
	Confirmed int
	Responses int
	Rejected  int
}

// AttributeQueryBroker owns peers, their attribute grants, subjects and the
// cached responses keyed by query id.
type AttributeQueryBroker struct {
	cfg BrokerConfig
	now time.Time
	mu  sync.Mutex
}

// NewAttributeQueryBroker builds an empty broker with the given query bound.
func NewAttributeQueryBroker(cfg BrokerConfig) *AttributeQueryBroker {
	return &AttributeQueryBroker{cfg: cfg}
}

// Config returns the query bound the broker was built with.
func (b *AttributeQueryBroker) Config() BrokerConfig {
	return b.cfg
}

// SetNow moves the module clock used for response issuance records.
func (b *AttributeQueryBroker) SetNow(now time.Time) {
	b.now = now
}

// RegisterPeer adds one trusted requester.
func (b *AttributeQueryBroker) RegisterPeer(peerID string) error {
	return errNotImplemented
}

// GrantAttributes allows one peer to read the listed attribute names.
func (b *AttributeQueryBroker) GrantAttributes(peerID string, attributes []string) error {
	return errNotImplemented
}

// RegisterSubject adds one subject and its attribute values.
func (b *AttributeQueryBroker) RegisterSubject(subjectID string, attributes map[string][]string) error {
	return errNotImplemented
}

// ConfirmSubject records a valid subject confirmation assertion.
func (b *AttributeQueryBroker) ConfirmSubject(subjectID, assertion string) error {
	return errNotImplemented
}

// Query answers one attribute query, reusing a cached answer for a repeated
// query id.
func (b *AttributeQueryBroker) Query(query AttributeQuery) (AttributeResponse, error) {
	return AttributeResponse{}, errNotImplemented
}

// Lookup returns a cached answer by query id.
func (b *AttributeQueryBroker) Lookup(queryID string) (AttributeResponse, bool) {
	return AttributeResponse{}, false
}

// Stats reports peers, subjects, confirmations and cumulative answers.
func (b *AttributeQueryBroker) Stats() BrokerStats {
	return BrokerStats{}
}

// Snapshot exports peers, grants, subjects, confirmations and cached answers.
func (b *AttributeQueryBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole broker state from a snapshot.
func (b *AttributeQueryBroker) Restore(data []byte) error {
	return errNotImplemented
}
