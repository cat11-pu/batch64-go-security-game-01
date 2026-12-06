package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// AuditBacklogEmergency owns the bounded audit buffer, the two watermark
// modes and the drop counter that survives restarts.
type AuditBacklogEmergency struct {
	cfg AuditConfig
	mu  sync.Mutex
}

// NewAuditBacklogEmergency builds an empty controller with the given bounds.
func NewAuditBacklogEmergency(cfg AuditConfig) *AuditBacklogEmergency {
	return &AuditBacklogEmergency{cfg: cfg}
}

// Config returns the configuration the controller was built with.
func (a *AuditBacklogEmergency) Config() AuditConfig {
	return a.cfg
}

// Submit offers one event with the given severity and payload.
func (a *AuditBacklogEmergency) Submit(severity int, payload string) (AuditDecision, error) {
	return AuditDecision{}, errNotImplemented
}

// Drain removes up to n oldest events and returns them.
func (a *AuditBacklogEmergency) Drain(n int) ([]AuditEvent, error) {
	return nil, errNotImplemented
}

// Backlog returns the number of buffered events.
func (a *AuditBacklogEmergency) Backlog() int {
	return 0
}

// Dropped returns the number of events dropped since the last summary.
func (a *AuditBacklogEmergency) Dropped() uint64 {
	return 0
}

// Summaries returns the summaries written on emergency exits.
func (a *AuditBacklogEmergency) Summaries() []AuditSummary {
	return nil
}

// Stats reports backlog, modes, counters and summary count.
func (a *AuditBacklogEmergency) Stats() AuditStats {
	return AuditStats{}
}

// Snapshot exports the buffer, counters, modes and summaries.
func (a *AuditBacklogEmergency) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state from a snapshot.
func (a *AuditBacklogEmergency) Restore(data []byte) error {
	return errNotImplemented
}
