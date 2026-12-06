package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// FtpDataChannelBinder owns control connections, passive endpoint reservations
// and the peer binding applied to data connections.
type FtpDataChannelBinder struct {
	cfg BinderConfig
}

// NewFtpDataChannelBinder builds an empty binder with the given limits.
func NewFtpDataChannelBinder(cfg BinderConfig) *FtpDataChannelBinder {
	return &FtpDataChannelBinder{cfg: cfg}
}

// Config returns the limits the binder was built with.
func (b *FtpDataChannelBinder) Config() BinderConfig {
	return b.cfg
}

// Step returns the current logical step used for reservation expiry.
func (b *FtpDataChannelBinder) Step() uint64 {
	return 0
}

// Advance moves the logical step forward by the given amount.
func (b *FtpDataChannelBinder) Advance(steps uint64) uint64 {
	return 0
}

// OpenControl registers one control connection with its peer address.
func (b *FtpDataChannelBinder) OpenControl(controlID, peerHost string) error {
	return errNotImplemented
}

// Authenticate marks one control connection as authenticated.
func (b *FtpDataChannelBinder) Authenticate(controlID string) error {
	return errNotImplemented
}

// PassiveReserve reserves one unique data endpoint for a passive transfer.
func (b *FtpDataChannelBinder) PassiveReserve(controlID string) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// AcceptData admits one data connection against a reservation.
func (b *FtpDataChannelBinder) AcceptData(conn DataConn) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// ActiveTarget validates and returns the target of an active transfer.
func (b *FtpDataChannelBinder) ActiveTarget(controlID, targetHost string, targetPort int) (Endpoint, error) {
	return Endpoint{}, errNotImplemented
}

// FinishTransfer releases the endpoint of an established transfer.
func (b *FtpDataChannelBinder) FinishTransfer(controlID, reservationID string) (TransferInfo, error) {
	return TransferInfo{}, errNotImplemented
}

// CloseControl releases every reservation of one control connection.
func (b *FtpDataChannelBinder) CloseControl(controlID string) error {
	return errNotImplemented
}

// Lookup returns one active reservation by identifier.
func (b *FtpDataChannelBinder) Lookup(reservationID string) (Reservation, bool) {
	return Reservation{}, false
}

// Stats reports control, reservation and endpoint counters.
func (b *FtpDataChannelBinder) Stats() BinderStats {
	return BinderStats{}
}

// Snapshot exports the binder state.
func (b *FtpDataChannelBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the binder state from a snapshot.
func (b *FtpDataChannelBinder) Restore(data []byte) error {
	return errNotImplemented
}
