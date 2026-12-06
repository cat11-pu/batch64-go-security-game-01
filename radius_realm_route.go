package task

import (
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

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

	generation int
	routes     map[string]RealmRoute
	pending    map[string]PendingRequest

	pendingCount int
	submitted    int
	accepted     int
	rejected     int
}

// NewRadiusRealmRoute builds an empty route table with the given budgets.
func NewRadiusRealmRoute(cfg RouteTableConfig) *RadiusRealmRoute {
	return &RadiusRealmRoute{
		cfg:     cfg,
		routes:  make(map[string]RealmRoute),
		pending: make(map[string]PendingRequest),
	}
}

// Config returns the budgets the module was built with.
func (r *RadiusRealmRoute) Config() RouteTableConfig {
	return r.cfg
}

// AddRoute registers one route and returns the new table generation.
func (r *RadiusRealmRoute) AddRoute(route RealmRoute) (int, error) {
	if !validRoute(route) {
		return r.Generation(), ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	route.Generation = r.generation + 1
	r.generation = route.Generation
	r.routes[route.Realm] = route
	return r.generation, nil
}

// ReplaceTable replaces every route atomically and returns the new generation.
func (r *RadiusRealmRoute) ReplaceTable(routes []RealmRoute) (int, error) {
	if len(routes) == 0 {
		return r.Generation(), ErrInvalidRequest
	}

	next := make(map[string]RealmRoute, len(routes))
	for _, route := range routes {
		if !validRoute(route) {
			return r.Generation(), ErrInvalidRequest
		}
		// A route table has one entry per realm. When a replacement table
		// names the same realm more than once, the last entry is the latest
		// registration, just as it is for AddRoute.
		next[route.Realm] = route
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.generation++
	for realm, route := range next {
		route.Generation = r.generation
		next[realm] = route
	}
	r.routes = next
	return r.generation, nil
}

// Routes returns every route ordered by realm.
func (r *RadiusRealmRoute) Routes() []RealmRoute {
	r.mu.Lock()
	defer r.mu.Unlock()

	routes := make([]RealmRoute, 0, len(r.routes))
	for _, route := range r.routes {
		routes = append(routes, route)
	}
	sort.Slice(routes, func(i, j int) bool {
		return routes[i].Realm < routes[j].Realm
	})
	return routes
}

// Lookup returns the route of one authentication domain by exact realm match.
func (r *RadiusRealmRoute) Lookup(realm string) (RealmRoute, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	route, ok := r.routes[realm]
	return route, ok
}

// Generation returns the current route table generation.
func (r *RadiusRealmRoute) Generation() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

// Submit routes one request, records its transit state and returns the state
// snapshot that must travel with the request.
func (r *RadiusRealmRoute) Submit(req SubmitRequest) (TransitState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if req.ID == "" || req.Realm == "" || req.State == "" {
		return TransitState{}, r.reject(ErrInvalidRequest)
	}
	if r.cfg.MaxRealmLen > 0 && len(req.Realm) > r.cfg.MaxRealmLen {
		return TransitState{}, r.reject(ErrOversized)
	}
	if r.cfg.MaxStateLen > 0 && len(req.State) > r.cfg.MaxStateLen {
		return TransitState{}, r.reject(ErrOversized)
	}

	route, ok := r.routes[req.Realm]
	if !ok {
		return TransitState{}, r.reject(ErrNoRoute)
	}
	if _, exists := r.pending[req.ID]; exists {
		return TransitState{}, r.reject(ErrDuplicateRequest)
	}
	if req.Hops >= route.MaxHops {
		return TransitState{}, r.reject(ErrHopLimit)
	}
	if r.cfg.MaxPending > 0 && r.pendingCount >= r.cfg.MaxPending {
		return TransitState{}, r.reject(ErrPendingBudget)
	}

	record := PendingRequest{
		RequestID:  req.ID,
		Realm:      req.Realm,
		Target:     route.Target,
		Hops:       req.Hops + 1,
		Generation: route.Generation,
		State:      req.State,
		Status:     "forwarded",
	}
	r.pending[req.ID] = record
	r.pendingCount++
	r.submitted++

	return TransitState{
		RequestID:  record.RequestID,
		Realm:      record.Realm,
		Target:     record.Target,
		Hops:       record.Hops,
		Generation: record.Generation,
		State:      record.State,
	}, nil
}

// AcceptReply checks a reply against the recorded request and marks it
// accepted.
func (r *RadiusRealmRoute) AcceptReply(rep Reply) (PendingRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.pending[rep.RequestID]
	if !ok {
		return PendingRequest{}, r.reject(ErrUnknownRequest)
	}
	if record.Status != "forwarded" {
		return PendingRequest{}, r.reject(ErrReplyNotExpected)
	}
	if rep.Source != record.Target {
		return PendingRequest{}, r.reject(ErrReplySource)
	}
	if rep.State != record.State {
		return PendingRequest{}, r.reject(ErrStateMismatch)
	}

	record.Status = "accepted"
	r.pending[rep.RequestID] = record
	r.pendingCount--
	r.accepted++
	return record, nil
}

// Pending returns one in flight request copy.
func (r *RadiusRealmRoute) Pending(id string) (PendingRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.pending[id]
	return record, ok
}

// Cancel drops one in flight request and frees its budget.
func (r *RadiusRealmRoute) Cancel(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.pending[id]
	if !ok || record.Status != "forwarded" {
		return ErrUnknownRequest
	}
	delete(r.pending, id)
	r.pendingCount--
	return nil
}

// Stats reports route table and request counters.
func (r *RadiusRealmRoute) Stats() RouteStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	return RouteStats{
		Generation: r.generation,
		Routes:     len(r.routes),
		Pending:    r.pendingCount,
		Submitted:  r.submitted,
		Accepted:   r.accepted,
		Rejected:   r.rejected,
	}
}

const stateVersion = 1

type exportedState struct {
	Version      int              `json:"version"`
	Generation   int              `json:"generation"`
	Routes       []RealmRoute     `json:"routes"`
	Pending      []PendingRequest `json:"pending"`
	PendingCount int              `json:"pending_count"`
	Submitted    int              `json:"submitted"`
	Accepted     int              `json:"accepted"`
	Rejected     int              `json:"rejected"`
}

// ExportState serialises the route table, generation and pending requests.
func (r *RadiusRealmRoute) ExportState() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	routes := make([]RealmRoute, 0, len(r.routes))
	for _, route := range r.routes {
		routes = append(routes, route)
	}
	sort.Slice(routes, func(i, j int) bool {
		return routes[i].Realm < routes[j].Realm
	})

	pending := make([]PendingRequest, 0, len(r.pending))
	for _, record := range r.pending {
		pending = append(pending, record)
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].RequestID < pending[j].RequestID
	})

	state := exportedState{
		Version:      stateVersion,
		Generation:   r.generation,
		Routes:       routes,
		Pending:      pending,
		PendingCount: r.pendingCount,
		Submitted:    r.submitted,
		Accepted:     r.accepted,
		Rejected:     r.rejected,
	}
	return json.Marshal(state)
}

// RestoreState replaces the route table, generation and pending requests.
func (r *RadiusRealmRoute) RestoreState(data []byte) error {
	var state exportedState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadState
	}
	if state.Version != stateVersion || !validExportedState(state) {
		return ErrBadState
	}

	routes := make(map[string]RealmRoute, len(state.Routes))
	for _, route := range state.Routes {
		routes[route.Realm] = route
	}
	pending := make(map[string]PendingRequest, len(state.Pending))
	for _, record := range state.Pending {
		pending[record.RequestID] = record
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation = state.Generation
	r.routes = routes
	r.pending = pending
	r.pendingCount = state.PendingCount
	r.submitted = state.Submitted
	r.accepted = state.Accepted
	r.rejected = state.Rejected
	return nil
}

func (r *RadiusRealmRoute) reject(err error) error {
	r.rejected++
	return err
}

func validRoute(route RealmRoute) bool {
	return validRealm(route.Realm) && validTarget(route.Target) && route.MaxHops > 0
}

func validRealm(realm string) bool {
	if realm == "" || strings.ContainsAny(realm, "/\\") {
		return false
	}
	return !strings.ContainsFunc(realm, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

func validTarget(target string) bool {
	if target == "" {
		return false
	}
	if strings.ContainsFunc(target, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return false
	}

	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || port == "" || strings.ContainsAny(host, "/\\") {
		return false
	}
	for _, ch := range port {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	number, err := strconv.Atoi(port)
	return err == nil && number > 0 && number <= 65535
}

func validExportedState(state exportedState) bool {
	if state.Generation < 0 || state.PendingCount < 0 || state.Submitted < 0 || state.Accepted < 0 || state.Rejected < 0 {
		return false
	}
	if state.Generation == 0 && (len(state.Routes) != 0 || len(state.Pending) != 0 || state.Submitted != 0 || state.Accepted != 0) {
		return false
	}
	if state.Generation > 0 && len(state.Routes) == 0 {
		return false
	}

	realms := make(map[string]struct{}, len(state.Routes))
	for _, route := range state.Routes {
		if !validRoute(route) || route.Generation < 0 || route.Generation > state.Generation {
			return false
		}
		if _, exists := realms[route.Realm]; exists {
			return false
		}
		realms[route.Realm] = struct{}{}
	}

	ids := make(map[string]struct{}, len(state.Pending))
	acceptedRecords := 0
	// pendingCount is the number of forwarded records. Accepted records stay
	// in the map for auditing but no longer consume the pending budget.
	expectedForwarded := 0
	for _, record := range state.Pending {
		if record.RequestID == "" || !validRealm(record.Realm) || !validTarget(record.Target) || record.State == "" {
			return false
		}
		if record.Generation < 1 || record.Generation > state.Generation {
			return false
		}
		if _, exists := ids[record.RequestID]; exists {
			return false
		}
		ids[record.RequestID] = struct{}{}

		switch record.Status {
		case "forwarded":
			expectedForwarded++
		case "accepted":
			acceptedRecords++
		default:
			return false
		}
	}
	if state.PendingCount != expectedForwarded || state.Accepted != acceptedRecords || state.Submitted < state.Accepted+state.PendingCount {
		return false
	}
	return true
}
