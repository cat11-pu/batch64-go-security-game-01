package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while probing address translation and binding floating ports.
var (
	ErrInvalidConfig  = errors.New("invalid nat configuration")
	ErrInvalidRequest = errors.New("invalid tunnel request")
	ErrTunnelExists   = errors.New("tunnel already established")
	ErrUnknownTunnel  = errors.New("tunnel not found")
	ErrProbeMismatch  = errors.New("probe digest mismatch")
	ErrNoTranslation  = errors.New("no address translation detected")
	ErrPortOutOfRange = errors.New("floating port outside the allowed range")
	ErrPortInUse      = errors.New("floating port already bound")
	ErrUnknownPort    = errors.New("port does not belong to the tunnel")
	ErrTunnelMismatch = errors.New("packet tunnel does not own the port")
	ErrStalePort      = errors.New("packet arrived on the retired negotiated port")
	ErrBadSnapshot    = errors.New("malformed nat snapshot")
)

// AddressPair is one address and port observed or negotiated for a tunnel.
type AddressPair struct {
	IP   string
	Port int
}

// NatConfig bounds the floating port range.
type NatConfig struct {
	MinFloatingPort int
	MaxFloatingPort int
}

// ProbeResult reports the digest accepted for one probe and whether the probe
// changed either address pair.
type ProbeResult struct {
	Digest     string
	Translated bool
}

// TunnelBinding is the negotiated and observed state of one tunnel.
type TunnelBinding struct {
	TunnelID       string
	Local          AddressPair
	Remote         AddressPair
	ObservedLocal  AddressPair
	ObservedRemote AddressPair
	Digest         string
	FloatingPort   int
	Translated     bool
	Switched       bool
}

// NatStats counts tunnels, probes, translations and packet outcomes.
type NatStats struct {
	Tunnels          int
	Probes           int
	Translated       int
	FloatingBindings int
	Accepted         int
	Rejected         int
}

// NatTraversalBinding owns tunnel address pairs, probe digests and floating
// port bindings.
type NatTraversalBinding struct {
	mu         sync.Mutex
	cfg        NatConfig
	tunnels    map[string]*tunnelState
	portOwners map[int]string
	stats      NatStats
}

type tunnelState struct {
	binding TunnelBinding
}

type natSnapshot struct {
	Version    int             `json:"version"`
	Config     NatConfig       `json:"config"`
	Tunnels    []TunnelBinding `json:"tunnels"`
	PortOwners map[int]string  `json:"port_owners"`
	Stats      NatStats        `json:"stats"`
}

const (
	natSnapshotVersion = 1
	probeDigestDomain  = "gsb/batch64-go-safety-net-04/nat-traversal-probe/v1"
)

func validateNatConfig(cfg NatConfig) error {
	if cfg.MinFloatingPort <= 0 || cfg.MaxFloatingPort < cfg.MinFloatingPort {
		return ErrInvalidConfig
	}
	return nil
}

func validateAddressPair(pair AddressPair) error {
	if strings.TrimSpace(pair.IP) == "" || pair.Port <= 0 {
		return ErrInvalidRequest
	}
	return nil
}

func sameAddressPair(left, right AddressPair) bool {
	return left.IP == right.IP && left.Port == right.Port
}

func appendCanonicalPair(payload []byte, role string, pair AddressPair) []byte {
	payload = append(payload, role...)
	payload = binary.AppendUvarint(payload, uint64(len(pair.IP)))
	payload = append(payload, pair.IP...)
	payload = binary.AppendUvarint(payload, uint64(pair.Port))
	return payload
}

func computeProbeDigest(local, remote AddressPair) string {
	payload := make([]byte, 0, len(probeDigestDomain)+len(local.IP)+len(remote.IP)+32)
	payload = append(payload, probeDigestDomain...)
	payload = appendCanonicalPair(payload, "local", local)
	payload = appendCanonicalPair(payload, "remote", remote)
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func portInFloatingRange(port int, cfg NatConfig) bool {
	return port >= cfg.MinFloatingPort && port <= cfg.MaxFloatingPort
}

// NewNatTraversalBinding validates the floating port range and returns an empty
// binding table.
func NewNatTraversalBinding(cfg NatConfig) (*NatTraversalBinding, error) {
	if err := validateNatConfig(cfg); err != nil {
		return nil, err
	}
	return &NatTraversalBinding{
		cfg:        cfg,
		tunnels:    make(map[string]*tunnelState),
		portOwners: make(map[int]string),
	}, nil
}

// Config returns the floating port range the table was built with.
func (b *NatTraversalBinding) Config() NatConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// ProbeDigest computes the digest that covers both address pairs.
func (b *NatTraversalBinding) ProbeDigest(local, remote AddressPair) (string, error) {
	if err := validateAddressPair(local); err != nil {
		return "", err
	}
	if err := validateAddressPair(remote); err != nil {
		return "", err
	}
	return computeProbeDigest(local, remote), nil
}

// Establish records the negotiated address pair of one tunnel.
func (b *NatTraversalBinding) Establish(tunnelID string, local, remote AddressPair) (TunnelBinding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(tunnelID) == "" {
		return TunnelBinding{}, ErrInvalidRequest
	}
	if err := validateAddressPair(local); err != nil {
		return TunnelBinding{}, err
	}
	if err := validateAddressPair(remote); err != nil {
		return TunnelBinding{}, err
	}
	if _, exists := b.tunnels[tunnelID]; exists {
		return TunnelBinding{}, ErrTunnelExists
	}

	binding := TunnelBinding{
		TunnelID: tunnelID,
		Local:    local,
		Remote:   remote,
	}
	b.tunnels[tunnelID] = &tunnelState{binding: binding}
	b.stats.Tunnels++
	return binding, nil
}

// Binding returns the current binding of one tunnel.
func (b *NatTraversalBinding) Binding(tunnelID string) (TunnelBinding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, exists := b.tunnels[tunnelID]
	if !exists {
		return TunnelBinding{}, false
	}
	return state.binding, true
}

// ApplyProbe validates a peer supplied digest for an observed address pair.
func (b *NatTraversalBinding) ApplyProbe(tunnelID string, local, remote AddressPair, digest string) (ProbeResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, exists := b.tunnels[tunnelID]
	if !exists {
		return ProbeResult{}, ErrUnknownTunnel
	}
	if err := validateAddressPair(local); err != nil {
		return ProbeResult{}, err
	}
	if err := validateAddressPair(remote); err != nil {
		return ProbeResult{}, err
	}

	expectedDigest := computeProbeDigest(local, remote)
	if digest != expectedDigest {
		return ProbeResult{}, ErrProbeMismatch
	}

	translated := !sameAddressPair(local, state.binding.Local) ||
		!sameAddressPair(remote, state.binding.Remote)
	state.binding.ObservedLocal = local
	state.binding.ObservedRemote = remote
	state.binding.Digest = expectedDigest
	b.stats.Probes++

	if translated {
		state.binding.Translated = true
		b.stats.Translated++
	}

	return ProbeResult{Digest: expectedDigest, Translated: translated}, nil
}

// BindFloating binds one floating port to a tunnel whose addresses changed.
func (b *NatTraversalBinding) BindFloating(tunnelID string, port int) (TunnelBinding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, exists := b.tunnels[tunnelID]
	if !exists {
		return TunnelBinding{}, ErrUnknownTunnel
	}

	current := state.binding
	if current.Switched || current.FloatingPort != 0 {
		if port == current.FloatingPort {
			return TunnelBinding{}, errors.Join(ErrTunnelExists, ErrPortInUse)
		}
		return TunnelBinding{}, ErrTunnelExists
	}

	if !portInFloatingRange(port, b.cfg) {
		return TunnelBinding{}, ErrPortOutOfRange
	}
	if port == current.Local.Port {
		return TunnelBinding{}, ErrInvalidRequest
	}
	if !current.Translated {
		return TunnelBinding{}, ErrNoTranslation
	}
	if ownerID, occupied := b.portOwners[port]; occupied {
		if ownerID == tunnelID {
			return TunnelBinding{}, errors.Join(ErrTunnelExists, ErrPortInUse)
		}
		return TunnelBinding{}, ErrPortInUse
	}

	current.FloatingPort = port
	current.Switched = true
	state.binding = current
	b.portOwners[port] = tunnelID
	b.stats.FloatingBindings++
	return current, nil
}

// Accept admits one packet that arrived on a port for a tunnel.
func (b *NatTraversalBinding) Accept(tunnelID string, port int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, exists := b.tunnels[tunnelID]
	if !exists {
		b.stats.Rejected++
		return ErrUnknownTunnel
	}

	binding := state.binding
	if ownerID, owned := b.portOwners[port]; owned {
		if ownerID == tunnelID && binding.Switched && binding.FloatingPort == port {
			b.stats.Accepted++
			return nil
		}
		b.stats.Rejected++
		if ownerID != tunnelID {
			return ErrTunnelMismatch
		}
		return ErrPortInUse
	}

	if binding.Switched {
		b.stats.Rejected++
		if port == binding.Local.Port {
			return ErrStalePort
		}
		return ErrUnknownPort
	}

	if port == binding.Local.Port {
		b.stats.Accepted++
		return nil
	}

	b.stats.Rejected++
	return ErrUnknownPort
}

// Stats reports tunnel, probe and packet counters.
func (b *NatTraversalBinding) Stats() NatStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Snapshot exports tunnels, floating port ownership and counters.
func (b *NatTraversalBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := natSnapshot{
		Version:    natSnapshotVersion,
		Config:     b.cfg,
		Tunnels:    make([]TunnelBinding, 0, len(b.tunnels)),
		PortOwners: make(map[int]string, len(b.portOwners)),
		Stats:      b.stats,
	}
	for _, state := range b.tunnels {
		snapshot.Tunnels = append(snapshot.Tunnels, state.binding)
	}
	sort.Slice(snapshot.Tunnels, func(left, right int) bool {
		return snapshot.Tunnels[left].TunnelID < snapshot.Tunnels[right].TunnelID
	})
	for port, tunnelID := range b.portOwners {
		snapshot.PortOwners[port] = tunnelID
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole binding table from a snapshot.
func (b *NatTraversalBinding) Restore(data []byte) error {
	var snapshot natSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != natSnapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateNatConfig(snapshot.Config); err != nil {
		return ErrBadSnapshot
	}

	tunnels := make(map[string]*tunnelState, len(snapshot.Tunnels))
	portOwners := make(map[int]string, len(snapshot.PortOwners))
	for _, binding := range snapshot.Tunnels {
		if strings.TrimSpace(binding.TunnelID) == "" {
			return ErrBadSnapshot
		}
		if err := validateAddressPair(binding.Local); err != nil {
			return ErrBadSnapshot
		}
		if err := validateAddressPair(binding.Remote); err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := tunnels[binding.TunnelID]; duplicate {
			return ErrBadSnapshot
		}

		if binding.FloatingPort == 0 {
			if binding.Switched {
				return ErrBadSnapshot
			}
		} else {
			if !binding.Switched || !binding.Translated {
				return ErrBadSnapshot
			}
			if !portInFloatingRange(binding.FloatingPort, snapshot.Config) {
				return ErrBadSnapshot
			}
			if binding.FloatingPort == binding.Local.Port {
				return ErrBadSnapshot
			}
			if err := validateAddressPair(binding.ObservedLocal); err != nil {
				return ErrBadSnapshot
			}
			if err := validateAddressPair(binding.ObservedRemote); err != nil {
				return ErrBadSnapshot
			}
			if binding.Digest == "" {
				return ErrBadSnapshot
			}
			if ownerID, occupied := portOwners[binding.FloatingPort]; occupied && ownerID != binding.TunnelID {
				return ErrBadSnapshot
			}
			portOwners[binding.FloatingPort] = binding.TunnelID
		}

		tunnels[binding.TunnelID] = &tunnelState{binding: binding}
	}

	for port, tunnelID := range snapshot.PortOwners {
		if !portInFloatingRange(port, snapshot.Config) {
			return ErrBadSnapshot
		}
		state, exists := tunnels[tunnelID]
		if !exists || state.binding.FloatingPort != port || !state.binding.Switched {
			return ErrBadSnapshot
		}
		if ownerID, exists := portOwners[port]; !exists || ownerID != tunnelID {
			return ErrBadSnapshot
		}
	}
	if len(portOwners) != len(snapshot.PortOwners) ||
		snapshot.Stats.Tunnels != len(tunnels) ||
		snapshot.Stats.FloatingBindings != len(portOwners) {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = snapshot.Config
	b.tunnels = tunnels
	b.portOwners = portOwners
	b.stats = snapshot.Stats
	return nil
}
