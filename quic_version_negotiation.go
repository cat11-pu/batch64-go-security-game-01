package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while negotiating versions and admitting packets.
var (
	ErrInvalidConfig   = errors.New("invalid version configuration")
	ErrInvalidRequest  = errors.New("invalid negotiation request")
	ErrConnectionBound = errors.New("connection already bound to a version")
	ErrNoBinding       = errors.New("connection has no version binding")
	ErrVersionMismatch = errors.New("packet version does not match the binding")
	ErrBadSnapshot     = errors.New("malformed version negotiation snapshot")
)

// PacketKind identifies the kind of packet presented to a bound connection.
type PacketKind int

const (
	PacketUnknown PacketKind = iota
	PacketHandshake
	PacketApplication
	PacketVersionNegotiation
)

// VersionConfig is the server side view of the version space: the supported
// versions in preference order and the reserved versions that never carry
// application data.
type VersionConfig struct {
	Supported []uint32
	Reserved  []uint32
}

// VersionDecision is the answer produced for one client version list.
type VersionDecision struct {
	Negotiated    bool
	Version       uint32
	ReplyVersions []uint32
}

// VersionStats counts connections, successful negotiations and packet outcomes.
type VersionStats struct {
	Connections  int
	Negotiations int
	Rejected     int
	Accepted     int
}

// QuicVersionNegotiation owns the supported version set and the version bound
// to each connection.
type QuicVersionNegotiation struct {
	mu       sync.Mutex
	cfg      VersionConfig
	bindings map[string]uint32
	stats    VersionStats
}

// NewQuicVersionNegotiation validates the version space and returns an empty
// negotiation table.
func NewQuicVersionNegotiation(cfg VersionConfig) (*QuicVersionNegotiation, error) {
	return &QuicVersionNegotiation{cfg: cfg}, nil
}

// Config returns the version space the table was built with.
func (v *QuicVersionNegotiation) Config() VersionConfig {
	return VersionConfig{}
}

// SupportedVersions returns the supported versions in preference order.
func (v *QuicVersionNegotiation) SupportedVersions() []uint32 {
	return nil
}

// ReservedVersions returns the reserved versions in configured order.
func (v *QuicVersionNegotiation) ReservedVersions() []uint32 {
	return nil
}

// IsReserved reports whether a version is reserved.
func (v *QuicVersionNegotiation) IsReserved(version uint32) bool {
	return false
}

// Negotiate chooses a version for the connection from the offered list.
func (v *QuicVersionNegotiation) Negotiate(connID string, offered []uint32) (VersionDecision, error) {
	return VersionDecision{}, errNotImplemented
}

// Selected returns the version currently bound to the connection.
func (v *QuicVersionNegotiation) Selected(connID string) (uint32, bool) {
	return 0, false
}

// AcceptPacket admits one packet for a bound connection.
func (v *QuicVersionNegotiation) AcceptPacket(connID string, version uint32, kind PacketKind) error {
	return errNotImplemented
}

// AcceptApplication admits one application packet for a bound connection.
func (v *QuicVersionNegotiation) AcceptApplication(connID string, version uint32) error {
	return errNotImplemented
}

// Stats reports connection, negotiation and packet counters.
func (v *QuicVersionNegotiation) Stats() VersionStats {
	return VersionStats{}
}

// Snapshot exports the version space, the bindings and the counters.
func (v *QuicVersionNegotiation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole negotiation table from a snapshot.
func (v *QuicVersionNegotiation) Restore(data []byte) error {
	return errNotImplemented
}
