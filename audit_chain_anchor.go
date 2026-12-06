package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"strings"
	"sync"
)

// Errors reported while appending records, sealing segments, advancing
// anchors, exporting verification windows and restoring snapshots.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrRecordTooLarge  = errors.New("record payload exceeds the configured limit")
	ErrSegmentLimit    = errors.New("segment count limit reached")
	ErrSegmentFull     = errors.New("open segment is full and must be sealed")
	ErrSegmentNotFound = errors.New("segment not found")
	ErrSegmentSealed   = errors.New("segment is already sealed")
	ErrAnchorUnsealed  = errors.New("anchor position is not the last record of a sealed segment")
	ErrAnchorRegress   = errors.New("anchor must advance to a later position")
	ErrTruncated       = errors.New("chain position is beyond the recorded head")
	ErrWindowTooWide   = errors.New("export window spans too many segments")
	ErrChainMismatch   = errors.New("chain hash or link mismatch")
	ErrBadSnapshot     = errors.New("malformed chain snapshot")
)

// ChainConfig carries the segment sizing, payload bound, segment cap,
// verification window span and hash domain key.
type ChainConfig struct {
	SegmentSize    int
	MaxRecordSize  int
	MaxSegments    int
	WindowSegments int
	HashKey        string
}

// ChainPosition addresses one record by segment index and in-segment offset.
type ChainPosition struct {
	Segment int
	Offset  int
}

// LogEntry is one record submitted for append.
type LogEntry struct {
	Kind    string
	Payload []byte
}

// RecordRef is the stored position and hash of one appended record.
type RecordRef struct {
	Segment int
	Offset  int
	Hash    string
}

// StoredRecord is one exported record together with its link fields.
type StoredRecord struct {
	Segment  int
	Offset   int
	Kind     string
	Payload  []byte
	PrevHash string
	Hash     string
}

// SegmentInfo describes one segment, its seal state and its digest.
type SegmentInfo struct {
	Index       int
	Records     int
	Sealed      bool
	HeadHash    string
	SegmentHash string
}

// Anchor is one monotonic chain anchor over a sealed segment boundary.
type Anchor struct {
	Generation int
	Position   ChainPosition
	ChainHash  string
}

// VerifyReport is the outcome of one offline window verification.
type VerifyReport struct {
	Records int
	Valid   bool
}

// ChainStats reports the recorded segments, records, anchors and counters.
type ChainStats struct {
	Segments int
	Records  int
	Sealed   int
	Anchors  int
	Appended int
	Rejected int
}

const (
	recordDomainTag  = "gsb/batch64-go-safety-other-01:record:v1"
	segmentDomainTag = "gsb/batch64-go-safety-other-01:segment:v1"
	snapshotMagic    = "gsb/batch64-go-safety-other-01:snapshot:v1"
	snapshotVersion  = 1
)

// zeroHash is the predecessor of the very first record of the whole chain.
var zeroHash = strings.Repeat("0", 64)

// storedRecord is the internal append-only chain node.
type storedRecord struct {
	Segment  int
	Offset   int
	Kind     string
	Payload  []byte
	PrevHash string
	Hash     string
}

// segmentState is one fixed-capacity segment of the chain.
type segmentState struct {
	Index   int
	Records []*storedRecord
	Sealed  bool
}

// snapshotRecord is the on-disk/on-wire representation of one record.
type snapshotRecord struct {
	Segment  int    `json:"segment"`
	Offset   int    `json:"offset"`
	Kind     string `json:"kind"`
	Payload  []byte `json:"payload"`
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
}

// snapshotSegment is the serialized representation of one segment.
type snapshotSegment struct {
	Index       int              `json:"index"`
	Sealed      bool             `json:"sealed"`
	HeadHash    string           `json:"head_hash"`
	SegmentHash string           `json:"segment_hash"`
	Records     []snapshotRecord `json:"records"`
}

// snapshotData is the self-contained chain snapshot envelope.
type snapshotData struct {
	Magic     string            `json:"magic"`
	Version   int               `json:"version"`
	Config    ChainConfig       `json:"config"`
	Segments  []snapshotSegment `json:"segments"`
	HasAnchor bool              `json:"has_anchor"`
	Anchor    *Anchor           `json:"anchor,omitempty"`
	Appended  int               `json:"appended"`
	Rejected  int               `json:"rejected"`
}

// AuditChainAnchor owns the append-only segmented hash chain and the current
// anchor over its sealed prefix. All state transitions happen under mu so that
// position allocation, record placement and chain-tail hashing are one
// atomic step.
type AuditChainAnchor struct {
	cfg       ChainConfig
	mu        sync.Mutex
	segments  []*segmentState
	anchor    Anchor
	hasAnchor bool
	appended  int
	rejected  int
}

// NewAuditChainAnchor builds an empty chain with the given configuration.
func NewAuditChainAnchor(cfg ChainConfig) *AuditChainAnchor {
	return &AuditChainAnchor{cfg: cfg}
}

// Config returns the configuration the chain was built with.
func (a *AuditChainAnchor) Config() ChainConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// configValid reports whether every capped dimension is positive and the
// hash domain key is present.
func configValid(cfg ChainConfig) bool {
	return cfg.SegmentSize > 0 &&
		cfg.MaxRecordSize > 0 &&
		cfg.MaxSegments > 0 &&
		cfg.WindowSegments > 0 &&
		cfg.HashKey != ""
}

// writeFramed writes a length-prefixed field so that the hash preimage is
// unambiguous regardless of field contents.
func writeFramed(h hash.Hash, field []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(field)))
	h.Write(length[:])
	h.Write(field)
}

// writeIntField writes one integer as a fixed-width big-endian field.
func writeIntField(h hash.Hash, value int) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(value))
	h.Write(encoded[:])
}

// computeRecordHash recomputes a record hash from the domain key, segment,
// offset, predecessor hash, kind and payload.
func computeRecordHash(hashKey string, segment, offset int, prevHash, kind string, payload []byte) string {
	h := sha256.New()
	writeFramed(h, []byte(recordDomainTag))
	writeFramed(h, []byte(hashKey))
	writeIntField(h, segment)
	writeIntField(h, offset)
	writeFramed(h, []byte(prevHash))
	writeFramed(h, []byte(kind))
	writeFramed(h, payload)
	return hex.EncodeToString(h.Sum(nil))
}

// computeSegmentHash derives the segment digest from its domain key, index
// and the ordered hashes of its records.
func computeSegmentHash(hashKey string, index int, records []*storedRecord) string {
	h := sha256.New()
	writeFramed(h, []byte(segmentDomainTag))
	writeFramed(h, []byte(hashKey))
	writeIntField(h, index)
	writeIntField(h, len(records))
	for _, record := range records {
		writeFramed(h, []byte(record.Hash))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// totalRecordsLocked returns the number of placed records across segments.
func (a *AuditChainAnchor) totalRecordsLocked() int {
	total := 0
	for _, segment := range a.segments {
		total += len(segment.Records)
	}
	return total
}

// lastRecordLocked returns the current chain-tail record, or nil for an empty
// chain.
func (a *AuditChainAnchor) lastRecordLocked() *storedRecord {
	for i := len(a.segments) - 1; i >= 0; i-- {
		if records := a.segments[i].Records; len(records) > 0 {
			return records[len(records)-1]
		}
	}
	return nil
}

// absoluteIndexLocked maps a positioned record to its global ordinal in the
// append-only chain. It reports false when the position is not a placed record.
func (a *AuditChainAnchor) absoluteIndexLocked(pos ChainPosition) (int, bool) {
	if pos.Segment < 0 || pos.Segment >= len(a.segments) {
		return 0, false
	}
	segment := a.segments[pos.Segment]
	if pos.Offset < 0 || pos.Offset >= len(segment.Records) {
		return 0, false
	}
	absolute := pos.Offset
	for i := 0; i < pos.Segment; i++ {
		absolute += len(a.segments[i].Records)
	}
	return absolute, true
}

// segmentInfoLocked builds the public description of one segment.
func (a *AuditChainAnchor) segmentInfoLocked(segment *segmentState) SegmentInfo {
	info := SegmentInfo{
		Index:   segment.Index,
		Records: len(segment.Records),
		Sealed:  segment.Sealed,
	}
	if records := segment.Records; len(records) > 0 {
		info.HeadHash = records[len(records)-1].Hash
		info.SegmentHash = computeSegmentHash(a.cfg.HashKey, segment.Index, records)
	}
	return info
}

// Append stores one record at the next position of the open segment. Position
// allocation, predecessor selection, hash computation and chain-tail update
// happen in a single critical section, so concurrent callers never share a
// position or a tail.
func (a *AuditChainAnchor) Append(entry LogEntry) (RecordRef, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configValid(a.cfg) {
		a.rejected++
		return RecordRef{}, ErrInvalidRequest
	}
	if entry.Kind == "" || len(entry.Payload) == 0 {
		a.rejected++
		return RecordRef{}, ErrInvalidRequest
	}
	if len(entry.Payload) > a.cfg.MaxRecordSize {
		a.rejected++
		return RecordRef{}, ErrRecordTooLarge
	}

	segment, err := a.appendSegmentLocked()
	if err != nil {
		a.rejected++
		return RecordRef{}, err
	}
	offset := len(segment.Records)
	if offset >= a.cfg.SegmentSize {
		a.rejected++
		return RecordRef{}, ErrSegmentFull
	}

	prevHash := zeroHash
	if tail := a.lastRecordLocked(); tail != nil {
		prevHash = tail.Hash
	}

	record := &storedRecord{
		Segment:  segment.Index,
		Offset:   offset,
		Kind:     entry.Kind,
		Payload:  append([]byte(nil), entry.Payload...),
		PrevHash: prevHash,
	}
	record.Hash = computeRecordHash(
		a.cfg.HashKey, record.Segment, record.Offset, record.PrevHash,
		record.Kind, record.Payload,
	)

	segment.Records = append(segment.Records, record)
	a.appended++

	return RecordRef{Segment: record.Segment, Offset: record.Offset, Hash: record.Hash}, nil
}

// appendSegmentLocked returns the segment that should receive the next record,
// creating the next segment only when the trailing segment is sealed and the
// segment cap allows it.
func (a *AuditChainAnchor) appendSegmentLocked() (*segmentState, error) {
	if len(a.segments) == 0 {
		if len(a.segments) >= a.cfg.MaxSegments {
			return nil, ErrSegmentLimit
		}
		segment := &segmentState{Index: 0}
		a.segments = append(a.segments, segment)
		return segment, nil
	}

	last := a.segments[len(a.segments)-1]
	if !last.Sealed {
		return last, nil
	}

	if len(a.segments) >= a.cfg.MaxSegments {
		return nil, ErrSegmentLimit
	}
	segment := &segmentState{Index: len(a.segments)}
	a.segments = append(a.segments, segment)
	return segment, nil
}

// Seal closes the trailing open segment and returns its digest.
func (a *AuditChainAnchor) Seal(segment int) (SegmentInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configValid(a.cfg) {
		return SegmentInfo{}, ErrInvalidRequest
	}

	if segment < 0 {
		return SegmentInfo{}, ErrSegmentNotFound
	}

	if segment < len(a.segments) {
		target := a.segments[segment]
		if target.Sealed {
			return SegmentInfo{}, ErrSegmentSealed
		}
		if len(target.Records) == 0 {
			return SegmentInfo{}, ErrInvalidRequest
		}
		target.Sealed = true
		return a.segmentInfoLocked(target), nil
	}

	// Sealing index zero on a brand-new chain addresses the leading segment
	// that has not yet received a record: an empty segment.
	if segment == 0 && len(a.segments) == 0 {
		return SegmentInfo{}, ErrInvalidRequest
	}
	return SegmentInfo{}, ErrSegmentNotFound
}

// AdvanceAnchor moves the anchor forward to the last record of a sealed
// segment. The anchor generation is monotonic and only ever lands on a sealed
// segment tail.
func (a *AuditChainAnchor) AdvanceAnchor(pos ChainPosition) (Anchor, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configValid(a.cfg) {
		return Anchor{}, ErrInvalidRequest
	}

	absolute, placed := a.absoluteIndexLocked(pos)
	if !placed {
		return Anchor{}, ErrTruncated
	}

	if a.hasAnchor {
		currentAbsolute, currentPlaced := a.absoluteIndexLocked(a.anchor.Position)
		if currentPlaced && absolute <= currentAbsolute {
			return Anchor{}, ErrAnchorRegress
		}
	}

	segment := a.segments[pos.Segment]
	lastOffset := len(segment.Records) - 1
	if !segment.Sealed || pos.Offset != lastOffset {
		return Anchor{}, ErrAnchorUnsealed
	}

	record := segment.Records[pos.Offset]
	a.anchor = Anchor{
		Generation: a.anchor.Generation + 1,
		Position:   pos,
		ChainHash:  record.Hash,
	}
	a.hasAnchor = true
	return a.anchor, nil
}

// CurrentAnchor returns the current anchor when one has been advanced.
func (a *AuditChainAnchor) CurrentAnchor() (Anchor, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasAnchor {
		return Anchor{}, false
	}
	return a.anchor, true
}

// SegmentAt returns one segment description.
func (a *AuditChainAnchor) SegmentAt(index int) (SegmentInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if index < 0 || index >= len(a.segments) {
		return SegmentInfo{}, false
	}
	return a.segmentInfoLocked(a.segments[index]), true
}

// RecordAt returns the reference of one stored record.
func (a *AuditChainAnchor) RecordAt(segment, offset int) (RecordRef, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if segment < 0 || segment >= len(a.segments) {
		return RecordRef{}, false
	}
	target := a.segments[segment]
	if offset < 0 || offset >= len(target.Records) {
		return RecordRef{}, false
	}
	record := target.Records[offset]
	return RecordRef{Segment: record.Segment, Offset: record.Offset, Hash: record.Hash}, true
}

// ExportWindow copies a read-only record window for offline verification. The
// returned slice and payloads are independent copies.
func (a *AuditChainAnchor) ExportWindow(from, to ChainPosition) ([]StoredRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	fromAbsolute, fromOK := a.absoluteIndexLocked(from)
	toAbsolute, toOK := a.absoluteIndexLocked(to)
	if !fromOK || !toOK {
		return nil, ErrTruncated
	}
	if fromAbsolute > toAbsolute {
		return nil, ErrInvalidRequest
	}
	if to.Segment-from.Segment+1 > a.cfg.WindowSegments {
		return nil, ErrWindowTooWide
	}

	records := make([]StoredRecord, 0, toAbsolute-fromAbsolute+1)
	for segmentIndex := from.Segment; segmentIndex <= to.Segment; segmentIndex++ {
		segment := a.segments[segmentIndex]
		firstOffset := 0
		lastOffset := len(segment.Records) - 1
		if segmentIndex == from.Segment {
			firstOffset = from.Offset
		}
		if segmentIndex == to.Segment {
			lastOffset = to.Offset
		}
		for offset := firstOffset; offset <= lastOffset; offset++ {
			record := segment.Records[offset]
			records = append(records, StoredRecord{
				Segment:  record.Segment,
				Offset:   record.Offset,
				Kind:     record.Kind,
				Payload:  append([]byte(nil), record.Payload...),
				PrevHash: record.PrevHash,
				Hash:     record.Hash,
			})
		}
	}
	return records, nil
}

// VerifyRecords recomputes every hash and link of an exported window against
// the start and end anchors. It never mutates the chain.
func (a *AuditChainAnchor) VerifyRecords(records []StoredRecord, start, end Anchor) (VerifyReport, error) {
	a.mu.Lock()
	hashKey := a.cfg.HashKey
	configOK := configValid(a.cfg)
	a.mu.Unlock()

	if !configOK {
		return VerifyReport{}, ErrInvalidRequest
	}
	if end.Generation <= 0 || end.ChainHash == "" {
		return VerifyReport{}, ErrInvalidRequest
	}

	startZero := start.Generation == 0 && start.ChainHash == ""
	if !startZero && (start.Generation <= 0 || start.ChainHash == "") {
		return VerifyReport{}, ErrInvalidRequest
	}
	if len(records) == 0 {
		return VerifyReport{}, ErrTruncated
	}

	expectedPrev := zeroHash
	if !startZero {
		// A non-zero start anchor is a sealed segment tail, so the window
		// must begin at the first slot of the following segment.
		if records[0].Segment != start.Position.Segment+1 || records[0].Offset != 0 {
			return VerifyReport{}, ErrChainMismatch
		}
		expectedPrev = start.ChainHash
	}

	for i := range records {
		record := records[i]
		if i > 0 {
			previous := records[i-1]
			switch {
			case record.Segment == previous.Segment:
				if record.Offset != previous.Offset+1 {
					return VerifyReport{}, ErrChainMismatch
				}
			case record.Segment == previous.Segment+1:
				if record.Offset != 0 {
					return VerifyReport{}, ErrChainMismatch
				}
			default:
				return VerifyReport{}, ErrChainMismatch
			}
		}

		if record.PrevHash != expectedPrev {
			return VerifyReport{}, ErrChainMismatch
		}
		wantHash := computeRecordHash(
			hashKey, record.Segment, record.Offset, expectedPrev,
			record.Kind, record.Payload,
		)
		if record.Hash != wantHash {
			return VerifyReport{}, ErrChainMismatch
		}
		expectedPrev = wantHash
	}

	last := records[len(records)-1]
	if last.Segment != end.Position.Segment || last.Offset != end.Position.Offset {
		return VerifyReport{}, ErrTruncated
	}
	if last.Hash != end.ChainHash {
		return VerifyReport{}, ErrChainMismatch
	}

	return VerifyReport{Records: len(records), Valid: true}, nil
}

// Stats reports segment, record, seal, anchor and append counts.
func (a *AuditChainAnchor) Stats() ChainStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := ChainStats{
		Appended: a.appended,
		Rejected: a.rejected,
		Segments: len(a.segments),
	}
	for _, segment := range a.segments {
		stats.Records += len(segment.Records)
		if segment.Sealed {
			stats.Sealed++
		}
	}
	if a.hasAnchor {
		stats.Anchors = a.anchor.Generation
	}
	return stats
}

// Snapshot exports the configuration, every segment and seal state, the
// current anchor and the counters as one self-contained byte envelope.
func (a *AuditChainAnchor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := snapshotData{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Config:    a.cfg,
		HasAnchor: a.hasAnchor,
		Appended:  a.appended,
		Rejected:  a.rejected,
		Segments:  make([]snapshotSegment, 0, len(a.segments)),
	}
	if a.hasAnchor {
		anchor := a.anchor
		snapshot.Anchor = &anchor
	}

	for _, segment := range a.segments {
		encoded := snapshotSegment{
			Index:   segment.Index,
			Sealed:  segment.Sealed,
			Records: make([]snapshotRecord, 0, len(segment.Records)),
		}
		if len(segment.Records) > 0 {
			encoded.HeadHash = segment.Records[len(segment.Records)-1].Hash
			encoded.SegmentHash = computeSegmentHash(a.cfg.HashKey, segment.Index, segment.Records)
		}
		for _, record := range segment.Records {
			encoded.Records = append(encoded.Records, snapshotRecord{
				Segment:  record.Segment,
				Offset:   record.Offset,
				Kind:     record.Kind,
				Payload:  append([]byte(nil), record.Payload...),
				PrevHash: record.PrevHash,
				Hash:     record.Hash,
			})
		}
		snapshot.Segments = append(snapshot.Segments, encoded)
	}

	return json.Marshal(snapshot)
}

// Restore validates and fully recomputes the chain from a snapshot before
// replacing the live state. Any malformed or inconsistent snapshot returns
// ErrBadSnapshot and leaves the current state untouched.
func (a *AuditChainAnchor) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !configValid(snapshot.Config) {
		return ErrBadSnapshot
	}

	restoredSegments := make([]*segmentState, 0, len(snapshot.Segments))
	expectedPrev := zeroHash
	totalRecords := 0

	for index, encodedSegment := range snapshot.Segments {
		if encodedSegment.Index != index {
			return ErrBadSnapshot
		}
		if len(encodedSegment.Records) == 0 {
			return ErrBadSnapshot
		}
		if len(encodedSegment.Records) > snapshot.Config.SegmentSize {
			return ErrBadSnapshot
		}

		segment := &segmentState{
			Index:   index,
			Sealed:  encodedSegment.Sealed,
			Records: make([]*storedRecord, 0, len(encodedSegment.Records)),
		}

		for offset, encodedRecord := range encodedSegment.Records {
			if encodedRecord.Segment != index || encodedRecord.Offset != offset {
				return ErrBadSnapshot
			}
			if encodedRecord.Kind == "" ||
				len(encodedRecord.Payload) == 0 ||
				len(encodedRecord.Payload) > snapshot.Config.MaxRecordSize {
				return ErrBadSnapshot
			}

			wantHash := computeRecordHash(
				snapshot.Config.HashKey, index, offset, expectedPrev,
				encodedRecord.Kind, encodedRecord.Payload,
			)
			if encodedRecord.PrevHash != expectedPrev || encodedRecord.Hash != wantHash {
				return ErrBadSnapshot
			}

			segment.Records = append(segment.Records, &storedRecord{
				Segment:  index,
				Offset:   offset,
				Kind:     encodedRecord.Kind,
				Payload:  append([]byte(nil), encodedRecord.Payload...),
				PrevHash: expectedPrev,
				Hash:     wantHash,
			})
			expectedPrev = wantHash
			totalRecords++
		}

		head := segment.Records[len(segment.Records)-1]
		if encodedSegment.HeadHash != head.Hash {
			return ErrBadSnapshot
		}
		if encodedSegment.SegmentHash != computeSegmentHash(
			snapshot.Config.HashKey, index, segment.Records,
		) {
			return ErrBadSnapshot
		}

		restoredSegments = append(restoredSegments, segment)
	}

	// Only the trailing segment may remain open, and every earlier segment
	// must have been sealed before the next one was allocated.
	for index := 0; index < len(restoredSegments)-1; index++ {
		if !restoredSegments[index].Sealed {
			return ErrBadSnapshot
		}
	}

	if snapshot.Appended != totalRecords || snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}

	var restoredAnchor Anchor
	hasAnchor := false
	if snapshot.HasAnchor || snapshot.Anchor != nil {
		if snapshot.Anchor == nil {
			return ErrBadSnapshot
		}
		anchor := *snapshot.Anchor
		if anchor.Generation <= 0 || anchor.ChainHash == "" {
			return ErrBadSnapshot
		}
		segmentIndex := anchor.Position.Segment
		offset := anchor.Position.Offset
		if segmentIndex < 0 || segmentIndex >= len(restoredSegments) {
			return ErrBadSnapshot
		}
		segment := restoredSegments[segmentIndex]
		if offset < 0 || offset >= len(segment.Records) {
			return ErrBadSnapshot
		}
		if !segment.Sealed || offset != len(segment.Records)-1 {
			return ErrBadSnapshot
		}
		if segment.Records[offset].Hash != anchor.ChainHash {
			return ErrBadSnapshot
		}
		restoredAnchor = anchor
		hasAnchor = true
	}

	// Validation succeeded: replace the whole state in one step.
	a.cfg = snapshot.Config
	a.segments = restoredSegments
	a.anchor = restoredAnchor
	a.hasAnchor = hasAnchor
	a.appended = snapshot.Appended
	a.rejected = snapshot.Rejected
	return nil
}
