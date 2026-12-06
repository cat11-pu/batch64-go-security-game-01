package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-other-03"
)

func newMaskRegistry(maxParticipants, maxDimension, maxDropouts int) *impl.SecureAggregationMaskRegistry {
	return impl.NewSecureAggregationMaskRegistry(impl.AggregationConfig{
		MaxParticipants: maxParticipants,
		MaxDimension:    maxDimension,
		MaxDropouts:     maxDropouts,
	})
}

func mustOpenRound(t *testing.T, r *impl.SecureAggregationMaskRegistry, roundID string, dimension int) {
	t.Helper()
	if err := r.OpenRound(roundID, dimension); err != nil {
		t.Fatalf("OpenRound(%q, %d) failed: %v", roundID, dimension, err)
	}
}

func mustRegister(t *testing.T, r *impl.SecureAggregationMaskRegistry, roundID, participantID string) {
	t.Helper()
	if err := r.Register(roundID, participantID); err != nil {
		t.Fatalf("Register(%q, %q) failed: %v", roundID, participantID, err)
	}
}

func mustSubmitMask(t *testing.T, r *impl.SecureAggregationMaskRegistry, roundID, participantID string, local []int64) {
	t.Helper()
	masked, err := r.MaskVector(roundID, participantID, local)
	if err != nil {
		t.Fatalf("MaskVector(%q, %q) failed: %v", roundID, participantID, err)
	}
	if err := r.Submit(roundID, participantID, masked); err != nil {
		t.Fatalf("Submit(%q, %q) failed: %v", roundID, participantID, err)
	}
}

func mustDropoutSeed(t *testing.T, r *impl.SecureAggregationMaskRegistry, roundID, survivorID, droppedID string) {
	t.Helper()
	seed, err := r.PairSeed(roundID, survivorID, droppedID)
	if err != nil {
		t.Fatalf("PairSeed(%q, %q) failed: %v", survivorID, droppedID, err)
	}
	if err := r.SubmitDropoutSeed(roundID, survivorID, droppedID, seed); err != nil {
		t.Fatalf("SubmitDropoutSeed(%q, %q) failed: %v", survivorID, droppedID, err)
	}
}

func TestOpenRoundValidates(t *testing.T) {
	r := newMaskRegistry(4, 4, 1)
	if err := r.OpenRound(" ", 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank round error = %v, want ErrInvalidRequest", err)
	}
	if err := r.OpenRound("round-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero dimension error = %v, want ErrInvalidRequest", err)
	}
	if err := r.OpenRound("round-1", 5); !errors.Is(err, impl.ErrDimensionLimit) {
		t.Fatalf("oversize dimension error = %v, want ErrDimensionLimit", err)
	}
	mustOpenRound(t, r, "round-1", 2)
	if err := r.OpenRound("round-1", 2); !errors.Is(err, impl.ErrRoundExists) {
		t.Fatalf("duplicate round error = %v, want ErrRoundExists", err)
	}
	if err := r.Register("round-missing", "p1"); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("register unknown round error = %v, want ErrRoundNotFound", err)
	}
	if _, err := r.MaskVector("round-missing", "p1", []int64{1, 2}); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("mask unknown round error = %v, want ErrRoundNotFound", err)
	}
	if err := r.MarkDropout("round-missing", "p1"); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("dropout unknown round error = %v, want ErrRoundNotFound", err)
	}
	if _, err := r.Aggregate("round-missing"); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("aggregate unknown round error = %v, want ErrRoundNotFound", err)
	}
}

func TestRegisterValidatesAndCaps(t *testing.T) {
	r := newMaskRegistry(2, 4, 1)
	mustOpenRound(t, r, "round-1", 2)
	if err := r.Register("round-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank participant error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, r, "round-1", "p1")
	if err := r.Register("round-1", "p1"); !errors.Is(err, impl.ErrParticipantExists) {
		t.Fatalf("duplicate participant error = %v, want ErrParticipantExists", err)
	}
	mustRegister(t, r, "round-1", "p2")
	if err := r.Register("round-1", "p3"); !errors.Is(err, impl.ErrParticipantLimit) {
		t.Fatalf("participant limit error = %v, want ErrParticipantLimit", err)
	}
	info, ok := r.RoundInfo("round-1")
	if !ok || len(info.Participants) != 2 {
		t.Fatalf("round info = %+v/%v, want two participants", info, ok)
	}
}

func TestPairSeedDeterministicAndDistinct(t *testing.T) {
	r := newMaskRegistry(4, 4, 1)
	mustOpenRound(t, r, "round-1", 2)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	mustRegister(t, r, "round-1", "p3")
	first, err := r.PairSeed("round-1", "p1", "p2")
	if err != nil {
		t.Fatalf("PairSeed failed: %v", err)
	}
	second, err := r.PairSeed("round-1", "p2", "p1")
	if err != nil {
		t.Fatalf("reversed PairSeed failed: %v", err)
	}
	if len(first) == 0 || !reflect.DeepEqual(first, second) {
		t.Fatalf("pair seeds = %x/%x, want the same non-empty seed", first, second)
	}
	other, err := r.PairSeed("round-1", "p1", "p3")
	if err != nil {
		t.Fatalf("PairSeed(p1, p3) failed: %v", err)
	}
	if reflect.DeepEqual(first, other) {
		t.Fatal("two different pairs produced the same seed")
	}
	if _, err := r.PairSeed("round-1", "p1", "p1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self pair error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.PairSeed("round-1", "p1", "ghost"); !errors.Is(err, impl.ErrParticipantNotFound) {
		t.Fatalf("unknown participant error = %v, want ErrParticipantNotFound", err)
	}
}

func TestMaskVectorValidatesDimension(t *testing.T) {
	r := newMaskRegistry(4, 2, 1)
	mustOpenRound(t, r, "round-1", 2)
	mustRegister(t, r, "round-1", "p1")
	if _, err := r.MaskVector("round-1", "p1", []int64{1, 2, 3}); !errors.Is(err, impl.ErrInvalidVector) {
		t.Fatalf("mask dimension error = %v, want ErrInvalidVector", err)
	}
	if info, _ := r.RoundInfo("round-1"); info.State != impl.RoundOpen {
		t.Fatalf("state after rejected mask = %q, want open", info.State)
	}
	if err := r.Submit("round-1", "p1", []int64{1, 2, 3}); !errors.Is(err, impl.ErrInvalidVector) {
		t.Fatalf("submit dimension error = %v, want ErrInvalidVector", err)
	}
	if info, _ := r.RoundInfo("round-1"); info.State != impl.RoundOpen {
		t.Fatalf("state after rejected submit = %q, want open", info.State)
	}
	masked, err := r.MaskVector("round-1", "p1", []int64{1, 2})
	if err != nil {
		t.Fatalf("MaskVector failed: %v", err)
	}
	if info, _ := r.RoundInfo("round-1"); info.State != impl.RoundMasked {
		t.Fatalf("state after mask = %q, want masked", info.State)
	}
	if err := r.Submit("round-1", "p1", masked); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
}

func TestMaskVectorDiffersFromLocal(t *testing.T) {
	r := newMaskRegistry(4, 4, 1)
	mustOpenRound(t, r, "round-1", 4)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	local := []int64{1, 2, 3, 4}
	masked, err := r.MaskVector("round-1", "p1", local)
	if err != nil {
		t.Fatalf("MaskVector failed: %v", err)
	}
	if len(masked) != len(local) {
		t.Fatalf("masked length = %d, want %d", len(masked), len(local))
	}
	if reflect.DeepEqual(masked, local) {
		t.Fatalf("masked vector %v equals the local vector", masked)
	}
	if err := r.Submit("round-1", "p1", masked); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
}

func TestFullRoundAggregatesExactly(t *testing.T) {
	r := newMaskRegistry(4, 4, 1)
	mustOpenRound(t, r, "round-1", 4)
	locals := map[string][]int64{
		"p1": {1, 2, 3, 4},
		"p2": {10, 20, 30, 40},
		"p3": {100, 200, 300, 400},
	}
	for _, id := range []string{"p1", "p2", "p3"} {
		mustRegister(t, r, "round-1", id)
	}
	for _, id := range []string{"p1", "p2", "p3"} {
		mustSubmitMask(t, r, "round-1", id, locals[id])
	}
	aggregate, err := r.Aggregate("round-1")
	if err != nil {
		t.Fatalf("Aggregate failed: %v", err)
	}
	want := []int64{111, 222, 333, 444}
	if !reflect.DeepEqual(aggregate, want) {
		t.Fatalf("aggregate = %v, want %v", aggregate, want)
	}
	info, ok := r.RoundInfo("round-1")
	if !ok || info.State != impl.RoundAggregated || info.Submitted != 3 || info.Dropped != 0 {
		t.Fatalf("round info = %+v/%v, want aggregated with three submissions", info, ok)
	}
	if !reflect.DeepEqual(info.Aggregate, want) {
		t.Fatalf("round info aggregate = %v, want %v", info.Aggregate, want)
	}
}

func TestFreezeParticipantsAfterMasking(t *testing.T) {
	r := newMaskRegistry(4, 4, 1)
	mustOpenRound(t, r, "round-1", 2)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	if _, err := r.MaskVector("round-1", "p1", []int64{1, 2}); err != nil {
		t.Fatalf("MaskVector failed: %v", err)
	}
	if err := r.Register("round-1", "p3"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("late registration error = %v, want ErrRoundClosed", err)
	}
	if _, err := r.MaskVector("round-1", "p2", []int64{3, 4}); err != nil {
		t.Fatalf("registered participant could not mask: %v", err)
	}
	if err := r.Submit("round-1", "p1", []int64{1, 2}); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if info, _ := r.RoundInfo("round-1"); info.State != impl.RoundMasked || len(info.Participants) != 2 {
		t.Fatalf("round info = %+v, want a frozen two-participant masked round", info)
	}
}

func TestSubmitValidatesDimension(t *testing.T) {
	r := newMaskRegistry(4, 4, 1)
	mustOpenRound(t, r, "round-1", 2)
	mustRegister(t, r, "round-1", "p1")
	if err := r.Submit("round-1", "p1", []int64{1}); !errors.Is(err, impl.ErrInvalidVector) {
		t.Fatalf("short submit error = %v, want ErrInvalidVector", err)
	}
	if err := r.Submit("round-1", "p1", []int64{1, 2}); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	info, ok := r.RoundInfo("round-1")
	if !ok || info.Submitted != 1 || info.State != impl.RoundMasked {
		t.Fatalf("round info = %+v/%v, want one submission in masked state", info, ok)
	}
	if stats := r.Stats(); stats.Submissions != 1 {
		t.Fatalf("submissions = %d, want 1", stats.Submissions)
	}
}

func TestAggregateIncompleteRound(t *testing.T) {
	r := newMaskRegistry(4, 4, 1)
	mustOpenRound(t, r, "round-1", 1)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	if err := r.Submit("round-1", "p1", []int64{1}); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if _, err := r.Aggregate("round-1"); !errors.Is(err, impl.ErrRoundIncomplete) {
		t.Fatalf("incomplete aggregate error = %v, want ErrRoundIncomplete", err)
	}
	info, _ := r.RoundInfo("round-1")
	if info.State != impl.RoundMasked || info.Submitted != 1 {
		t.Fatalf("round info after incomplete aggregate = %+v", info)
	}
	if stats := r.Stats(); stats.Aggregated != 0 || stats.Aborted != 0 {
		t.Fatalf("stats = %+v, want no closed round", stats)
	}
	if err := r.Submit("round-1", "p2", []int64{2}); err != nil {
		t.Fatalf("Submit(p2) failed: %v", err)
	}
	aggregate, err := r.Aggregate("round-1")
	if err != nil {
		t.Fatalf("Aggregate failed: %v", err)
	}
	if !reflect.DeepEqual(aggregate, []int64{3}) {
		t.Fatalf("aggregate = %v, want [3]", aggregate)
	}
}

func TestDropoutWithoutSeedAborts(t *testing.T) {
	r := newMaskRegistry(4, 2, 2)
	mustOpenRound(t, r, "round-1", 2)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	mustRegister(t, r, "round-1", "p3")
	mustSubmitMask(t, r, "round-1", "p1", []int64{1, 2})
	mustSubmitMask(t, r, "round-1", "p2", []int64{3, 4})
	if err := r.MarkDropout("round-1", "p3"); err != nil {
		t.Fatalf("MarkDropout failed: %v", err)
	}
	if _, err := r.Aggregate("round-1"); !errors.Is(err, impl.ErrDropoutUnrecoverable) {
		t.Fatalf("unrecoverable dropout error = %v, want ErrDropoutUnrecoverable", err)
	}
	info, ok := r.RoundInfo("round-1")
	if !ok || info.State != impl.RoundAborted {
		t.Fatalf("round info = %+v/%v, want aborted", info, ok)
	}
	if stats := r.Stats(); stats.Aborted != 1 || stats.Aggregated != 0 {
		t.Fatalf("stats = %+v, want one aborted round", stats)
	}
	if _, err := r.Aggregate("round-1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("second aggregate error = %v, want ErrRoundClosed", err)
	}
}

func TestDropoutWithSeedAggregates(t *testing.T) {
	r := newMaskRegistry(4, 2, 2)
	mustOpenRound(t, r, "round-1", 2)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	mustRegister(t, r, "round-1", "p3")
	mustSubmitMask(t, r, "round-1", "p1", []int64{1, 2})
	mustSubmitMask(t, r, "round-1", "p2", []int64{3, 4})
	if err := r.MarkDropout("round-1", "p3"); err != nil {
		t.Fatalf("MarkDropout failed: %v", err)
	}
	mustDropoutSeed(t, r, "round-1", "p1", "p3")
	mustDropoutSeed(t, r, "round-1", "p2", "p3")
	aggregate, err := r.Aggregate("round-1")
	if err != nil {
		t.Fatalf("Aggregate failed: %v", err)
	}
	if !reflect.DeepEqual(aggregate, []int64{4, 6}) {
		t.Fatalf("aggregate = %v, want the surviving local sum [4 6]", aggregate)
	}
	if info, _ := r.RoundInfo("round-1"); info.State != impl.RoundAggregated || info.Dropped != 1 {
		t.Fatalf("round info = %+v, want aggregated with one dropout", info)
	}
}

func TestSeedMismatchRejected(t *testing.T) {
	r := newMaskRegistry(4, 1, 2)
	mustOpenRound(t, r, "round-1", 1)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	mustRegister(t, r, "round-1", "p3")
	mustSubmitMask(t, r, "round-1", "p1", []int64{1})
	mustSubmitMask(t, r, "round-1", "p2", []int64{2})
	if err := r.MarkDropout("round-1", "p3"); err != nil {
		t.Fatalf("MarkDropout failed: %v", err)
	}
	if err := r.SubmitDropoutSeed("round-1", "p1", "p3", []byte("wrong-seed")); !errors.Is(err, impl.ErrSeedMismatch) {
		t.Fatalf("wrong seed error = %v, want ErrSeedMismatch", err)
	}
	mustDropoutSeed(t, r, "round-1", "p1", "p3")
	mustDropoutSeed(t, r, "round-1", "p2", "p3")
	aggregate, err := r.Aggregate("round-1")
	if err != nil {
		t.Fatalf("Aggregate failed: %v", err)
	}
	if !reflect.DeepEqual(aggregate, []int64{3}) {
		t.Fatalf("aggregate = %v, want [3]", aggregate)
	}
}

func TestDropoutLimit(t *testing.T) {
	r := newMaskRegistry(4, 1, 1)
	mustOpenRound(t, r, "round-1", 1)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	mustRegister(t, r, "round-1", "p3")
	if err := r.MarkDropout("round-1", "p1"); err != nil {
		t.Fatalf("MarkDropout(p1) failed: %v", err)
	}
	if err := r.MarkDropout("round-1", "p2"); !errors.Is(err, impl.ErrDropoutLimit) {
		t.Fatalf("second dropout error = %v, want ErrDropoutLimit", err)
	}
	if info, _ := r.RoundInfo("round-1"); info.Dropped != 1 {
		t.Fatalf("round info dropped = %d, want 1", info.Dropped)
	}
}

func TestStats(t *testing.T) {
	r := newMaskRegistry(4, 2, 1)
	mustOpenRound(t, r, "round-1", 1)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	mustSubmitMask(t, r, "round-1", "p1", []int64{1})
	mustSubmitMask(t, r, "round-1", "p2", []int64{2})
	if _, err := r.Aggregate("round-1"); err != nil {
		t.Fatalf("Aggregate failed: %v", err)
	}
	mustOpenRound(t, r, "round-2", 2)
	mustRegister(t, r, "round-2", "p1")
	stats := r.Stats()
	if stats.Rounds != 2 || stats.Open != 1 || stats.Masked != 0 || stats.Aggregated != 1 || stats.Aborted != 0 || stats.Submissions != 2 {
		t.Fatalf("stats = %+v, want one aggregated and one open round", stats)
	}
}

func TestSnapshotRestorePreservesRound(t *testing.T) {
	r := newMaskRegistry(4, 2, 1)
	mustOpenRound(t, r, "round-1", 2)
	mustRegister(t, r, "round-1", "p1")
	mustRegister(t, r, "round-1", "p2")
	mustSubmitMask(t, r, "round-1", "p1", []int64{1, 2})
	mustSubmitMask(t, r, "round-1", "p2", []int64{3, 4})
	aggregate, err := r.Aggregate("round-1")
	if err != nil {
		t.Fatalf("Aggregate failed: %v", err)
	}
	mustOpenRound(t, r, "round-2", 1)
	mustRegister(t, r, "round-2", "p1")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSecureAggregationMaskRegistry(impl.AggregationConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	closed, ok := restored.RoundInfo("round-1")
	if !ok || closed.State != impl.RoundAggregated || !reflect.DeepEqual(closed.Aggregate, aggregate) {
		t.Fatalf("restored closed round = %+v/%v, want aggregate %v", closed, ok, aggregate)
	}
	open, ok := restored.RoundInfo("round-2")
	if !ok || open.State != impl.RoundOpen || len(open.Participants) != 1 {
		t.Fatalf("restored open round = %+v/%v", open, ok)
	}
	if err := restored.Register("round-2", "p2"); err != nil {
		t.Fatalf("Register after restore failed: %v", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	kept, ok := restored.RoundInfo("round-1")
	if !ok || !reflect.DeepEqual(kept.Aggregate, aggregate) {
		t.Fatalf("malformed restore discarded the closed round: %+v/%v", kept, ok)
	}
}
