package task

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported during method negotiation and user name / password
// sub-negotiation.
var (
	ErrInvalidConnection    = errors.New("invalid connection identifier")
	ErrConnectionExists     = errors.New("connection already opened")
	ErrConnectionUnknown    = errors.New("connection is not tracked")
	ErrConnectionBudget     = errors.New("connection budget exhausted")
	ErrConnectionClosed     = errors.New("connection is closed")
	ErrInvalidState         = errors.New("method negotiation already started")
	ErrNoAcceptableMethod   = errors.New("no acceptable authentication method")
	ErrMethodNotSelected    = errors.New("user name / password method is not selected")
	ErrSubNegotiationUsed   = errors.New("sub-negotiation already used")
	ErrMalformedCredentials = errors.New("malformed credential payload")
	ErrAuthFailed           = errors.New("credential check failed")
	ErrBadSnapshot          = errors.New("malformed negotiation snapshot")
)

// Authentication method identifiers carried on the wire.
const (
	MethodNoAuth   = byte(0x00)
	MethodUserPass = byte(0x02)
)

// Connection states reported by ConnState.
const (
	ConnOpened         = "opened"
	ConnMethodSelected = "method-selected"
	ConnAuthenticated  = "authenticated"
	ConnClosed         = "closed"
)

const (
	snapshotMagic   = "S5METHOD-NEG-v1:"
	snapshotVersion = 1
)

// NegotiationConfig holds the server supported methods, the credential table
// and the connection bound.
type NegotiationConfig struct {
	Supported      []byte
	Credentials    map[string]string
	MaxConnections int
}

// ConnState is the negotiation state of one connection.
type ConnState struct {
	ConnID          string
	State           string
	SelectedMethod  byte
	Offered         []byte
	SubNegotiations int
	Authenticated   bool
}

// Selection is the outcome of one method list offer.
type Selection struct {
	ConnID string
	Method byte
	NoAuth bool
}

// AuthResult is the final result of the credential sub-negotiation.
type AuthResult struct {
	ConnID   string
	Username string
	OK       bool
	Reason   string
}

// NegotiationStats reports the connection and authentication counters.
type NegotiationStats struct {
	Connections   int
	Open          int
	Authenticated int
	Failed        int
	Closed        int
}

type connectionRecord struct {
	connID          string
	state           string
	selectedMethod  byte
	offered         []byte
	subNegotiations int
	authenticated   bool
	authResult      AuthResult
	hasAuthResult   bool
}

// Socks5MethodNegotiation owns proxy connection negotiation states.
type Socks5MethodNegotiation struct {
	cfg         NegotiationConfig
	mu          sync.Mutex
	connections map[string]*connectionRecord
	stats       NegotiationStats
}

// NewSocks5MethodNegotiation builds an empty negotiation table.
func NewSocks5MethodNegotiation(cfg NegotiationConfig) *Socks5MethodNegotiation {
	return &Socks5MethodNegotiation{
		cfg:         cloneConfig(cfg),
		connections: make(map[string]*connectionRecord),
	}
}

// Config returns the supported methods, credentials and limits.
func (n *Socks5MethodNegotiation) Config() NegotiationConfig {
	n.mu.Lock()
	defer n.mu.Unlock()
	return cloneConfig(n.cfg)
}

// Open registers one new connection in the opened state.
func (n *Socks5MethodNegotiation) Open(connID string) (ConnState, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.init()

	if strings.TrimSpace(connID) == "" {
		return ConnState{}, ErrInvalidConnection
	}
	if _, exists := n.connections[connID]; exists {
		return ConnState{}, ErrConnectionExists
	}
	if n.cfg.MaxConnections <= 0 || n.stats.Open >= n.cfg.MaxConnections {
		return ConnState{}, ErrConnectionBudget
	}

	rec := &connectionRecord{
		connID: connID,
		state:  ConnOpened,
	}
	n.connections[connID] = rec
	n.stats.Connections++
	n.stats.Open++
	return rec.publicState(), nil
}

// OfferMethods receives the caller method list and selects one method.
func (n *Socks5MethodNegotiation) OfferMethods(connID string, methods []byte) (Selection, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.init()

	rec, ok := n.connections[connID]
	if !ok {
		return Selection{}, ErrConnectionUnknown
	}
	if rec.state == ConnClosed {
		return Selection{}, ErrConnectionClosed
	}
	if rec.state != ConnOpened {
		return Selection{}, ErrInvalidState
	}

	rec.offered = uniqueMethods(methods)
	if len(rec.offered) == 0 {
		n.recordAuthFailure(rec, "", "empty authentication method list")
		return Selection{}, ErrNoAcceptableMethod
	}

	for _, method := range rec.offered {
		if !n.supports(method) {
			continue
		}
		rec.selectedMethod = method
		selection := Selection{
			ConnID: connID,
			Method: method,
			NoAuth: method == MethodNoAuth,
		}
		switch method {
		case MethodNoAuth:
			rec.state = ConnAuthenticated
			rec.authenticated = true
			rec.authResult = AuthResult{
				ConnID: connID,
				OK:     true,
				Reason: "no authentication required",
			}
			rec.hasAuthResult = true
			n.stats.Authenticated++
		case MethodUserPass:
			rec.state = ConnMethodSelected
		}
		return selection, nil
	}

	n.recordAuthFailure(rec, "", "no acceptable authentication method")
	return Selection{}, ErrNoAcceptableMethod
}

// SubNegotiate processes one user name / password payload on a connection
// whose selected method is MethodUserPass.
func (n *Socks5MethodNegotiation) SubNegotiate(connID string, payload []byte) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.init()

	rec, ok := n.connections[connID]
	if !ok {
		return ErrConnectionUnknown
	}
	if rec.state == ConnClosed {
		return ErrConnectionClosed
	}
	if rec.subNegotiations > 0 {
		return ErrSubNegotiationUsed
	}
	if rec.state != ConnMethodSelected || rec.selectedMethod != MethodUserPass {
		return ErrMethodNotSelected
	}

	rec.subNegotiations++
	username, password, err := parseCredentials(payload)
	if err != nil {
		n.recordAuthFailure(rec, "", "malformed credential payload")
		return ErrMalformedCredentials
	}
	if !n.credentialsMatch(username, password) {
		n.recordAuthFailure(rec, username, "credential mismatch")
		return ErrAuthFailed
	}

	rec.state = ConnAuthenticated
	rec.authenticated = true
	rec.authResult = AuthResult{
		ConnID:   connID,
		Username: username,
		OK:       true,
		Reason:   "authenticated",
	}
	rec.hasAuthResult = true
	n.stats.Authenticated++
	return nil
}

// Close closes one connection and releases its budget slot.
func (n *Socks5MethodNegotiation) Close(connID string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.init()

	rec, ok := n.connections[connID]
	if !ok {
		return ErrConnectionUnknown
	}
	if rec.state == ConnClosed {
		return nil
	}
	n.closeRecord(rec)
	return nil
}

// State reports the negotiation state of one connection.
func (n *Socks5MethodNegotiation) State(connID string) (ConnState, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.init()

	rec, ok := n.connections[connID]
	if !ok {
		return ConnState{}, false
	}
	return rec.publicState(), true
}

// AuthResult reports the credential outcome of one connection.
func (n *Socks5MethodNegotiation) AuthResult(connID string) (AuthResult, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.init()

	rec, ok := n.connections[connID]
	if !ok || !rec.hasAuthResult {
		return AuthResult{}, false
	}
	return rec.authResult, true
}

// Stats reports opened, open, authenticated, failed and closed counters.
func (n *Socks5MethodNegotiation) Stats() NegotiationStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.stats
}

type snapshotConfig struct {
	Supported      []byte            `json:"supported"`
	Credentials    map[string]string `json:"credentials"`
	MaxConnections int               `json:"max_connections"`
}

type snapshotConnection struct {
	ConnID          string `json:"conn_id"`
	State           string `json:"state"`
	SelectedMethod  byte   `json:"selected_method"`
	Offered         []byte `json:"offered"`
	SubNegotiations int    `json:"sub_negotiations"`
	Authenticated   bool   `json:"authenticated"`
	HasAuthResult   bool   `json:"has_auth_result"`
	AuthUsername    string `json:"auth_username"`
	AuthOK          bool   `json:"auth_ok"`
	AuthReason      string `json:"auth_reason"`
}

type negotiationSnapshot struct {
	Version     int                  `json:"version"`
	Config      snapshotConfig       `json:"config"`
	Connections []snapshotConnection `json:"connections"`
	Stats       NegotiationStats     `json:"stats"`
}

// Snapshot exports connection states, selections and counters.
func (n *Socks5MethodNegotiation) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.init()

	ids := make([]string, 0, len(n.connections))
	for connID := range n.connections {
		ids = append(ids, connID)
	}
	sort.Strings(ids)

	connections := make([]snapshotConnection, 0, len(ids))
	for _, connID := range ids {
		rec := n.connections[connID]
		connections = append(connections, snapshotConnection{
			ConnID:          rec.connID,
			State:           rec.state,
			SelectedMethod:  rec.selectedMethod,
			Offered:         cloneBytes(rec.offered),
			SubNegotiations: rec.subNegotiations,
			Authenticated:   rec.authenticated,
			HasAuthResult:   rec.hasAuthResult,
			AuthUsername:    rec.authResult.Username,
			AuthOK:          rec.authResult.OK,
			AuthReason:      rec.authResult.Reason,
		})
	}

	env := negotiationSnapshot{
		Version: snapshotVersion,
		Config: snapshotConfig{
			Supported:      cloneBytes(n.cfg.Supported),
			Credentials:    cloneCredentials(n.cfg.Credentials),
			MaxConnections: n.cfg.MaxConnections,
		},
		Connections: connections,
		Stats:       n.stats,
	}
	body, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	result := make([]byte, 0, len(snapshotMagic)+len(body))
	result = append(result, snapshotMagic...)
	result = append(result, body...)
	return result, nil
}

// Restore replaces the whole negotiation state from a snapshot.
func (n *Socks5MethodNegotiation) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data[len(snapshotMagic):]))
	decoder.DisallowUnknownFields()
	var env negotiationSnapshot
	if err := decoder.Decode(&env); err != nil {
		return ErrBadSnapshot
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	if env.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	cfg := NegotiationConfig{
		Supported:      cloneBytes(env.Config.Supported),
		Credentials:    cloneCredentials(env.Config.Credentials),
		MaxConnections: env.Config.MaxConnections,
	}
	connections := make(map[string]*connectionRecord, len(env.Connections))
	nonClosed := 0
	closed := 0
	authenticated := 0
	failed := 0
	for _, saved := range env.Connections {
		if strings.TrimSpace(saved.ConnID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := connections[saved.ConnID]; exists {
			return ErrBadSnapshot
		}
		if !validSnapshotConnection(saved) {
			return ErrBadSnapshot
		}

		rec := &connectionRecord{
			connID:          saved.ConnID,
			state:           saved.State,
			selectedMethod:  saved.SelectedMethod,
			offered:         cloneBytes(saved.Offered),
			subNegotiations: saved.SubNegotiations,
			authenticated:   saved.Authenticated,
			hasAuthResult:   saved.HasAuthResult,
			authResult: AuthResult{
				ConnID:   saved.ConnID,
				Username: saved.AuthUsername,
				OK:       saved.AuthOK,
				Reason:   saved.AuthReason,
			},
		}
		connections[saved.ConnID] = rec
		if saved.State == ConnClosed {
			closed++
		} else {
			nonClosed++
		}
		if saved.HasAuthResult && saved.AuthOK {
			authenticated++
		} else if saved.HasAuthResult {
			failed++
		}
	}

	stats := env.Stats
	if stats.Connections != len(connections) ||
		stats.Open != nonClosed ||
		stats.Closed != closed ||
		stats.Authenticated != authenticated ||
		stats.Failed != failed ||
		stats.Connections < 0 ||
		stats.Open < 0 ||
		stats.Authenticated < 0 ||
		stats.Failed < 0 ||
		stats.Closed < 0 {
		return ErrBadSnapshot
	}
	if cfg.MaxConnections <= 0 {
		if nonClosed != 0 {
			return ErrBadSnapshot
		}
	} else if nonClosed > cfg.MaxConnections {
		return ErrBadSnapshot
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	n.cfg = cfg
	n.connections = connections
	n.stats = stats
	return nil
}

func (n *Socks5MethodNegotiation) init() {
	if n.connections == nil {
		n.connections = make(map[string]*connectionRecord)
	}
}

func (n *Socks5MethodNegotiation) supports(method byte) bool {
	for _, supported := range n.cfg.Supported {
		if supported == method {
			return true
		}
	}
	return false
}

func (n *Socks5MethodNegotiation) credentialsMatch(username, password string) bool {
	expected, ok := n.cfg.Credentials[username]
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(password), []byte(expected)) == 1
}

func (n *Socks5MethodNegotiation) recordAuthFailure(rec *connectionRecord, username, reason string) {
	rec.authResult = AuthResult{
		ConnID:   rec.connID,
		Username: username,
		OK:       false,
		Reason:   reason,
	}
	rec.hasAuthResult = true
	rec.authenticated = false
	n.stats.Failed++
	n.closeRecord(rec)
}

func (n *Socks5MethodNegotiation) closeRecord(rec *connectionRecord) {
	if rec.state == ConnClosed {
		return
	}
	rec.state = ConnClosed
	if n.stats.Open > 0 {
		n.stats.Open--
	}
	n.stats.Closed++
}

func (rec *connectionRecord) publicState() ConnState {
	return ConnState{
		ConnID:          rec.connID,
		State:           rec.state,
		SelectedMethod:  rec.selectedMethod,
		Offered:         cloneBytes(rec.offered),
		SubNegotiations: rec.subNegotiations,
		Authenticated:   rec.authenticated,
	}
}

func parseCredentials(payload []byte) (string, string, error) {
	if len(payload) < 5 || payload[0] != 0x01 {
		return "", "", ErrMalformedCredentials
	}
	usernameLength := int(payload[1])
	if usernameLength == 0 || 2+usernameLength >= len(payload) {
		return "", "", ErrMalformedCredentials
	}
	passwordLengthIndex := 2 + usernameLength
	passwordLength := int(payload[passwordLengthIndex])
	if passwordLength == 0 || len(payload) != passwordLengthIndex+1+passwordLength {
		return "", "", ErrMalformedCredentials
	}
	return string(payload[2:passwordLengthIndex]), string(payload[passwordLengthIndex+1:]), nil
}

func uniqueMethods(methods []byte) []byte {
	if methods == nil {
		return nil
	}
	var seen [256]bool
	unique := make([]byte, 0, len(methods))
	for _, method := range methods {
		if seen[method] {
			continue
		}
		seen[method] = true
		unique = append(unique, method)
	}
	return unique
}

func validSnapshotConnection(saved snapshotConnection) bool {
	if saved.SubNegotiations < 0 || saved.SubNegotiations > 1 {
		return false
	}
	var seen [256]bool
	for _, method := range saved.Offered {
		if seen[method] {
			return false
		}
		seen[method] = true
	}
	if saved.Authenticated != (saved.HasAuthResult && saved.AuthOK) {
		return false
	}
	if !saved.HasAuthResult && (saved.AuthUsername != "" || saved.AuthOK || saved.AuthReason != "") {
		return false
	}

	switch saved.State {
	case ConnOpened:
		if saved.SelectedMethod != 0 || saved.SubNegotiations != 0 ||
			saved.Authenticated || saved.HasAuthResult {
			return false
		}
	case ConnMethodSelected:
		if saved.SelectedMethod != MethodUserPass || saved.SubNegotiations != 0 ||
			saved.Authenticated || saved.HasAuthResult {
			return false
		}
	case ConnAuthenticated:
		if !saved.Authenticated || !saved.HasAuthResult || !saved.AuthOK {
			return false
		}
		switch saved.SelectedMethod {
		case MethodNoAuth:
			if saved.SubNegotiations != 0 {
				return false
			}
		case MethodUserPass:
			if saved.SubNegotiations != 1 {
				return false
			}
		default:
			return false
		}
	case ConnClosed:
		switch saved.SelectedMethod {
		case MethodNoAuth, MethodUserPass:
		default:
			return false
		}
		if saved.SelectedMethod == MethodUserPass && saved.SubNegotiations == 1 && !saved.HasAuthResult {
			return false
		}
	default:
		return false
	}
	return true
}

func cloneConfig(cfg NegotiationConfig) NegotiationConfig {
	return NegotiationConfig{
		Supported:      cloneBytes(cfg.Supported),
		Credentials:    cloneCredentials(cfg.Credentials),
		MaxConnections: cfg.MaxConnections,
	}
}

func cloneBytes(value []byte) []byte {
	if value == nil {
		return nil
	}
	return append([]byte(nil), value...)
}

func cloneCredentials(credentials map[string]string) map[string]string {
	if credentials == nil {
		return nil
	}
	result := make(map[string]string, len(credentials))
	for username, password := range credentials {
		result[username] = password
	}
	return result
}
