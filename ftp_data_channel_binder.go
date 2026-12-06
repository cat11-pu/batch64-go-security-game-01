package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while opening controls, reserving data endpoints and
// admitting data connections.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrControlExists       = errors.New("control connection already exists")
	ErrControlNotFound     = errors.New("control connection not found")
	ErrNotAuthenticated    = errors.New("control connection not authenticated")
	ErrReservationLimit    = errors.New("reservation limit reached")
	ErrPoolExhausted       = errors.New("data endpoint pool exhausted")
	ErrReservationNotFound = errors.New("reservation not found")
	ErrPeerMismatch        = errors.New("peer address mismatch")
	ErrReservationUsed     = errors.New("reservation already accepted a data connection")
	ErrTransferLimit       = errors.New("transfer size over limit")
	ErrBadSnapshot         = errors.New("malformed binder snapshot")
)

const snapshotVersion = 1

// BinderConfig carries endpoint pool and transfer limits.
type BinderConfig struct {
	MaxEndpoints              int
	MaxReservationsPerControl int
	MaxTransferBytes          int
	ExpireSteps               uint64
	BasePort                  int
}

// Endpoint is one data endpoint address.
type Endpoint struct {
	Host string
	Port int
}

// Reservation is one passive data endpoint reserved for a single transfer.
type Reservation struct {
	ID            string
	ControlID     string
	Generation    int
	PeerHost      string
	Local         Endpoint
	ExpiresAtStep uint64
	Active        bool
	Used          bool
}

// DataConn is one incoming data connection offered to a reservation.
type DataConn struct {
	ReservationID string
	SourceHost    string
	SourcePort    int
	Bytes         int
}

// TransferInfo reports one finished data transfer.
type TransferInfo struct {
	ReservationID string
	ControlID     string
	Bytes         int
	FinishedStep  uint64
}

// BinderStats reports control, reservation and endpoint occupancy.
type BinderStats struct {
	Controls           int
	Authenticated      int
	ActiveReservations int
	FreeEndpoints      int
	Transfers          int
	Rejected           int
}

type controlState struct {
	peerHost      string
	authenticated bool
	closed        bool
}

type reservationState struct {
	Reservation
	bytes int
}

type snapshotControl struct {
	ID            string `json:"id"`
	PeerHost      string `json:"peer_host"`
	Authenticated bool   `json:"authenticated"`
	Closed        bool   `json:"closed"`
}

type snapshotReservation struct {
	ID            string `json:"id"`
	ControlID     string `json:"control_id"`
	Generation    int    `json:"generation"`
	PeerHost      string `json:"peer_host"`
	LocalHost     string `json:"local_host"`
	LocalPort     int    `json:"local_port"`
	ExpiresAtStep uint64 `json:"expires_at_step"`
	Active        bool   `json:"active"`
	Used          bool   `json:"used"`
	Bytes         int    `json:"bytes"`
}

type binderSnapshot struct {
	Version           int                   `json:"version"`
	Step              uint64                `json:"step"`
	Controls          []snapshotControl     `json:"controls"`
	Generations       map[string]int        `json:"generations"`
	Reservations      []snapshotReservation `json:"reservations"`
	OccupiedPorts     map[int]string        `json:"occupied_ports"`
	NextReservationID int                   `json:"next_reservation_id"`
	Transfers         int                   `json:"transfers"`
	Rejected          int                   `json:"rejected"`
}

// FtpDataChannelBinder owns control connections, passive endpoint reservations
// and the peer binding applied to data connections.
type FtpDataChannelBinder struct {
	mu                sync.Mutex
	cfg               BinderConfig
	step              uint64
	controls          map[string]*controlState
	generations       map[string]int
	reservations      map[string]*reservationState
	occupiedPorts     map[int]string
	nextReservationID int
	transfers         int
	rejected          int
}

// NewFtpDataChannelBinder builds an empty binder with the given limits.
func NewFtpDataChannelBinder(cfg BinderConfig) *FtpDataChannelBinder {
	return &FtpDataChannelBinder{
		cfg:               cfg,
		controls:          make(map[string]*controlState),
		generations:       make(map[string]int),
		reservations:      make(map[string]*reservationState),
		occupiedPorts:     make(map[int]string),
		nextReservationID: 1,
	}
}

// Config returns the limits the binder was built with.
func (b *FtpDataChannelBinder) Config() BinderConfig {
	return b.cfg
}

// Step returns the current logical step used for reservation expiry.
func (b *FtpDataChannelBinder) Step() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.step
}

// Advance moves the logical step forward by the given amount.
func (b *FtpDataChannelBinder) Advance(steps uint64) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if steps > ^uint64(0)-b.step {
		b.step = ^uint64(0)
	} else {
		b.step += steps
	}
	return b.step
}

// OpenControl registers one control connection with its peer address.
func (b *FtpDataChannelBinder) OpenControl(controlID, peerHost string) error {
	if strings.TrimSpace(controlID) == "" || strings.TrimSpace(peerHost) == "" {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.controls[controlID]; exists {
		return ErrControlExists
	}
	b.controls[controlID] = &controlState{peerHost: strings.TrimSpace(peerHost)}
	return nil
}

// Authenticate marks one control connection as authenticated.
func (b *FtpDataChannelBinder) Authenticate(controlID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	control, ok := b.controls[controlID]
	if !ok || control.closed {
		return ErrControlNotFound
	}
	control.authenticated = true
	return nil
}

// PassiveReserve reserves one unique data endpoint for a passive transfer.
func (b *FtpDataChannelBinder) PassiveReserve(controlID string) (Reservation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked()

	control, ok := b.controls[controlID]
	if !ok || control.closed {
		return Reservation{}, ErrControlNotFound
	}
	if !control.authenticated {
		return Reservation{}, ErrNotAuthenticated
	}
	if b.activeCountLocked(controlID) >= b.cfg.MaxReservationsPerControl {
		return Reservation{}, ErrReservationLimit
	}

	port, ok := b.allocatePortLocked()
	if !ok {
		return Reservation{}, ErrPoolExhausted
	}

	generation := b.generations[controlID] + 1
	id := b.newReservationIDLocked()
	expiresAt := b.step
	if b.cfg.ExpireSteps > ^uint64(0)-expiresAt {
		expiresAt = ^uint64(0)
	} else {
		expiresAt += b.cfg.ExpireSteps
	}

	reservation := &reservationState{Reservation: Reservation{
		ID:            id,
		ControlID:     controlID,
		Generation:    generation,
		PeerHost:      control.peerHost,
		Local:         Endpoint{Host: "127.0.0.1", Port: port},
		ExpiresAtStep: expiresAt,
		Active:        true,
		Used:          false,
	}}

	b.reservations[id] = reservation
	b.occupiedPorts[port] = id
	b.generations[controlID] = generation
	return reservation.Reservation, nil
}

// AcceptData admits one data connection against a reservation.
func (b *FtpDataChannelBinder) AcceptData(conn DataConn) (Reservation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked()

	reservation, ok := b.reservations[conn.ReservationID]
	if !ok {
		b.rejected++
		return Reservation{}, ErrReservationNotFound
	}
	if strings.TrimSpace(conn.SourceHost) != reservation.PeerHost {
		b.rejected++
		return Reservation{}, ErrPeerMismatch
	}
	if reservation.Used {
		b.rejected++
		return Reservation{}, ErrReservationUsed
	}
	if conn.Bytes < 0 {
		b.rejected++
		return Reservation{}, ErrInvalidRequest
	}
	if conn.Bytes > b.cfg.MaxTransferBytes {
		b.rejected++
		return Reservation{}, ErrTransferLimit
	}

	reservation.Used = true
	reservation.bytes = conn.Bytes
	return reservation.Reservation, nil
}

// ActiveTarget validates and returns the target of an active transfer.
func (b *FtpDataChannelBinder) ActiveTarget(controlID, targetHost string, targetPort int) (Endpoint, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	control, ok := b.controls[controlID]
	if !ok || control.closed {
		return Endpoint{}, ErrControlNotFound
	}
	if !control.authenticated {
		return Endpoint{}, ErrNotAuthenticated
	}
	targetHost = strings.TrimSpace(targetHost)
	if targetHost != control.peerHost {
		return Endpoint{}, ErrPeerMismatch
	}
	if targetPort < 1 || targetPort > 65535 {
		return Endpoint{}, ErrInvalidRequest
	}
	return Endpoint{Host: targetHost, Port: targetPort}, nil
}

// FinishTransfer releases the endpoint of an established transfer.
func (b *FtpDataChannelBinder) FinishTransfer(controlID, reservationID string) (TransferInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked()

	reservation, ok := b.reservations[reservationID]
	if !ok || reservation.ControlID != controlID {
		return TransferInfo{}, ErrReservationNotFound
	}

	info := TransferInfo{
		ReservationID: reservation.ID,
		ControlID:     reservation.ControlID,
		Bytes:         reservation.bytes,
		FinishedStep:  b.step,
	}
	if reservation.Used {
		b.transfers++
	}
	b.releaseReservationLocked(reservationID)
	return info, nil
}

// CloseControl releases every reservation of one control connection.
func (b *FtpDataChannelBinder) CloseControl(controlID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	control, ok := b.controls[controlID]
	if !ok {
		return ErrControlNotFound
	}
	if control.closed {
		return nil
	}

	control.closed = true
	control.authenticated = false
	for id, reservation := range b.reservations {
		if reservation.ControlID == controlID {
			b.releaseReservationLocked(id)
		}
	}
	return nil
}

// Lookup returns one active reservation by identifier.
func (b *FtpDataChannelBinder) Lookup(reservationID string) (Reservation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked()

	reservation, ok := b.reservations[reservationID]
	if !ok {
		return Reservation{}, false
	}
	return reservation.Reservation, true
}

// Stats reports control, reservation and endpoint counters.
func (b *FtpDataChannelBinder) Stats() BinderStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked()

	stats := BinderStats{
		ActiveReservations: len(b.reservations),
		FreeEndpoints:      b.poolSize() - len(b.occupiedPorts),
		Transfers:          b.transfers,
		Rejected:           b.rejected,
	}
	if stats.FreeEndpoints < 0 {
		stats.FreeEndpoints = 0
	}
	for _, control := range b.controls {
		if control.closed {
			continue
		}
		stats.Controls++
		if control.authenticated {
			stats.Authenticated++
		}
	}
	return stats
}

// Snapshot exports the binder state.
func (b *FtpDataChannelBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked()

	state := binderSnapshot{
		Version:           snapshotVersion,
		Step:              b.step,
		Controls:          make([]snapshotControl, 0, len(b.controls)),
		Generations:       make(map[string]int, len(b.generations)),
		Reservations:      make([]snapshotReservation, 0, len(b.reservations)),
		OccupiedPorts:     make(map[int]string, len(b.occupiedPorts)),
		NextReservationID: b.nextReservationID,
		Transfers:         b.transfers,
		Rejected:          b.rejected,
	}
	for id, control := range b.controls {
		state.Controls = append(state.Controls, snapshotControl{
			ID:            id,
			PeerHost:      control.peerHost,
			Authenticated: control.authenticated,
			Closed:        control.closed,
		})
	}
	for id, generation := range b.generations {
		state.Generations[id] = generation
	}
	for _, reservation := range b.reservations {
		state.Reservations = append(state.Reservations, snapshotReservation{
			ID:            reservation.ID,
			ControlID:     reservation.ControlID,
			Generation:    reservation.Generation,
			PeerHost:      reservation.PeerHost,
			LocalHost:     reservation.Local.Host,
			LocalPort:     reservation.Local.Port,
			ExpiresAtStep: reservation.ExpiresAtStep,
			Active:        reservation.Active,
			Used:          reservation.Used,
			Bytes:         reservation.bytes,
		})
	}
	for port, id := range b.occupiedPorts {
		state.OccupiedPorts[port] = id
	}
	sort.Slice(state.Controls, func(i, j int) bool { return state.Controls[i].ID < state.Controls[j].ID })
	sort.Slice(state.Reservations, func(i, j int) bool { return state.Reservations[i].ID < state.Reservations[j].ID })

	return json.Marshal(state)
}

// Restore replaces the binder state from a snapshot.
func (b *FtpDataChannelBinder) Restore(data []byte) error {
	var state binderSnapshot
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if err := b.validateSnapshot(&state); err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.step = state.Step
	b.controls = state.controls()
	b.generations = state.generations()
	b.reservations = state.reservations()
	b.occupiedPorts = state.occupiedPorts()
	b.nextReservationID = state.NextReservationID
	b.transfers = state.Transfers
	b.rejected = state.Rejected
	return nil
}

func (b *FtpDataChannelBinder) validateSnapshot(state *binderSnapshot) error {
	if state.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	controls := make(map[string]*controlState, len(state.Controls))
	for _, control := range state.Controls {
		id := control.ID
		peerHost := strings.TrimSpace(control.PeerHost)
		if strings.TrimSpace(id) == "" || peerHost == "" {
			return ErrBadSnapshot
		}
		if _, exists := controls[id]; exists {
			return ErrBadSnapshot
		}
		if control.Closed && control.Authenticated {
			return ErrBadSnapshot
		}
		controls[id] = &controlState{
			peerHost:      peerHost,
			authenticated: control.Authenticated,
			closed:        control.Closed,
		}
	}

	generations := make(map[string]int, len(state.Generations))
	for id, generation := range state.Generations {
		if _, exists := controls[id]; !exists || generation < 0 {
			return ErrBadSnapshot
		}
		generations[id] = generation
	}
	for id := range controls {
		if _, exists := generations[id]; !exists {
			generations[id] = 0
		}
	}

	reservations := make(map[string]*reservationState, len(state.Reservations))
	ports := make(map[int]string, len(state.Reservations))
	for _, reservation := range state.Reservations {
		if reservation.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := reservations[reservation.ID]; exists {
			return ErrBadSnapshot
		}
		control, exists := controls[reservation.ControlID]
		if !exists || control.closed {
			return ErrBadSnapshot
		}
		if strings.TrimSpace(reservation.PeerHost) != control.peerHost {
			return ErrBadSnapshot
		}
		if !reservation.Active || reservation.Generation < 1 || reservation.Generation > generations[reservation.ControlID] {
			return ErrBadSnapshot
		}
		if !b.portInPool(reservation.LocalPort) {
			return ErrBadSnapshot
		}
		if _, exists := ports[reservation.LocalPort]; exists {
			return ErrBadSnapshot
		}
		if reservation.Bytes < 0 || reservation.Bytes > b.cfg.MaxTransferBytes {
			return ErrBadSnapshot
		}
		if !reservation.Used && reservation.Bytes != 0 {
			return ErrBadSnapshot
		}
		reservations[reservation.ID] = &reservationState{
			Reservation: Reservation{
				ID:            reservation.ID,
				ControlID:     reservation.ControlID,
				Generation:    reservation.Generation,
				PeerHost:      control.peerHost,
				Local:         Endpoint{Host: reservation.LocalHost, Port: reservation.LocalPort},
				ExpiresAtStep: reservation.ExpiresAtStep,
				Active:        true,
				Used:          reservation.Used,
			},
			bytes: reservation.Bytes,
		}
		ports[reservation.LocalPort] = reservation.ID
	}

	if state.NextReservationID < 1 {
		return ErrBadSnapshot
	}
	if len(state.OccupiedPorts) != len(ports) {
		return ErrBadSnapshot
	}
	for port, id := range state.OccupiedPorts {
		if ports[port] != id {
			return ErrBadSnapshot
		}
	}
	if state.Transfers < 0 || state.Rejected < 0 {
		return ErrBadSnapshot
	}
	return nil
}

func (state *binderSnapshot) controls() map[string]*controlState {
	controls := make(map[string]*controlState, len(state.Controls))
	for _, control := range state.Controls {
		controls[control.ID] = &controlState{
			peerHost:      strings.TrimSpace(control.PeerHost),
			authenticated: control.Authenticated,
			closed:        control.Closed,
		}
	}
	return controls
}

func (state *binderSnapshot) generations() map[string]int {
	generations := make(map[string]int, len(state.Generations))
	for id, generation := range state.Generations {
		generations[id] = generation
	}
	return generations
}

func (state *binderSnapshot) reservations() map[string]*reservationState {
	reservations := make(map[string]*reservationState, len(state.Reservations))
	for _, reservation := range state.Reservations {
		reservations[reservation.ID] = &reservationState{
			Reservation: Reservation{
				ID:            reservation.ID,
				ControlID:     reservation.ControlID,
				Generation:    reservation.Generation,
				PeerHost:      reservation.PeerHost,
				Local:         Endpoint{Host: reservation.LocalHost, Port: reservation.LocalPort},
				ExpiresAtStep: reservation.ExpiresAtStep,
				Active:        true,
				Used:          reservation.Used,
			},
			bytes: reservation.Bytes,
		}
	}
	return reservations
}

func (state *binderSnapshot) occupiedPorts() map[int]string {
	ports := make(map[int]string, len(state.OccupiedPorts))
	for port, id := range state.OccupiedPorts {
		ports[port] = id
	}
	return ports
}

func (b *FtpDataChannelBinder) expireLocked() {
	for id, reservation := range b.reservations {
		if b.step >= reservation.ExpiresAtStep {
			b.releaseReservationLocked(id)
		}
	}
}

func (b *FtpDataChannelBinder) releaseReservationLocked(reservationID string) {
	reservation, ok := b.reservations[reservationID]
	if !ok {
		return
	}
	delete(b.reservations, reservationID)
	if owner, occupied := b.occupiedPorts[reservation.Local.Port]; occupied && owner == reservationID {
		delete(b.occupiedPorts, reservation.Local.Port)
	}
}

func (b *FtpDataChannelBinder) activeCountLocked(controlID string) int {
	count := 0
	for _, reservation := range b.reservations {
		if reservation.ControlID == controlID {
			count++
		}
	}
	return count
}

func (b *FtpDataChannelBinder) allocatePortLocked() (int, bool) {
	poolSize := b.poolSize()
	if poolSize == 0 {
		return 0, false
	}
	for offset := 0; offset < poolSize; offset++ {
		port := b.cfg.BasePort + offset
		if _, occupied := b.occupiedPorts[port]; !occupied {
			return port, true
		}
	}
	return 0, false
}

func (b *FtpDataChannelBinder) poolSize() int {
	if b.cfg.MaxEndpoints <= 0 || b.cfg.BasePort < 1 || b.cfg.BasePort > 65535 {
		return 0
	}
	available := 65536 - b.cfg.BasePort
	if b.cfg.MaxEndpoints > available {
		return available
	}
	return b.cfg.MaxEndpoints
}

func (b *FtpDataChannelBinder) portInPool(port int) bool {
	if b.cfg.MaxEndpoints <= 0 || b.cfg.BasePort < 1 || b.cfg.BasePort > 65535 || port < b.cfg.BasePort || port > 65535 {
		return false
	}
	return port-b.cfg.BasePort < b.cfg.MaxEndpoints
}

func (b *FtpDataChannelBinder) newReservationIDLocked() string {
	for {
		id := "res-" + strconv.Itoa(b.nextReservationID)
		b.nextReservationID++
		if _, exists := b.reservations[id]; !exists {
			return id
		}
	}
}
