package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
)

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
	mu       sync.RWMutex
	cfg      VersionConfig
	reserved map[uint32]struct{}
	bindings map[string]uint32
	stats    VersionStats
}

const snapshotFormat = "gsb/quic-version-negotiation/v1"

type versionSnapshot struct {
	Format    string            `json:"format"`
	Supported []uint32          `json:"supported"`
	Reserved  []uint32          `json:"reserved"`
	Bindings  map[string]uint32 `json:"bindings"`
	Stats     VersionStats      `json:"stats"`
}

type versionSpace struct {
	cfg       VersionConfig
	supported map[uint32]struct{}
	reserved  map[uint32]struct{}
}

// NewQuicVersionNegotiation validates the version space and returns an empty
// negotiation table.
func NewQuicVersionNegotiation(cfg VersionConfig) (*QuicVersionNegotiation, error) {
	space, err := validateVersionSpace(cfg)
	if err != nil {
		return nil, err
	}
	return &QuicVersionNegotiation{
		cfg:      space.cfg,
		reserved: space.reserved,
		bindings: make(map[string]uint32),
	}, nil
}

// Config returns the version space the table was built with.
func (v *QuicVersionNegotiation) Config() VersionConfig {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return cloneConfig(v.cfg)
}

// SupportedVersions returns the supported versions in preference order.
func (v *QuicVersionNegotiation) SupportedVersions() []uint32 {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return cloneVersions(v.cfg.Supported)
}

// ReservedVersions returns the reserved versions in configured order.
func (v *QuicVersionNegotiation) ReservedVersions() []uint32 {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return cloneVersions(v.cfg.Reserved)
}

// IsReserved reports whether a version is reserved.
func (v *QuicVersionNegotiation) IsReserved(version uint32) bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	_, ok := v.reserved[version]
	return ok
}

// Negotiate chooses a version for the connection from the offered list.
func (v *QuicVersionNegotiation) Negotiate(connID string, offered []uint32) (VersionDecision, error) {
	if strings.TrimSpace(connID) == "" || len(offered) == 0 {
		return VersionDecision{}, ErrInvalidRequest
	}

	offeredSet := make(map[uint32]struct{}, len(offered))
	for _, version := range offered {
		offeredSet[version] = struct{}{}
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if _, bound := v.bindings[connID]; bound {
		return VersionDecision{}, ErrConnectionBound
	}

	for _, version := range v.cfg.Supported {
		if _, ok := offeredSet[version]; ok {
			v.bindings[connID] = version
			v.stats.Connections++
			v.stats.Negotiations++
			return VersionDecision{Negotiated: true, Version: version}, nil
		}
	}

	v.stats.Rejected++
	return VersionDecision{ReplyVersions: cloneVersions(v.cfg.Supported)}, nil
}

// Selected returns the version currently bound to the connection.
func (v *QuicVersionNegotiation) Selected(connID string) (uint32, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	version, ok := v.bindings[connID]
	return version, ok
}

// AcceptPacket admits one packet for a bound connection.
func (v *QuicVersionNegotiation) AcceptPacket(connID string, version uint32, kind PacketKind) error {
	if strings.TrimSpace(connID) == "" {
		return ErrInvalidRequest
	}

	switch kind {
	case PacketVersionNegotiation:
		// Version negotiation packets are control traffic. They are parsed
		// independently of the connection binding and never carry application
		// or handshake data.
		return nil
	case PacketHandshake, PacketApplication:
	default:
		return ErrInvalidRequest
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if _, reserved := v.reserved[version]; reserved {
		v.stats.Rejected++
		return ErrVersionMismatch
	}
	bound, ok := v.bindings[connID]
	if !ok {
		v.stats.Rejected++
		return ErrNoBinding
	}
	if version != bound {
		v.stats.Rejected++
		return ErrVersionMismatch
	}

	v.stats.Accepted++
	return nil
}

// AcceptApplication admits one application packet for a bound connection.
func (v *QuicVersionNegotiation) AcceptApplication(connID string, version uint32) error {
	return v.AcceptPacket(connID, version, PacketApplication)
}

// Stats reports connection, negotiation and packet counters.
func (v *QuicVersionNegotiation) Stats() VersionStats {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.stats
}

// Snapshot exports the version space, the bindings and the counters.
func (v *QuicVersionNegotiation) Snapshot() ([]byte, error) {
	v.mu.RLock()
	snapshot := versionSnapshot{
		Format:    snapshotFormat,
		Supported: cloneVersions(v.cfg.Supported),
		Reserved:  cloneVersions(v.cfg.Reserved),
		Bindings:  make(map[string]uint32, len(v.bindings)),
		Stats:     v.stats,
	}
	for connID, version := range v.bindings {
		snapshot.Bindings[connID] = version
	}
	v.mu.RUnlock()

	return json.Marshal(snapshot)
}

// Restore replaces the whole negotiation table from a snapshot.
func (v *QuicVersionNegotiation) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	space, err := validateVersionSpace(VersionConfig{
		Supported: snapshot.Supported,
		Reserved:  snapshot.Reserved,
	})
	if err != nil {
		return ErrBadSnapshot
	}

	bindings := make(map[string]uint32, len(snapshot.Bindings))
	for connID, version := range snapshot.Bindings {
		if strings.TrimSpace(connID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := space.supported[version]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := space.reserved[version]; ok {
			return ErrBadSnapshot
		}
		bindings[connID] = version
	}

	stats := snapshot.Stats
	if stats.Connections < 0 || stats.Negotiations < 0 || stats.Rejected < 0 || stats.Accepted < 0 {
		return ErrBadSnapshot
	}
	if stats.Connections != len(bindings) || stats.Negotiations != stats.Connections {
		return ErrBadSnapshot
	}

	v.mu.Lock()
	v.cfg = space.cfg
	v.reserved = space.reserved
	v.bindings = bindings
	v.stats = stats
	v.mu.Unlock()
	return nil
}

func validateVersionSpace(cfg VersionConfig) (versionSpace, error) {
	if len(cfg.Supported) == 0 {
		return versionSpace{}, ErrInvalidConfig
	}

	supported := make(map[uint32]struct{}, len(cfg.Supported))
	for _, version := range cfg.Supported {
		if version == 0 {
			return versionSpace{}, ErrInvalidConfig
		}
		if _, exists := supported[version]; exists {
			return versionSpace{}, ErrInvalidConfig
		}
		supported[version] = struct{}{}
	}

	reserved := make(map[uint32]struct{}, len(cfg.Reserved))
	for _, version := range cfg.Reserved {
		if version == 0 {
			return versionSpace{}, ErrInvalidConfig
		}
		if _, exists := reserved[version]; exists {
			return versionSpace{}, ErrInvalidConfig
		}
		if _, exists := supported[version]; exists {
			return versionSpace{}, ErrInvalidConfig
		}
		reserved[version] = struct{}{}
	}

	return versionSpace{
		cfg:       cloneConfig(cfg),
		supported: supported,
		reserved:  reserved,
	}, nil
}

func decodeSnapshot(data []byte) (versionSnapshot, error) {
	if len(data) == 0 {
		return versionSnapshot{}, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var snapshot versionSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return versionSnapshot{}, ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat {
		return versionSnapshot{}, ErrBadSnapshot
	}

	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return versionSnapshot{}, ErrBadSnapshot
	}
	return snapshot, nil
}

func cloneConfig(cfg VersionConfig) VersionConfig {
	return VersionConfig{
		Supported: cloneVersions(cfg.Supported),
		Reserved:  cloneVersions(cfg.Reserved),
	}
}

func cloneVersions(versions []uint32) []uint32 {
	if versions == nil {
		return nil
	}
	cloned := make([]uint32, len(versions))
	copy(cloned, versions)
	return cloned
}
