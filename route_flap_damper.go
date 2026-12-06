package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while recording route events and restoring damper state.
var (
	ErrInvalidConfig  = errors.New("invalid damper configuration")
	ErrInvalidRequest = errors.New("invalid route event")
	ErrUnknownPeer    = errors.New("peer is not known")
	ErrBadSnapshot    = errors.New("malformed damper snapshot")
)

// FlapEvent is one route event reported for a prefix and peer.
type FlapEvent int

const (
	EventUnknown FlapEvent = iota
	EventWithdraw
	EventAttributeChange
	EventAnnounce
)

// DamperConfig bounds the penalty, the suppression thresholds, the decay rate
// and the penalty added by one withdrawal or attribute change.
type DamperConfig struct {
	MaxPenalty     float64
	SuppressAbove  float64
	ReuseBelow     float64
	DecayPerSecond float64
	PenaltyPerFlap float64
}

// RouteState is the state of one prefix and peer after an event.
type RouteState struct {
	Prefix       string
	Peer         string
	Penalty      float64
	Suppressed   bool
	Announceable bool
}

// RouteStatus is a point in time view of one tracked route.
type RouteStatus struct {
	Prefix     string
	Peer       string
	Penalty    float64
	Suppressed bool
	UpdatedAt  time.Time
}

// DamperStats counts tracked routes, suppressed routes and event outcomes.
type DamperStats struct {
	Routes     int
	Suppressed int
	Penalties  int
	Coalesced  int
	PeerResets int
}

const (
	snapshotMagic   = "GSB-BATCH64-SAFETY-NET-03\n"
	snapshotVersion = 1
)

// RouteFlapDamper keeps one decaying penalty record per prefix and peer.
//
// Every record owns an independent penalty budget. Penalty decays linearly
// with elapsed time; suppression is entered only when the penalty reaches
// SuppressAbove and left only after it decays strictly below ReuseBelow,
// which gives the hysteresis band between the two thresholds. All exported
// methods are safe for concurrent use.
type RouteFlapDamper struct {
	mu      sync.Mutex
	cfg     DamperConfig
	now     time.Time
	records map[routeKey]*routeRecord
	stats   DamperStats
}

type routeKey struct {
	prefix string
	peer   string
}

type routeRecord struct {
	prefix      string
	peer        string
	penalty     float64
	lastUpdate  time.Time
	lastEventAt time.Time
	lastEvent   FlapEvent
	suppressed  bool
}

// snapshotRecord is the serializable form of one routeRecord.
type snapshotRecord struct {
	Prefix      string    `json:"prefix"`
	Peer        string    `json:"peer"`
	Penalty     float64   `json:"penalty"`
	LastUpdate  time.Time `json:"last_update"`
	LastEventAt time.Time `json:"last_event_at"`
	LastEvent   FlapEvent `json:"last_event"`
	Suppressed  bool      `json:"suppressed"`
}

// snapshotEnvelope is the full round-trip payload of a RouteFlapDamper.
type snapshotEnvelope struct {
	Version int              `json:"version"`
	Now     time.Time        `json:"now"`
	Config  DamperConfig     `json:"config"`
	Stats   DamperStats      `json:"stats"`
	Records []snapshotRecord `json:"records"`
}

func finitePositive(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
}

func validateConfig(cfg DamperConfig) error {
	switch {
	case !finitePositive(cfg.MaxPenalty):
		return fmt.Errorf("%w: MaxPenalty must be greater than zero", ErrInvalidConfig)
	case !finitePositive(cfg.ReuseBelow):
		return fmt.Errorf("%w: ReuseBelow must be greater than zero", ErrInvalidConfig)
	case !finitePositive(cfg.SuppressAbove):
		return fmt.Errorf("%w: SuppressAbove must be greater than zero", ErrInvalidConfig)
	case cfg.ReuseBelow >= cfg.SuppressAbove:
		return fmt.Errorf("%w: ReuseBelow must be strictly less than SuppressAbove", ErrInvalidConfig)
	case cfg.SuppressAbove > cfg.MaxPenalty:
		return fmt.Errorf("%w: SuppressAbove must not exceed MaxPenalty", ErrInvalidConfig)
	case !finitePositive(cfg.DecayPerSecond):
		return fmt.Errorf("%w: DecayPerSecond must be greater than zero", ErrInvalidConfig)
	case !finitePositive(cfg.PenaltyPerFlap):
		return fmt.Errorf("%w: PenaltyPerFlap must be greater than zero", ErrInvalidConfig)
	default:
		return nil
	}
}

// NewRouteFlapDamper validates the configuration and returns an empty damper.
func NewRouteFlapDamper(cfg DamperConfig) (*RouteFlapDamper, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &RouteFlapDamper{
		cfg:     cfg,
		now:     time.Now(),
		records: make(map[routeKey]*routeRecord),
	}, nil
}

// Config returns the limits the damper was built with.
func (d *RouteFlapDamper) Config() DamperConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// SetNow moves the module clock used for decay and event timestamps.
func (d *RouteFlapDamper) SetNow(now time.Time) {
	d.mu.Lock()
	d.now = now
	d.mu.Unlock()
}

// clockLocked returns the injected clock, falling back to wall time when the
// clock has never been set. The caller must hold d.mu.
func (d *RouteFlapDamper) clockLocked() time.Time {
	if d.now.IsZero() {
		return time.Now()
	}
	return d.now
}

// decayLocked applies linear time decay to one record since its last checkpoint
// and then runs the hysteretic suppression state machine. Penalty is never
// negative. The caller must hold d.mu.
func (r *routeRecord) decayLocked(cfg DamperConfig, now time.Time) {
	if elapsed := now.Sub(r.lastUpdate); elapsed > 0 {
		r.penalty -= elapsed.Seconds() * cfg.DecayPerSecond
		if r.penalty < 0 {
			r.penalty = 0
		}
		r.lastUpdate = now
	}
	r.applyThresholdsLocked(cfg)
}

// applyThresholdsLocked is the only place suppression is entered or cleared:
// reaching or crossing SuppressAbove enters suppression; decaying strictly
// below ReuseBelow clears it. Inside the band the current state is held.
// The caller must hold d.mu.
func (r *routeRecord) applyThresholdsLocked(cfg DamperConfig) {
	switch {
	case r.suppressed && r.penalty < cfg.ReuseBelow:
		r.suppressed = false
	case !r.suppressed && r.penalty >= cfg.SuppressAbove:
		r.suppressed = true
	}
}

// addPenaltyLocked adds one flap penalty and truncates the result to the
// configured upper budget instead of wrapping or growing without bound.
// The caller must hold d.mu.
func (r *routeRecord) addPenaltyLocked(cfg DamperConfig) {
	r.penalty += cfg.PenaltyPerFlap
	if r.penalty > cfg.MaxPenalty {
		r.penalty = cfg.MaxPenalty
	}
}

func validateEventRequest(prefix, peer string, event FlapEvent) error {
	if strings.TrimSpace(prefix) == "" {
		return fmt.Errorf("%w: prefix is blank", ErrInvalidRequest)
	}
	if strings.TrimSpace(peer) == "" {
		return fmt.Errorf("%w: peer is blank", ErrInvalidRequest)
	}
	switch event {
	case EventWithdraw, EventAttributeChange, EventAnnounce:
	default:
		return fmt.Errorf("%w: unknown event kind %d", ErrInvalidRequest, int(event))
	}
	return nil
}

func (d *RouteFlapDamper) stateLocked(record *routeRecord) RouteState {
	return RouteState{
		Prefix:       record.prefix,
		Peer:         record.peer,
		Penalty:      record.penalty,
		Suppressed:   record.suppressed,
		Announceable: !record.suppressed,
	}
}

// Observe records one event for a prefix and peer and returns the new state.
//
// Inputs are validated before any state is touched. The first announce event
// creates a zero-penalty record; a withdrawal or attribute change adds one
// PenaltyPerFlap. Identical event kinds for the same prefix and peer at the
// same clock instant are merged: exactly one penalty is counted and the rest
// increment Coalesced. The whole check-and-account sequence runs under one
// mutex so concurrent identical events can only ever score one penalty.
func (d *RouteFlapDamper) Observe(prefix, peer string, event FlapEvent) (RouteState, error) {
	if err := validateEventRequest(prefix, peer, event); err != nil {
		return RouteState{}, err
	}

	key := routeKey{prefix: prefix, peer: peer}

	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.clockLocked()
	record := d.records[key]
	if record == nil {
		record = &routeRecord{
			prefix:      prefix,
			peer:        peer,
			lastUpdate:  now,
			lastEventAt: now,
			lastEvent:   event,
		}
		d.records[key] = record
		d.stats.Routes = len(d.records)

		if event == EventWithdraw || event == EventAttributeChange {
			record.addPenaltyLocked(d.cfg)
			d.stats.Penalties++
		}
		record.applyThresholdsLocked(d.cfg)
		return d.stateLocked(record), nil
	}

	// Advance decay to the event instant before accounting for the event.
	record.decayLocked(d.cfg, now)

	// Same route, same event kind and same logical instant: merge the duplicate
	// instead of charging another penalty.
	if event == record.lastEvent && now.Equal(record.lastEventAt) {
		d.stats.Coalesced++
		return d.stateLocked(record), nil
	}

	record.lastEvent = event
	record.lastEventAt = now

	if event == EventWithdraw || event == EventAttributeChange {
		record.addPenaltyLocked(d.cfg)
		d.stats.Penalties++
	}
	record.applyThresholdsLocked(d.cfg)
	return d.stateLocked(record), nil
}

// Penalty returns the decayed penalty of one route. Unknown routes report 0.
func (d *RouteFlapDamper) Penalty(prefix, peer string) float64 {
	d.mu.Lock()
	defer d.mu.Unlock()

	record := d.records[routeKey{prefix: prefix, peer: peer}]
	if record == nil {
		return 0
	}
	record.decayLocked(d.cfg, d.clockLocked())
	return record.penalty
}

// Suppressed reports whether one route is currently suppressed. Unknown
// routes are not suppressed.
func (d *RouteFlapDamper) Suppressed(prefix, peer string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	record := d.records[routeKey{prefix: prefix, peer: peer}]
	if record == nil {
		return false
	}
	record.decayLocked(d.cfg, d.clockLocked())
	return record.suppressed
}

// ShouldAnnounce reports whether one route may be announced to its peer. It is
// false exactly while the route is suppressed. An unknown route has no
// penalty and is therefore announceable.
func (d *RouteFlapDamper) ShouldAnnounce(prefix, peer string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	record := d.records[routeKey{prefix: prefix, peer: peer}]
	if record == nil {
		return true
	}
	record.decayLocked(d.cfg, d.clockLocked())
	return !record.suppressed
}

// statsLocked advances every record to now and builds the counters. The
// caller must hold d.mu.
func (d *RouteFlapDamper) statsLocked(now time.Time) DamperStats {
	stats := d.stats
	stats.Routes = len(d.records)
	stats.Suppressed = 0
	for _, record := range d.records {
		record.decayLocked(d.cfg, now)
		if record.suppressed {
			stats.Suppressed++
		}
	}
	return stats
}

// Routes returns all tracked routes ordered by prefix and then peer. Each
// penalty and suppression flag is advanced to the current clock first.
func (d *RouteFlapDamper) Routes() []RouteStatus {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.clockLocked()
	routes := make([]RouteStatus, 0, len(d.records))
	for _, record := range d.records {
		record.decayLocked(d.cfg, now)
		routes = append(routes, RouteStatus{
			Prefix:     record.prefix,
			Peer:       record.peer,
			Penalty:    record.penalty,
			Suppressed: record.suppressed,
			UpdatedAt:  record.lastUpdate,
		})
	}
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Prefix != routes[j].Prefix {
			return routes[i].Prefix < routes[j].Prefix
		}
		return routes[i].Peer < routes[j].Peer
	})
	return routes
}

// MarkPeerReset records a peer session reset. Penalty records are retained and
// keep decaying on the clock; only the reset counter advances. A peer with no
// tracked route is unknown and returns ErrUnknownPeer without changing state.
func (d *RouteFlapDamper) MarkPeerReset(peer string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	for _, record := range d.records {
		if record.peer == peer {
			d.stats.PeerResets++
			return nil
		}
	}
	return fmt.Errorf("%w: no route tracked for peer %q", ErrUnknownPeer, peer)
}

// Stats reports tracked, suppressed and event counters after advancing decay
// on every record to the current clock.
func (d *RouteFlapDamper) Stats() DamperStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.statsLocked(d.clockLocked())
}

// Snapshot exports every route record, the clock and all counters as a
// versioned byte payload suitable for Restore.
func (d *RouteFlapDamper) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.clockLocked()
	stats := d.statsLocked(now)
	envelope := snapshotEnvelope{
		Version: snapshotVersion,
		Now:     now,
		Config:  d.cfg,
		Stats:   stats,
		Records: make([]snapshotRecord, 0, len(d.records)),
	}
	for _, record := range d.records {
		envelope.Records = append(envelope.Records, snapshotRecord{
			Prefix:      record.prefix,
			Peer:        record.peer,
			Penalty:     record.penalty,
			LastUpdate:  record.lastUpdate,
			LastEventAt: record.lastEventAt,
			LastEvent:   record.lastEvent,
			Suppressed:  record.suppressed,
		})
	}
	body, err := json.Marshal(&envelope)
	if err != nil {
		return nil, fmt.Errorf("marshal damper snapshot: %w", err)
	}
	payload := make([]byte, 0, len(snapshotMagic)+len(body))
	payload = append(payload, snapshotMagic...)
	payload = append(payload, body...)
	return payload, nil
}

// Restore replaces the whole damper state from a Snapshot payload. The
// payload is fully decoded and validated before the live state is touched,
// so a malformed snapshot leaves the running damper unchanged. Restored
// records keep their last-update timestamps and continue decaying against
// the receiver's clock.
func (d *RouteFlapDamper) Restore(data []byte) error {
	if len(data) <= len(snapshotMagic) || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return fmt.Errorf("%w: missing snapshot header", ErrBadSnapshot)
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data[len(snapshotMagic):], &envelope); err != nil {
		return fmt.Errorf("%w: invalid JSON payload: %v", ErrBadSnapshot, err)
	}
	if envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, envelope.Version)
	}
	if err := validateConfig(envelope.Config); err != nil {
		return fmt.Errorf("%w: snapshot config is invalid: %v", ErrBadSnapshot, err)
	}
	if envelope.Stats.Routes < 0 || envelope.Stats.Suppressed < 0 ||
		envelope.Stats.Penalties < 0 || envelope.Stats.Coalesced < 0 ||
		envelope.Stats.PeerResets < 0 {
		return fmt.Errorf("%w: snapshot counters must not be negative", ErrBadSnapshot)
	}

	records := make(map[routeKey]*routeRecord, len(envelope.Records))
	for index, item := range envelope.Records {
		if strings.TrimSpace(item.Prefix) == "" || strings.TrimSpace(item.Peer) == "" {
			return fmt.Errorf("%w: record %d has a blank identity", ErrBadSnapshot, index)
		}
		if !finitePositive(item.Penalty) && item.Penalty != 0 {
			return fmt.Errorf("%w: record %d has an invalid penalty", ErrBadSnapshot, index)
		}
		if item.Penalty < 0 {
			return fmt.Errorf("%w: record %d has a negative penalty", ErrBadSnapshot, index)
		}
		if item.LastUpdate.IsZero() || item.LastEventAt.IsZero() {
			return fmt.Errorf("%w: record %d is missing timestamps", ErrBadSnapshot, index)
		}
		if item.LastEvent < EventUnknown || item.LastEvent > EventAnnounce {
			return fmt.Errorf("%w: record %d has an unknown event kind", ErrBadSnapshot, index)
		}
		key := routeKey{prefix: item.Prefix, peer: item.Peer}
		if _, exists := records[key]; exists {
			return fmt.Errorf("%w: duplicate record for %s/%s", ErrBadSnapshot, item.Prefix, item.Peer)
		}
		records[key] = &routeRecord{
			prefix:      item.Prefix,
			peer:        item.Peer,
			penalty:     item.Penalty,
			lastUpdate:  item.LastUpdate,
			lastEventAt: item.LastEventAt,
			lastEvent:   item.LastEvent,
			suppressed:  item.Suppressed,
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.records = records
	d.stats = DamperStats{
		Routes:     len(records),
		Suppressed: envelope.Stats.Suppressed,
		Penalties:  envelope.Stats.Penalties,
		Coalesced:  envelope.Stats.Coalesced,
		PeerResets: envelope.Stats.PeerResets,
	}
	if !envelope.Now.IsZero() {
		d.now = envelope.Now
	}

	// Reconcile suppression flags and penalties with the restored clock so
	// readers observe a consistent state immediately after Restore.
	now := d.clockLocked()
	for _, record := range d.records {
		record.decayLocked(d.cfg, now)
	}
	return nil
}
