package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering tracks, rescaling timestamps and
// restoring state.
var (
	ErrInvalidConfig   = errors.New("invalid guard config")
	ErrInvalidTrack    = errors.New("invalid track id")
	ErrTrackExists     = errors.New("track already registered")
	ErrTrackNotFound   = errors.New("track not found")
	ErrInvalidTimebase = errors.New("invalid timebase")
	ErrRunBudget       = errors.New("run frame budget exhausted")
	ErrRepairBudget    = errors.New("repair budget exhausted")
	ErrBadSnapshot     = errors.New("malformed rescale snapshot")
)

// Timebase is a rational tick rate expressed as Num/Den ticks per second.
type Timebase struct {
	Num int64
	Den int64
}

// GuardConfig carries the per-call frame and repair limits, the discontinuity
// threshold and the minimum output tick.
type GuardConfig struct {
	MaxRunFrames           int
	MaxRepairsPerRun       int
	DiscontinuityThreshold int64
	MinTick                int64
}

// FrameStamp is one rescaled frame timestamp.
type FrameStamp struct {
	TrackID       string
	Src           int64
	Out           int64
	Repaired      bool
	Discontinuity bool
}

// TrackState reports the carried remainder and counters of one track.
type TrackState struct {
	TrackID         string
	Remainder       int64
	LastSrc         int64
	LastOut         int64
	Frames          int
	Repairs         int
	Discontinuities int
}

// GuardStats reports the aggregate counters of the guard.
type GuardStats struct {
	Tracks          int
	Frames          int
	Repairs         int
	Discontinuities int
	Rejected        int
}

// trackState is the internal mutable state of one registered track.
type trackState struct {
	id              string
	src             Timebase
	dst             Timebase
	ratioNum        int64
	ratioDen        int64
	remainder       int64
	lastSrc         int64
	lastOut         int64
	frames          int64
	repairs         int64
	discontinuities int64
	rejected        int64
}

// TimebaseRescaleGuard owns the per-track timebases, remainders and last
// emitted timestamps.
type TimebaseRescaleGuard struct {
	cfg    GuardConfig
	mu     sync.Mutex
	tracks map[string]*trackState
}

const (
	snapshotKind    = "timebase-rescale-guard-snapshot"
	snapshotVersion = 1
)

type snapshotPayload struct {
	Kind    string          `json:"kind"`
	Version int             `json:"version"`
	Config  GuardConfig     `json:"config"`
	Tracks  []snapshotTrack `json:"tracks"`
}

type snapshotTrack struct {
	TrackID         string   `json:"track_id"`
	Src             Timebase `json:"src"`
	Dst             Timebase `json:"dst"`
	Remainder       int64    `json:"remainder"`
	LastSrc         int64    `json:"last_src"`
	LastOut         int64    `json:"last_out"`
	Frames          int64    `json:"frames"`
	Repairs         int64    `json:"repairs"`
	Discontinuities int64    `json:"discontinuities"`
	Rejected        int64    `json:"rejected"`
}

// NewTimebaseRescaleGuard builds a guard with the given limits.
func NewTimebaseRescaleGuard(cfg GuardConfig) (*TimebaseRescaleGuard, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &TimebaseRescaleGuard{
		cfg:    cfg,
		tracks: make(map[string]*trackState),
	}, nil
}

func validateConfig(cfg GuardConfig) error {
	if cfg.MaxRunFrames <= 0 || cfg.MaxRepairsPerRun < 0 ||
		cfg.DiscontinuityThreshold <= 0 || cfg.MinTick <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// reducedRatio returns destination ticks per source tick as num/den in
// lowest terms: (src.Den*dst.Num)/(src.Num*dst.Den).
func reducedRatio(src, dst Timebase) (int64, int64) {
	num := src.Den * dst.Num
	den := src.Num * dst.Den
	g := gcd(num, den)
	return num / g, den / g
}

// Config returns the limits the guard was built with.
func (g *TimebaseRescaleGuard) Config() GuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterTrack binds one track to its source and target timebases.
func (g *TimebaseRescaleGuard) RegisterTrack(trackID string, src, dst Timebase) error {
	id := strings.TrimSpace(trackID)
	if id == "" {
		return ErrInvalidTrack
	}
	if src.Num <= 0 || src.Den <= 0 || dst.Num <= 0 || dst.Den <= 0 {
		return ErrInvalidTimebase
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.tracks[id]; exists {
		return ErrTrackExists
	}
	ratioNum, ratioDen := reducedRatio(src, dst)
	g.tracks[id] = &trackState{
		id:       id,
		src:      src,
		dst:      dst,
		ratioNum: ratioNum,
		ratioDen: ratioDen,
	}
	return nil
}

// Tracks returns the registered track identifiers in ascending order.
func (g *TimebaseRescaleGuard) Tracks() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.tracks))
	for id := range g.tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// convert rescales one frame. Callers own the lock and enforce the per-run
// frame budget; repairsInRun is the repair count already spent in the run.
// Rejected frames leave every track field untouched.
func (g *TimebaseRescaleGuard) convert(t *trackState, srcTS int64, repairsInRun int) (FrameStamp, int, error) {
	var candidate, newRemainder int64
	repaired := false
	discontinuity := false

	if t.frames == 0 {
		// First frame is measured from the origin.
		scaled := srcTS * t.ratioNum
		candidate = scaled / t.ratioDen
		newRemainder = scaled % t.ratioDen
	} else {
		delta := srcTS - t.lastSrc
		switch {
		case delta > g.cfg.DiscontinuityThreshold:
			// Forward discontinuity: drop the carried remainder and
			// convert the gap from a fresh remainder.
			discontinuity = true
			scaled := delta * t.ratioNum
			candidate = t.lastOut + scaled/t.ratioDen
			newRemainder = scaled % t.ratioDen
		case delta < 0 && -delta > g.cfg.DiscontinuityThreshold:
			// Backward discontinuity: restart the remainder; the output
			// may not move backwards, so monotonic repair takes over.
			discontinuity = true
			candidate = t.lastOut
			newRemainder = 0
		case delta < 0:
			// Small backward step: monotonic repair, remainder frozen.
			candidate = t.lastOut
			newRemainder = t.remainder
		default:
			scaled := delta*t.ratioNum + t.remainder
			candidate = t.lastOut + scaled/t.ratioDen
			newRemainder = scaled % t.ratioDen
		}

		if candidate <= t.lastOut {
			if repairsInRun >= g.cfg.MaxRepairsPerRun {
				t.rejected++
				return FrameStamp{TrackID: t.id, Src: srcTS}, repairsInRun, ErrRepairBudget
			}
			candidate = t.lastOut + g.cfg.MinTick
			repaired = true
		}
	}

	t.remainder = newRemainder
	t.lastSrc = srcTS
	t.lastOut = candidate
	t.frames++
	if repaired {
		t.repairs++
		repairsInRun++
	}
	if discontinuity {
		t.discontinuities++
	}
	return FrameStamp{
		TrackID:       t.id,
		Src:           srcTS,
		Out:           candidate,
		Repaired:      repaired,
		Discontinuity: discontinuity,
	}, repairsInRun, nil
}

// Rescale converts one source timestamp of one track.
func (g *TimebaseRescaleGuard) Rescale(trackID string, srcTS int64) (FrameStamp, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.tracks[strings.TrimSpace(trackID)]
	if !ok {
		return FrameStamp{}, ErrTrackNotFound
	}
	stamp, _, err := g.convert(t, srcTS, 0)
	return stamp, err
}

// RescaleFrames converts a run of source timestamps in input order.
func (g *TimebaseRescaleGuard) RescaleFrames(trackID string, srcTSs []int64) ([]FrameStamp, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.tracks[strings.TrimSpace(trackID)]
	if !ok {
		return nil, ErrTrackNotFound
	}

	stamps := make([]FrameStamp, 0, len(srcTSs))
	framesInRun := 0
	repairsInRun := 0
	for _, srcTS := range srcTSs {
		if framesInRun >= g.cfg.MaxRunFrames {
			t.rejected++
			return stamps, ErrRunBudget
		}
		stamp, nextRepairs, err := g.convert(t, srcTS, repairsInRun)
		if err != nil {
			return stamps, err
		}
		repairsInRun = nextRepairs
		framesInRun++
		stamps = append(stamps, stamp)
	}
	return stamps, nil
}

// TrackState returns the remainder, last timestamps and counters of one track.
func (g *TimebaseRescaleGuard) TrackState(trackID string) (TrackState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.tracks[strings.TrimSpace(trackID)]
	if !ok {
		return TrackState{}, false
	}
	return TrackState{
		TrackID:         t.id,
		Remainder:       t.remainder,
		LastSrc:         t.lastSrc,
		LastOut:         t.lastOut,
		Frames:          int(t.frames),
		Repairs:         int(t.repairs),
		Discontinuities: int(t.discontinuities),
	}, true
}

// ResetTrack clears the conversion state of one track but keeps it
// registered.
func (g *TimebaseRescaleGuard) ResetTrack(trackID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.tracks[strings.TrimSpace(trackID)]
	if !ok {
		return ErrTrackNotFound
	}
	t.remainder = 0
	t.lastSrc = 0
	t.lastOut = 0
	t.frames = 0
	t.repairs = 0
	t.discontinuities = 0
	t.rejected = 0
	return nil
}

// Stats reports tracks, frames, repairs, discontinuities and rejections.
func (g *TimebaseRescaleGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := GuardStats{Tracks: len(g.tracks)}
	for _, t := range g.tracks {
		stats.Frames += int(t.frames)
		stats.Repairs += int(t.repairs)
		stats.Discontinuities += int(t.discontinuities)
		stats.Rejected += int(t.rejected)
	}
	return stats
}

// Snapshot exports the track timebases, remainders, last timestamps and
// counters.
func (g *TimebaseRescaleGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.tracks))
	for id := range g.tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	payload := snapshotPayload{
		Kind:    snapshotKind,
		Version: snapshotVersion,
		Config:  g.cfg,
		Tracks:  make([]snapshotTrack, 0, len(ids)),
	}
	for _, id := range ids {
		t := g.tracks[id]
		payload.Tracks = append(payload.Tracks, snapshotTrack{
			TrackID:         t.id,
			Src:             t.src,
			Dst:             t.dst,
			Remainder:       t.remainder,
			LastSrc:         t.lastSrc,
			LastOut:         t.lastOut,
			Frames:          t.frames,
			Repairs:         t.repairs,
			Discontinuities: t.discontinuities,
			Rejected:        t.rejected,
		})
	}
	return json.Marshal(payload)
}

// Restore replaces the whole guard state from a snapshot.
func (g *TimebaseRescaleGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Kind != snapshotKind || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateConfig(payload.Config); err != nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*trackState, len(payload.Tracks))
	for _, st := range payload.Tracks {
		id := strings.TrimSpace(st.TrackID)
		if id == "" {
			return ErrBadSnapshot
		}
		if _, dup := restored[id]; dup {
			return ErrBadSnapshot
		}
		if st.Src.Num <= 0 || st.Src.Den <= 0 || st.Dst.Num <= 0 || st.Dst.Den <= 0 {
			return ErrBadSnapshot
		}
		if st.Frames < 0 || st.Repairs < 0 || st.Discontinuities < 0 || st.Rejected < 0 {
			return ErrBadSnapshot
		}
		ratioNum, ratioDen := reducedRatio(st.Src, st.Dst)
		if st.Remainder < 0 || st.Remainder >= ratioDen {
			return ErrBadSnapshot
		}
		if st.Frames == 0 && (st.Remainder != 0 || st.LastSrc != 0 || st.LastOut != 0) {
			return ErrBadSnapshot
		}
		restored[id] = &trackState{
			id:              id,
			src:             st.Src,
			dst:             st.Dst,
			ratioNum:        ratioNum,
			ratioDen:        ratioDen,
			remainder:       st.Remainder,
			lastSrc:         st.LastSrc,
			lastOut:         st.LastOut,
			frames:          st.Frames,
			repairs:         st.Repairs,
			discontinuities: st.Discontinuities,
			rejected:        st.Rejected,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = payload.Config
	g.tracks = restored
	return nil
}
