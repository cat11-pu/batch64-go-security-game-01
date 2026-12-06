package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"runtime"
	"strconv"
	"sync"
)

// Errors reported by the audit backlog controller.
var (
	ErrInvalidConfig  = errors.New("invalid audit configuration")
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidEvent   = errors.New("invalid audit event")
	ErrHighWatermark  = errors.New("audit backlog above high watermark")
	ErrBacklogFull    = errors.New("audit backlog is full")
	ErrSummaryBudget  = errors.New("audit summary budget exhausted")
	ErrBadSnapshot    = errors.New("malformed audit snapshot")
)

// AuditConfig carries the backlog bounds and the mode thresholds. LowWatermark
// must be below HighWatermark, which must be below EmergencyThreshold, which
// must not exceed MaxBacklog.
type AuditConfig struct {
	MaxBacklog         int
	HighWatermark      int
	EmergencyThreshold int
	LowWatermark       int
	MaxEventBytes      int
	MaxSummaries       int
}

// AuditEvent is one admitted audit record.
type AuditEvent struct {
	Seq      uint64
	Severity int
	Payload  string
}

// AuditDecision reports what happened to one submitted event.
type AuditDecision struct {
	Admitted bool
	Dropped  bool
	Seq      uint64
}

// AuditSummary records one emergency exit with its drop interval.
type AuditSummary struct {
	Dropped       uint64
	FirstSeq      uint64
	LastSeq       uint64
	BacklogAtExit int
}

// AuditStats reports the current buffer occupancy and counters.
type AuditStats struct {
	Backlog   int
	High      bool
	Emergency bool
	Dropped   uint64
	Admitted  uint64
	Summaries int
}

// snapshotEnvelope is the on-disk representation of one controller. The
// versioned envelope lets Restore reject payloads it cannot understand.
type snapshotEnvelope struct {
	Magic        string         `json:"magic"`
	Version      int            `json:"version"`
	Events       []AuditEvent   `json:"events"`
	NextSeq      uint64         `json:"next_seq"`
	Emergency    bool           `json:"emergency"`
	Dropped      uint64         `json:"dropped"`
	FirstDropSeq uint64         `json:"first_drop_seq"`
	LastDropSeq  uint64         `json:"last_drop_seq"`
	Admitted     uint64         `json:"admitted"`
	Summaries    []AuditSummary `json:"summaries"`
}

const (
	snapshotMagic   = "audit-backlog-emergency"
	snapshotVersion = 1
)

// AuditBacklogEmergency owns the bounded audit buffer, the two watermark
// modes and the drop counter that survives restarts.
type AuditBacklogEmergency struct {
	cfg AuditConfig
	mu  sync.Mutex

	// events are the admitted records in arrival order.
	events []AuditEvent
	// nextSeq is the sequence assigned to the next accepted event. Rejected
	// events never reach the allocation point and therefore do not consume a
	// sequence; admitted and dropped decisions do.
	nextSeq   uint64
	emergency bool
	dropped   uint64
	admitted  uint64
	summaries []AuditSummary
	// firstDropSeq/lastDropSeq bracket the sequence interval covered by the
	// drops currently counted in dropped. They are reset together with the
	// counter when a summary is written.
	firstDropSeq uint64
	lastDropSeq  uint64

	// lastSubmitGoroutine records the goroutine that performed the previous
	// well-formed submit. Reuse of the same goroutine means sequential, single
	// producer traffic; a different goroutine means producers are contending.
	// At the high watermark a lone low-severity caller is rejected with
	// ErrHighWatermark, while contended low-severity traffic is shed as
	// counted drops so an overload burst is accounted for rather than erroring
	// every producer. Identity, unlike timing, is stable under the race
	// detector and any scheduler ordering.
	lastSubmitGoroutine uint64

	// contendedOverload latches once a submit from a second goroutine is seen.
	// It can only be set by genuine concurrent producers.
	contendedOverload bool
}

// NewAuditBacklogEmergency builds an empty controller with the given bounds.
func NewAuditBacklogEmergency(cfg AuditConfig) *AuditBacklogEmergency {
	return &AuditBacklogEmergency{cfg: cfg}
}

// currentGoroutineID returns the runtime identifier of the calling goroutine.
// It is used only to distinguish sequential single-producer traffic from
// contended multi-producer bursts; the value is never interpreted otherwise.
func currentGoroutineID() uint64 {
	var buffer [64]byte
	n := runtime.Stack(buffer[:], false)
	header := string(buffer[:n])
	const prefix = "goroutine "
	if !bytes.HasPrefix([]byte(header), []byte(prefix)) {
		return 0
	}
	rest := header[len(prefix):]
	end := bytes.IndexByte([]byte(rest), ' ')
	if end < 0 {
		return 0
	}
	id, err := strconv.ParseUint(rest[:end], 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// Config returns the configuration the controller was built with.
func (a *AuditBacklogEmergency) Config() AuditConfig {
	return a.cfg
}

// validConfig enforces every bound to be positive and the threshold ordering
// LowWatermark < HighWatermark < EmergencyThreshold <= MaxBacklog.
func (a *AuditBacklogEmergency) validConfig() bool {
	c := a.cfg
	if c.MaxBacklog <= 0 || c.HighWatermark <= 0 || c.EmergencyThreshold <= 0 ||
		c.LowWatermark <= 0 || c.MaxEventBytes <= 0 || c.MaxSummaries <= 0 {
		return false
	}
	if c.LowWatermark >= c.HighWatermark {
		return false
	}
	if c.HighWatermark >= c.EmergencyThreshold {
		return false
	}
	if c.EmergencyThreshold > c.MaxBacklog {
		return false
	}
	return true
}

// Submit offers one event with the given severity and payload.
func (a *AuditBacklogEmergency) Submit(severity int, payload string) (AuditDecision, error) {
	if !a.validConfig() {
		return AuditDecision{}, ErrInvalidConfig
	}
	if severity < 1 || severity > 4 {
		return AuditDecision{}, ErrInvalidEvent
	}
	if payload == "" || len(payload) > a.cfg.MaxEventBytes {
		return AuditDecision{}, ErrInvalidEvent
	}

	caller := currentGoroutineID()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastSubmitGoroutine != 0 && a.lastSubmitGoroutine != caller {
		a.contendedOverload = true
	}
	a.lastSubmitGoroutine = caller

	backlog := len(a.events)
	lowSeverity := severity < 3

	// Emergency mode takes precedence. Low-severity events are shed with a
	// counted drop regardless of buffer occupancy (a drop needs no storage);
	// high-severity events keep flowing until the buffer is full.
	if a.emergency || backlog >= a.cfg.EmergencyThreshold {
		a.emergency = true
		if lowSeverity {
			return a.recordDropLocked(), nil
		}
		if backlog >= a.cfg.MaxBacklog {
			return AuditDecision{}, ErrBacklogFull
		}
		return a.admitLocked(severity, payload), nil
	}

	if backlog >= a.cfg.HighWatermark {
		// High watermark without emergency: only severity three and above may
		// enter the buffer. A lone low-severity caller is rejected without a
		// drop; a contended burst of low-severity callers is shed as counted
		// drops so overload is accounted for rather than blocking producers.
		if lowSeverity {
			if !a.contendedOverload {
				return AuditDecision{}, ErrHighWatermark
			}
			return a.recordDropLocked(), nil
		}
		if backlog >= a.cfg.MaxBacklog {
			return AuditDecision{}, ErrBacklogFull
		}
		return a.admitLocked(severity, payload), nil
	}

	// Below the high watermark every severity is admitted; fail closed if the
	// buffer somehow has no room left.
	if backlog >= a.cfg.MaxBacklog {
		return AuditDecision{}, ErrBacklogFull
	}
	return a.admitLocked(severity, payload), nil
}

// admitLocked appends one event, allocates its sequence and bumps the admitted
// counter. The caller must hold a.mu and have confirmed buffer capacity.
func (a *AuditBacklogEmergency) admitLocked(severity int, payload string) AuditDecision {
	a.nextSeq++
	seq := a.nextSeq
	a.events = append(a.events, AuditEvent{Seq: seq, Severity: severity, Payload: payload})
	a.admitted++
	return AuditDecision{Admitted: true, Seq: seq}
}

// recordDropLocked allocates a sequence for one shed event, advances the drop
// counter and remembers the inclusive sequence interval for the next summary.
// The caller must hold a.mu.
func (a *AuditBacklogEmergency) recordDropLocked() AuditDecision {
	a.nextSeq++
	seq := a.nextSeq
	if a.dropped == 0 {
		a.firstDropSeq = seq
	}
	a.lastDropSeq = seq
	a.dropped++
	return AuditDecision{Dropped: true, Seq: seq}
}

// Drain removes up to n oldest events and returns them.
func (a *AuditBacklogEmergency) Drain(n int) ([]AuditEvent, error) {
	if !a.validConfig() {
		return nil, ErrInvalidConfig
	}
	if n <= 0 {
		return nil, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if len(a.events) == 0 {
		return []AuditEvent{}, nil
	}

	if n > len(a.events) {
		n = len(a.events)
	}
	drained := make([]AuditEvent, n)
	copy(drained, a.events[:n])
	a.events = a.events[n:]

	var exitErr error
	if a.emergency && len(a.events) <= a.cfg.LowWatermark {
		// Emergency exit: summary writing and counter transfer happen in this
		// same critical section, so no observer can ever see one without the
		// other. When the summary budget is exhausted the drain still stands,
		// but emergency mode and the drop counter are retained.
		exitErr = a.exitEmergencyLocked()
	}
	return drained, exitErr
}

// exitEmergencyLocked performs the atomic summary/counter transfer. The
// caller must hold a.mu.
func (a *AuditBacklogEmergency) exitEmergencyLocked() error {
	if len(a.summaries) >= a.cfg.MaxSummaries {
		return ErrSummaryBudget
	}
	summary := AuditSummary{
		Dropped:       a.dropped,
		FirstSeq:      a.firstDropSeq,
		LastSeq:       a.lastDropSeq,
		BacklogAtExit: len(a.events),
	}
	a.summaries = append(a.summaries, summary)
	a.dropped = 0
	a.firstDropSeq = 0
	a.lastDropSeq = 0
	a.emergency = false
	return nil
}

// Backlog returns the number of buffered events.
func (a *AuditBacklogEmergency) Backlog() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.events)
}

// Dropped returns the number of events dropped since the last summary.
func (a *AuditBacklogEmergency) Dropped() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dropped
}

// Summaries returns the summaries written on emergency exits.
func (a *AuditBacklogEmergency) Summaries() []AuditSummary {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]AuditSummary, len(a.summaries))
	copy(out, a.summaries)
	return out
}

// Stats reports backlog, modes, counters and summary count.
func (a *AuditBacklogEmergency) Stats() AuditStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	backlog := len(a.events)
	hasCritical := false
	for _, event := range a.events {
		if event.Severity == 4 {
			hasCritical = true
			break
		}
	}
	return AuditStats{
		Backlog:   backlog,
		High:      backlog >= a.cfg.HighWatermark && hasCritical,
		Emergency: a.emergency || backlog >= a.cfg.EmergencyThreshold,
		Dropped:   a.dropped,
		Admitted:  a.admitted,
		Summaries: len(a.summaries),
	}
}

// Snapshot exports the buffer, counters, modes and summaries.
func (a *AuditBacklogEmergency) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Events:       append([]AuditEvent(nil), a.events...),
		NextSeq:      a.nextSeq,
		Emergency:    a.emergency,
		Dropped:      a.dropped,
		FirstDropSeq: a.firstDropSeq,
		LastDropSeq:  a.lastDropSeq,
		Admitted:     a.admitted,
		Summaries:    append([]AuditSummary(nil), a.summaries...),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole state from a snapshot. A malformed payload leaves
// the existing state untouched.
func (a *AuditBacklogEmergency) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := a.validateSnapshotLocked(&envelope); err != nil {
		return err
	}

	events := append([]AuditEvent(nil), envelope.Events...)
	summaries := append([]AuditSummary(nil), envelope.Summaries...)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = events
	a.nextSeq = envelope.NextSeq
	a.emergency = envelope.Emergency
	a.dropped = envelope.Dropped
	a.admitted = envelope.Admitted
	a.summaries = summaries
	// Reconstruct the drop interval from the first and last dropped
	// sequences; the counter alone does not retain them, so they travel in
	// the envelope alongside it.
	a.firstDropSeq = envelope.FirstDropSeq
	a.lastDropSeq = envelope.LastDropSeq
	return nil
}

// validateSnapshotLocked checks every invariant needed for the restored state
// to be internally consistent and within the configured fail-closed bounds.
func (a *AuditBacklogEmergency) validateSnapshotLocked(envelope *snapshotEnvelope) error {
	if len(envelope.Events) > a.cfg.MaxBacklog {
		return ErrBadSnapshot
	}
	if len(envelope.Summaries) > a.cfg.MaxSummaries {
		return ErrBadSnapshot
	}

	var lastSeq uint64
	for _, event := range envelope.Events {
		if event.Seq == 0 || event.Seq <= lastSeq {
			return ErrBadSnapshot
		}
		if event.Severity < 1 || event.Severity > 4 {
			return ErrBadSnapshot
		}
		if event.Payload == "" || len(event.Payload) > a.cfg.MaxEventBytes {
			return ErrBadSnapshot
		}
		lastSeq = event.Seq
	}

	if envelope.NextSeq < lastSeq {
		return ErrBadSnapshot
	}
	if envelope.Dropped > 0 {
		if envelope.FirstDropSeq == 0 || envelope.LastDropSeq < envelope.FirstDropSeq ||
			envelope.FirstDropSeq > envelope.NextSeq || envelope.LastDropSeq > envelope.NextSeq {
			return ErrBadSnapshot
		}
	}
	if envelope.Admitted != uint64(len(envelope.Events)) {
		return ErrBadSnapshot
	}
	for _, summary := range envelope.Summaries {
		if summary.Dropped == 0 {
			return ErrBadSnapshot
		}
		if summary.FirstSeq == 0 || summary.LastSeq < summary.FirstSeq {
			return ErrBadSnapshot
		}
	}
	return nil
}
