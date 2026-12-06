package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while resolving an authentication domain, recording transit
// state and matching a reply against the original request.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrNoRoute          = errors.New("no route for the authentication domain")
	ErrHopLimit         = errors.New("hop limit reached")
	ErrPendingBudget    = errors.New("pending request budget exhausted")
	ErrDuplicateRequest = errors.New("request id is already pending")
	ErrUnknownRequest   = errors.New("unknown request id")
	ErrReplySource      = errors.New("reply source does not match the registered target")
	ErrStateMismatch    = errors.New("reply transit state does not match the recorded state")
	ErrReplyNotExpected = errors.New("request is not waiting for a reply")
	ErrOversized        = errors.New("realm or transit state exceeds its budget")
	ErrBadState         = errors.New("malformed realm route state")
)

// RealmRoute is one authentication domain route at one table generation.
type RealmRoute struct {
	Realm      string
	Target     string
	MaxHops    int
	Generation int
}

// RouteTableConfig carries the pending request budget and the two length
// budgets.
type RouteTableConfig struct {
	MaxPending  int
	MaxRealmLen int
	MaxStateLen int
}

// SubmitRequest is one request to be routed by authentication domain.
type SubmitRequest struct {
	ID    string
	Realm string
	State string
	Hops  int
}

// TransitState is the record handed to the target server and expected back
// verbatim.
type TransitState struct {
	RequestID  string
	Realm      string
	Target     string
	Hops       int
	Generation int
	State      string
}

// PendingRequest is one in flight request.
type PendingRequest struct {
	RequestID  string
	Realm      string
	Target     string
	Hops       int
	Generation int
	State      string
	Status     string
}

// Reply is a response arriving from a target server.
type Reply struct {
	RequestID string
	Source    string
	State     string
	Payload   string
}

// RouteStats reports route table and request counters.
type RouteStats struct {
	Generation int
	Routes     int
	Pending    int
	Submitted  int
	Accepted   int
	Rejected   int
}

// RadiusRealmRoute owns the realm route table, its generation and the pending
// transit state records.
type RadiusRealmRoute struct {
	cfg RouteTableConfig
	mu  sync.Mutex
}

// NewRadiusRealmRoute builds an empty route table with the given budgets.
func NewRadiusRealmRoute(cfg RouteTableConfig) *RadiusRealmRoute {
	return &RadiusRealmRoute{cfg: cfg}
}

// Config returns the budgets the module was built with.
func (r *RadiusRealmRoute) Config() RouteTableConfig {
	return r.cfg
}

// AddRoute registers one route and returns the new table generation.
func (r *RadiusRealmRoute) AddRoute(route RealmRoute) (int, error) {
	return 0, errNotImplemented
}

// ReplaceTable replaces every route atomically and returns the new generation.
func (r *RadiusRealmRoute) ReplaceTable(routes []RealmRoute) (int, error) {
	return 0, errNotImplemented
}

// Routes returns every route ordered by realm.
func (r *RadiusRealmRoute) Routes() []RealmRoute {
	return nil
}

// Lookup returns the route of one authentication domain by exact realm match.
func (r *RadiusRealmRoute) Lookup(realm string) (RealmRoute, bool) {
	return RealmRoute{}, false
}

// Generation returns the current route table generation.
func (r *RadiusRealmRoute) Generation() int {
	return 0
}

// Submit routes one request, records its transit state and returns the state
// snapshot that must travel with the request.
func (r *RadiusRealmRoute) Submit(req SubmitRequest) (TransitState, error) {
	return TransitState{}, errNotImplemented
}

// AcceptReply checks a reply against the recorded request and marks it
// accepted.
func (r *RadiusRealmRoute) AcceptReply(rep Reply) (PendingRequest, error) {
	return PendingRequest{}, errNotImplemented
}

// Pending returns one in flight request copy.
func (r *RadiusRealmRoute) Pending(id string) (PendingRequest, bool) {
	return PendingRequest{}, false
}

// Cancel drops one in flight request and frees its budget.
func (r *RadiusRealmRoute) Cancel(id string) error {
	return errNotImplemented
}

// Stats reports route table and request counters.
func (r *RadiusRealmRoute) Stats() RouteStats {
	return RouteStats{}
}

// ExportState serialises the route table, generation and pending requests.
func (r *RadiusRealmRoute) ExportState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the route table, generation and pending requests.
func (r *RadiusRealmRoute) RestoreState(data []byte) error {
	return errNotImplemented
}
