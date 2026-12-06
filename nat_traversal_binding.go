package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// NewNatTraversalBinding validates the floating port range and returns an empty
// binding table.
func NewNatTraversalBinding(cfg NatConfig) (*NatTraversalBinding, error) {
	return &NatTraversalBinding{cfg: cfg}, nil
}

// Config returns the floating port range the table was built with.
func (b *NatTraversalBinding) Config() NatConfig {
	return NatConfig{}
}

// ProbeDigest computes the digest that covers both address pairs.
func (b *NatTraversalBinding) ProbeDigest(local, remote AddressPair) (string, error) {
	return "", errNotImplemented
}

// Establish records the negotiated address pair of one tunnel.
func (b *NatTraversalBinding) Establish(tunnelID string, local, remote AddressPair) (TunnelBinding, error) {
	return TunnelBinding{}, errNotImplemented
}

// Binding returns the current binding of one tunnel.
func (b *NatTraversalBinding) Binding(tunnelID string) (TunnelBinding, bool) {
	return TunnelBinding{}, false
}

// ApplyProbe validates a peer supplied digest for an observed address pair.
func (b *NatTraversalBinding) ApplyProbe(tunnelID string, local, remote AddressPair, digest string) (ProbeResult, error) {
	return ProbeResult{}, errNotImplemented
}

// BindFloating binds one floating port to a tunnel whose addresses changed.
func (b *NatTraversalBinding) BindFloating(tunnelID string, port int) (TunnelBinding, error) {
	return TunnelBinding{}, errNotImplemented
}

// Accept admits one packet that arrived on a port for a tunnel.
func (b *NatTraversalBinding) Accept(tunnelID string, port int) error {
	return errNotImplemented
}

// Stats reports tunnel, probe and packet counters.
func (b *NatTraversalBinding) Stats() NatStats {
	return NatStats{}
}

// Snapshot exports tunnels, floating port ownership and counters.
func (b *NatTraversalBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binding table from a snapshot.
func (b *NatTraversalBinding) Restore(data []byte) error {
	return errNotImplemented
}
