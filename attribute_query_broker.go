package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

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

type peerState struct {
	grants map[string]struct{}
}

type subjectState struct {
	attributes map[string][]string
	confirmed  bool
	assertion  string
}

type cachedAnswer struct {
	peerID     string
	subjectID  string
	attributes []string
	response   AttributeResponse
}

// AttributeQueryBroker owns peers, their attribute grants, subjects and the
// cached responses keyed by query id.
type AttributeQueryBroker struct {
	cfg BrokerConfig
	now time.Time

	mu        sync.Mutex
	peers     map[string]*peerState
	subjects  map[string]*subjectState
	responses map[string]*cachedAnswer
	rejected  int
}

// NewAttributeQueryBroker builds an empty broker with the given query bound.
func NewAttributeQueryBroker(cfg BrokerConfig) *AttributeQueryBroker {
	return &AttributeQueryBroker{
		cfg:       cfg,
		now:       time.Now(),
		peers:     make(map[string]*peerState),
		subjects:  make(map[string]*subjectState),
		responses: make(map[string]*cachedAnswer),
	}
}

// Config returns the query bound the broker was built with.
func (b *AttributeQueryBroker) Config() BrokerConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the module clock used for response issuance records.
func (b *AttributeQueryBroker) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// RegisterPeer adds one trusted requester.
func (b *AttributeQueryBroker) RegisterPeer(peerID string) error {
	if strings.TrimSpace(peerID) == "" {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()
	if _, ok := b.peers[peerID]; ok {
		return ErrPeerExists
	}
	b.peers[peerID] = &peerState{grants: make(map[string]struct{})}
	return nil
}

// GrantAttributes allows one peer to read the listed attribute names.
func (b *AttributeQueryBroker) GrantAttributes(peerID string, attributes []string) error {
	if strings.TrimSpace(peerID) == "" {
		return ErrInvalidRequest
	}
	for _, attribute := range attributes {
		if strings.TrimSpace(attribute) == "" {
			return ErrInvalidRequest
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()
	peer, ok := b.peers[peerID]
	if !ok {
		return ErrPeerUnknown
	}
	for _, attribute := range attributes {
		peer.grants[attribute] = struct{}{}
	}
	return nil
}

// RegisterSubject adds one subject and its attribute values.
func (b *AttributeQueryBroker) RegisterSubject(subjectID string, attributes map[string][]string) error {
	if strings.TrimSpace(subjectID) == "" {
		return ErrInvalidRequest
	}

	copied := make(map[string][]string, len(attributes))
	for name, values := range attributes {
		copied[name] = cloneStrings(values)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()
	if _, ok := b.subjects[subjectID]; ok {
		return ErrSubjectExists
	}
	b.subjects[subjectID] = &subjectState{attributes: copied}
	return nil
}

// ConfirmSubject records a valid subject confirmation assertion.
func (b *AttributeQueryBroker) ConfirmSubject(subjectID, assertion string) error {
	if strings.TrimSpace(subjectID) == "" || strings.TrimSpace(assertion) == "" {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()
	subject, ok := b.subjects[subjectID]
	if !ok {
		return ErrSubjectUnknown
	}
	if !subject.confirmed {
		subject.confirmed = true
		subject.assertion = assertion
	}
	return nil
}

// Query answers one attribute query, reusing a cached answer for a repeated
// query id.
func (b *AttributeQueryBroker) Query(query AttributeQuery) (AttributeResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()

	if strings.TrimSpace(query.QueryID) == "" ||
		strings.TrimSpace(query.PeerID) == "" ||
		strings.TrimSpace(query.SubjectID) == "" {
		b.rejected++
		return AttributeResponse{}, ErrInvalidRequest
	}

	if b.cfg.MaxAttributesPerQuery > 0 && len(query.Attributes) > b.cfg.MaxAttributesPerQuery {
		b.rejected++
		return AttributeResponse{}, ErrQueryBudget
	}

	peer, ok := b.peers[query.PeerID]
	if !ok {
		b.rejected++
		return AttributeResponse{}, ErrPeerUnknown
	}
	subject, ok := b.subjects[query.SubjectID]
	if !ok {
		b.rejected++
		return AttributeResponse{}, ErrSubjectUnknown
	}
	if !subject.confirmed {
		b.rejected++
		return AttributeResponse{}, ErrSubjectNotConfirmed
	}

	if cached, ok := b.responses[query.QueryID]; ok {
		if !cached.matches(query) {
			b.rejected++
			return AttributeResponse{}, ErrQueryConflict
		}
		return cloneResponse(cached.response), nil
	}

	answers := make([]AttributeValue, 0, len(query.Attributes))
	for _, name := range query.Attributes {
		if _, granted := peer.grants[name]; !granted {
			continue
		}
		values, held := subject.attributes[name]
		if !held {
			continue
		}
		answers = append(answers, AttributeValue{Name: name, Values: cloneStrings(values)})
	}

	response := AttributeResponse{
		QueryID:    query.QueryID,
		PeerID:     query.PeerID,
		SubjectID:  query.SubjectID,
		Attributes: answers,
		Signature:  signResponse(query.QueryID, query.PeerID, query.SubjectID, answers),
		IssuedAt:   b.now,
	}
	b.responses[query.QueryID] = &cachedAnswer{
		peerID:     query.PeerID,
		subjectID:  query.SubjectID,
		attributes: cloneStrings(query.Attributes),
		response:   cloneResponse(response),
	}
	return cloneResponse(response), nil
}

// Lookup returns a cached answer by query id.
func (b *AttributeQueryBroker) Lookup(queryID string) (AttributeResponse, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()
	cached, ok := b.responses[queryID]
	if !ok {
		return AttributeResponse{}, false
	}
	return cloneResponse(cached.response), true
}

// Stats reports peers, subjects, confirmations and cumulative answers.
func (b *AttributeQueryBroker) Stats() BrokerStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()

	stats := BrokerStats{
		Peers:     len(b.peers),
		Subjects:  len(b.subjects),
		Responses: len(b.responses),
		Rejected:  b.rejected,
	}
	for _, subject := range b.subjects {
		if subject.confirmed {
			stats.Confirmed++
		}
	}
	return stats
}

const snapshotMagic = "attribute-query-broker-snapshot-v1\n"

type snapshotSubject struct {
	Attributes map[string][]string `json:"attributes"`
	Confirmed  bool                `json:"confirmed"`
	Assertion  string              `json:"assertion,omitempty"`
}

type snapshotResponse struct {
	PeerID              string            `json:"peer_id"`
	SubjectID           string            `json:"subject_id"`
	RequestedAttributes []string          `json:"requested_attributes"`
	Response            AttributeResponse `json:"response"`
}

type snapshotState struct {
	Version   int                         `json:"version"`
	Config    BrokerConfig                `json:"config"`
	Now       time.Time                   `json:"now"`
	Peers     []string                    `json:"peers"`
	Grants    map[string][]string         `json:"grants"`
	Subjects  map[string]snapshotSubject  `json:"subjects"`
	Responses map[string]snapshotResponse `json:"responses"`
	Rejected  int                         `json:"rejected"`
}

// Snapshot exports peers, grants, subjects, confirmations and cached answers.
func (b *AttributeQueryBroker) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()

	state := snapshotState{
		Version:   1,
		Config:    b.cfg,
		Now:       b.now,
		Peers:     make([]string, 0, len(b.peers)),
		Grants:    make(map[string][]string, len(b.peers)),
		Subjects:  make(map[string]snapshotSubject, len(b.subjects)),
		Responses: make(map[string]snapshotResponse, len(b.responses)),
		Rejected:  b.rejected,
	}
	for peerID, peer := range b.peers {
		state.Peers = append(state.Peers, peerID)
		grants := make([]string, 0, len(peer.grants))
		for attribute := range peer.grants {
			grants = append(grants, attribute)
		}
		sort.Strings(grants)
		state.Grants[peerID] = grants
	}
	sort.Strings(state.Peers)
	for subjectID, subject := range b.subjects {
		state.Subjects[subjectID] = snapshotSubject{
			Attributes: cloneStringMap(subject.attributes),
			Confirmed:  subject.confirmed,
			Assertion:  subject.assertion,
		}
	}
	for queryID, cached := range b.responses {
		state.Responses[queryID] = snapshotResponse{
			PeerID:              cached.peerID,
			SubjectID:           cached.subjectID,
			RequestedAttributes: cloneStrings(cached.attributes),
			Response:            cloneResponse(cached.response),
		}
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return append([]byte(snapshotMagic), payload...), nil
}

// Restore replaces the whole broker state from a snapshot.
func (b *AttributeQueryBroker) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}
	payload := data[len(snapshotMagic):]
	if len(payload) == 0 {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(payload, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Version != 1 {
		return ErrBadSnapshot
	}

	peers := make(map[string]*peerState, len(state.Peers))
	for _, peerID := range state.Peers {
		if strings.TrimSpace(peerID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := peers[peerID]; ok {
			return ErrBadSnapshot
		}
		peers[peerID] = &peerState{grants: make(map[string]struct{})}
	}
	for peerID, attributes := range state.Grants {
		peer, ok := peers[peerID]
		if !ok {
			return ErrBadSnapshot
		}
		for _, attribute := range attributes {
			if strings.TrimSpace(attribute) == "" {
				return ErrBadSnapshot
			}
			peer.grants[attribute] = struct{}{}
		}
	}

	subjects := make(map[string]*subjectState, len(state.Subjects))
	for subjectID, subject := range state.Subjects {
		if strings.TrimSpace(subjectID) == "" {
			return ErrBadSnapshot
		}
		subjects[subjectID] = &subjectState{
			attributes: cloneStringMap(subject.Attributes),
			confirmed:  subject.Confirmed,
			assertion:  subject.Assertion,
		}
	}

	responses := make(map[string]*cachedAnswer, len(state.Responses))
	for queryID, cached := range state.Responses {
		if strings.TrimSpace(queryID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := peers[cached.PeerID]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := subjects[cached.SubjectID]; !ok {
			return ErrBadSnapshot
		}
		if cached.Response.QueryID != queryID ||
			cached.Response.PeerID != cached.PeerID ||
			cached.Response.SubjectID != cached.SubjectID {
			return ErrBadSnapshot
		}
		responses[queryID] = &cachedAnswer{
			peerID:     cached.PeerID,
			subjectID:  cached.SubjectID,
			attributes: cloneStrings(cached.RequestedAttributes),
			response:   cloneResponse(cached.Response),
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = state.Config
	b.now = state.Now
	b.peers = peers
	b.subjects = subjects
	b.responses = responses
	b.rejected = state.Rejected
	return nil
}

func (b *AttributeQueryBroker) initLocked() {
	if b.peers == nil {
		b.peers = make(map[string]*peerState)
	}
	if b.subjects == nil {
		b.subjects = make(map[string]*subjectState)
	}
	if b.responses == nil {
		b.responses = make(map[string]*cachedAnswer)
	}
}

func (c *cachedAnswer) matches(query AttributeQuery) bool {
	return c.peerID == query.PeerID &&
		c.subjectID == query.SubjectID &&
		equalStrings(c.attributes, query.Attributes)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	copied := make([]string, len(values))
	copy(copied, values)
	return copied
}

func cloneStringMap(values map[string][]string) map[string][]string {
	if values == nil {
		return nil
	}
	copied := make(map[string][]string, len(values))
	for name, entries := range values {
		copied[name] = cloneStrings(entries)
	}
	return copied
}

func cloneResponse(response AttributeResponse) AttributeResponse {
	copied := response
	if response.Attributes != nil {
		copied.Attributes = make([]AttributeValue, len(response.Attributes))
		for i, attribute := range response.Attributes {
			copied.Attributes[i] = AttributeValue{
				Name:   attribute.Name,
				Values: cloneStrings(attribute.Values),
			}
		}
	}
	return copied
}

func signResponse(queryID, peerID, subjectID string, attributes []AttributeValue) string {
	hash := sha256.New()
	writeString(hash, "attribute-query-response-v1")
	writeString(hash, queryID)
	writeString(hash, peerID)
	writeString(hash, subjectID)
	writeUint64(hash, uint64(len(attributes)))
	for _, attribute := range attributes {
		writeString(hash, attribute.Name)
		writeUint64(hash, uint64(len(attribute.Values)))
		for _, value := range attribute.Values {
			writeString(hash, value)
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func writeString(writer io.Writer, value string) {
	writeUint64(writer, uint64(len(value)))
	_, _ = writer.Write([]byte(value))
}

func writeUint64(writer io.Writer, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	_, _ = writer.Write(encoded[:])
}
