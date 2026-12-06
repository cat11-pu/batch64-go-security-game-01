package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-20"
)

func pauseTestConfig() impl.PauseConfig {
	return impl.PauseConfig{
		VoteWindowFrames:      10,
		VoteThreshold:         2,
		ResumeCountdownFrames: 3,
		MaxPausesPerMatch:     2,
		MaxPauseFrames:        5,
	}
}

func pausePeers() []string {
	return []string{"peer-a", "peer-b", "peer-c"}
}

func newPauseArbiter(t *testing.T, cfg impl.PauseConfig, peers []string) *impl.PauseVoteArbiter {
	t.Helper()
	a, err := impl.NewPauseVoteArbiter(cfg)
	if err != nil {
		t.Fatalf("NewPauseVoteArbiter() error = %v", err)
	}
	if err := a.SetOnline(peers); err != nil {
		t.Fatalf("SetOnline(%v) error = %v", peers, err)
	}
	return a
}

func mustBeginPause(t *testing.T, a *impl.PauseVoteArbiter, requestID int, initiator string, frame int) impl.PauseRequest {
	t.Helper()
	request, err := a.BeginRequest(requestID, initiator, frame)
	if err != nil {
		t.Fatalf("BeginRequest(%d, %q, %d) error = %v", requestID, initiator, frame, err)
	}
	return request
}

func mustVotePause(t *testing.T, a *impl.PauseVoteArbiter, requestID int, peerID string, frame int) {
	t.Helper()
	if err := a.Vote(requestID, peerID, frame); err != nil {
		t.Fatalf("Vote(%d, %q, %d) error = %v", requestID, peerID, frame, err)
	}
}

func mustAdvancePause(t *testing.T, a *impl.PauseVoteArbiter, frame int) impl.PauseStatus {
	t.Helper()
	status, err := a.Advance(frame)
	if err != nil {
		t.Fatalf("Advance(%d) error = %v", frame, err)
	}
	return status
}

func pauseMatch(t *testing.T, a *impl.PauseVoteArbiter) {
	t.Helper()
	mustBeginPause(t, a, 1, "peer-a", 100)
	mustVotePause(t, a, 1, "peer-a", 101)
	mustVotePause(t, a, 1, "peer-b", 101)
}

func TestPauseRejectsInvalidConfig(t *testing.T) {
	bad := []impl.PauseConfig{
		{VoteWindowFrames: 0, VoteThreshold: 1, ResumeCountdownFrames: 1, MaxPausesPerMatch: 1, MaxPauseFrames: 1},
		{VoteWindowFrames: 10, VoteThreshold: 0, ResumeCountdownFrames: 1, MaxPausesPerMatch: 1, MaxPauseFrames: 1},
		{VoteWindowFrames: 10, VoteThreshold: 1, ResumeCountdownFrames: 0, MaxPausesPerMatch: 1, MaxPauseFrames: 1},
		{VoteWindowFrames: 10, VoteThreshold: 1, ResumeCountdownFrames: 1, MaxPausesPerMatch: 0, MaxPauseFrames: 1},
		{VoteWindowFrames: 10, VoteThreshold: 1, ResumeCountdownFrames: 1, MaxPausesPerMatch: 1, MaxPauseFrames: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewPauseVoteArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("bad config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	valid := pauseTestConfig()
	a := newPauseArbiter(t, valid, pausePeers())
	if a.Config() != valid {
		t.Fatalf("Config() = %+v, want %+v", a.Config(), valid)
	}
}

func TestPauseSetOnlineValidatesRoster(t *testing.T) {
	a, err := impl.NewPauseVoteArbiter(pauseTestConfig())
	if err != nil {
		t.Fatalf("NewPauseVoteArbiter() error = %v", err)
	}
	if err := a.SetOnline(nil); !errors.Is(err, impl.ErrInvalidRoster) {
		t.Fatalf("empty roster error = %v, want ErrInvalidRoster", err)
	}
	if err := a.SetOnline([]string{"peer-a", " "}); !errors.Is(err, impl.ErrInvalidRoster) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRoster", err)
	}
	if err := a.SetOnline([]string{"peer-a", "peer-a"}); !errors.Is(err, impl.ErrInvalidRoster) {
		t.Fatalf("duplicate peer error = %v, want ErrInvalidRoster", err)
	}
	if err := a.SetOnline([]string{"peer-a"}); !errors.Is(err, impl.ErrInvalidRoster) {
		t.Fatalf("roster below threshold error = %v, want ErrInvalidRoster", err)
	}
	if err := a.SetOnline(pausePeers()); err != nil {
		t.Fatalf("valid roster error = %v", err)
	}
}

func TestPauseBeginRequestValidates(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	if _, err := a.BeginRequest(0, "peer-a", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero request id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.BeginRequest(1, "peer-ghost", 100); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("offline initiator error = %v, want ErrUnknownPeer", err)
	}
	mustBeginPause(t, a, 1, "peer-a", 100)
	if _, err := a.BeginRequest(2, "peer-b", 99); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale request frame error = %v, want ErrFrameOrder", err)
	}
}

func TestPauseBeginRequestStartsVoting(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	request := mustBeginPause(t, a, 1, "peer-a", 100)
	if request.RequestID != 1 || request.Initiator != "peer-a" || request.StartFrame != 100 {
		t.Fatalf("request = %+v, want request 1 by peer-a at frame 100", request)
	}
	if request.DeadlineFrame != 110 || request.State != impl.MatchVoting || request.YesVotes != 0 {
		t.Fatalf("request vote fields = %+v, want voting until frame 110", request)
	}
	status := a.Status()
	if status.State != impl.MatchVoting || status.ActiveRequest != 1 || !status.GateOpen || status.PausesUsed != 0 {
		t.Fatalf("status = %+v, want voting with an open gate", status)
	}
}

func TestPauseVoteRejectsWrongPeerOrWindow(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	mustBeginPause(t, a, 1, "peer-a", 100)
	if err := a.Vote(2, "peer-a", 101); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("wrong request id error = %v, want ErrUnknownRequest", err)
	}
	if err := a.Vote(1, "peer-ghost", 101); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("offline voter error = %v, want ErrUnknownPeer", err)
	}
	if err := a.Vote(1, "peer-a", 111); !errors.Is(err, impl.ErrVoteClosed) {
		t.Fatalf("late vote error = %v, want ErrVoteClosed", err)
	}
	if status := a.Status(); status.State != impl.MatchVoting || status.YesVotes != 0 {
		t.Fatalf("status after rejected votes = %+v, want unchanged voting state", status)
	}
}

func TestPauseVoteCountsDistinctPeers(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	mustBeginPause(t, a, 1, "peer-a", 100)
	mustVotePause(t, a, 1, "peer-a", 101)
	if status := a.Status(); status.YesVotes != 1 || status.State != impl.MatchVoting {
		t.Fatalf("status after first vote = %+v, want one vote and voting", status)
	}
	mustVotePause(t, a, 1, "peer-a", 102)
	if status := a.Status(); status.YesVotes != 1 || status.State != impl.MatchVoting {
		t.Fatalf("status after repeated vote = %+v, want one vote and voting", status)
	}
	mustVotePause(t, a, 1, "peer-b", 103)
	status := a.Status()
	if status.State != impl.MatchPaused || status.GateOpen || status.PausesUsed != 1 {
		t.Fatalf("status after reaching threshold = %+v, want paused with a closed gate", status)
	}
	if stats := a.Stats(); stats.Passed != 1 || stats.Requests != 1 {
		t.Fatalf("stats = %+v, want one passed request", stats)
	}
}

func TestPauseVoteWindowVoidsWithoutThreshold(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	mustBeginPause(t, a, 1, "peer-a", 100)
	mustVotePause(t, a, 1, "peer-a", 101)
	if status := mustAdvancePause(t, a, 110); status.State != impl.MatchVoting || !status.GateOpen {
		t.Fatalf("status at deadline = %+v, want still voting with an open gate", status)
	}
	status := mustAdvancePause(t, a, 111)
	if status.State != impl.MatchRunning || !status.GateOpen || status.ActiveRequest != 0 {
		t.Fatalf("status after deadline = %+v, want the request voided", status)
	}
	if stats := a.Stats(); stats.Voided != 1 || stats.Passed != 0 {
		t.Fatalf("stats = %+v, want one voided request", stats)
	}
}

func TestPauseBuffersInputsWhilePaused(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	pauseMatch(t, a)
	if err := a.SubmitInput("peer-a", 7); err != nil {
		t.Fatalf("SubmitInput(peer-a) error = %v", err)
	}
	if err := a.SubmitInput("peer-b", 9); err != nil {
		t.Fatalf("SubmitInput(peer-b) error = %v", err)
	}
	if err := a.SubmitInput("peer-c", 11); err != nil {
		t.Fatalf("SubmitInput(peer-c) error = %v", err)
	}
	if err := a.SubmitInput("peer-ghost", 13); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("offline submit error = %v, want ErrUnknownPeer", err)
	}
	inputs := a.Inputs()
	if len(inputs) != 3 || inputs[0] != 7 || inputs[1] != 9 || inputs[2] != 11 {
		t.Fatalf("inputs = %v, want [7 9 11]", inputs)
	}
	if stats := a.Stats(); stats.InputsBuffered != 3 {
		t.Fatalf("buffered inputs = %d, want 3", stats.InputsBuffered)
	}
	if a.Status().GateOpen {
		t.Fatal("gate reopened while the match is paused")
	}
}

func TestPauseFrameBudgetEndsPause(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	pauseMatch(t, a)
	status := mustAdvancePause(t, a, 103)
	if status.State != impl.MatchPaused || status.PauseFramesLeft != 3 {
		t.Fatalf("status at frame 103 = %+v, want paused with three frames left", status)
	}
	status = mustAdvancePause(t, a, 106)
	if status.State != impl.MatchResuming || status.PauseFramesLeft != 0 || status.CountdownLeft != 3 {
		t.Fatalf("status at frame 106 = %+v, want resuming with countdown 3", status)
	}
	if status.GateOpen {
		t.Fatal("gate reopened when the pause ended")
	}
}

func TestPauseResumeNeedsAllOnlinePeers(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	pauseMatch(t, a)
	mustAdvancePause(t, a, 106)
	if err := a.ConfirmResume("peer-ghost"); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("offline confirm error = %v, want ErrUnknownPeer", err)
	}
	if err := a.ConfirmResume("peer-a"); err != nil {
		t.Fatalf("ConfirmResume(peer-a) error = %v", err)
	}
	if err := a.ConfirmResume("peer-a"); err != nil {
		t.Fatalf("repeated ConfirmResume error = %v", err)
	}
	if status := mustAdvancePause(t, a, 107); status.CountdownLeft != 2 || status.State != impl.MatchResuming {
		t.Fatalf("status at frame 107 = %+v, want countdown 2", status)
	}
	if status := mustAdvancePause(t, a, 109); status.CountdownLeft != 0 || status.State != impl.MatchResuming || status.GateOpen {
		t.Fatalf("status at frame 109 = %+v, want countdown 0 but still resuming", status)
	}
	if err := a.ConfirmResume("peer-b"); err != nil {
		t.Fatalf("ConfirmResume(peer-b) error = %v", err)
	}
	if err := a.ConfirmResume("peer-c"); err != nil {
		t.Fatalf("ConfirmResume(peer-c) error = %v", err)
	}
	if status := a.Status(); status.State != impl.MatchRunning || !status.GateOpen {
		t.Fatalf("status after all confirms = %+v, want the match running", status)
	}
}

func TestPauseResumeCompletesOnAdvance(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	pauseMatch(t, a)
	mustAdvancePause(t, a, 106)
	for _, peer := range pausePeers() {
		if err := a.ConfirmResume(peer); err != nil {
			t.Fatalf("ConfirmResume(%q) error = %v", peer, err)
		}
	}
	if status := mustAdvancePause(t, a, 107); status.CountdownLeft != 2 || status.State != impl.MatchResuming {
		t.Fatalf("status at frame 107 = %+v, want countdown 2", status)
	}
	status := mustAdvancePause(t, a, 109)
	if status.State != impl.MatchRunning || !status.GateOpen || status.ActiveRequest != 0 {
		t.Fatalf("status at frame 109 = %+v, want the match running", status)
	}
	if err := a.SubmitInput("peer-a", 5); !errors.Is(err, impl.ErrNotPaused) {
		t.Fatalf("submit after resume error = %v, want ErrNotPaused", err)
	}
}

func TestPauseConfirmResumeOutsideResuming(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	if err := a.ConfirmResume("peer-a"); !errors.Is(err, impl.ErrNotResuming) {
		t.Fatalf("confirm while running error = %v, want ErrNotResuming", err)
	}
	mustBeginPause(t, a, 1, "peer-a", 100)
	if err := a.ConfirmResume("peer-a"); !errors.Is(err, impl.ErrNotResuming) {
		t.Fatalf("confirm while voting error = %v, want ErrNotResuming", err)
	}
	mustVotePause(t, a, 1, "peer-a", 101)
	mustVotePause(t, a, 1, "peer-b", 101)
	if err := a.ConfirmResume("peer-a"); !errors.Is(err, impl.ErrNotResuming) {
		t.Fatalf("confirm while paused error = %v, want ErrNotResuming", err)
	}
}

func TestPauseStatsAndStatus(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	if stats := a.Stats(); stats != (impl.PauseStats{}) {
		t.Fatalf("initial stats = %+v, want zero", stats)
	}
	if status := a.Status(); status.State != impl.MatchRunning || !status.GateOpen {
		t.Fatalf("initial status = %+v, want running with an open gate", status)
	}
	pauseMatch(t, a)
	status := a.Status()
	want := impl.PauseStatus{
		State:           impl.MatchPaused,
		ActiveRequest:   1,
		YesVotes:        2,
		PauseFramesLeft: 5,
		CountdownLeft:   0,
		PausesUsed:      1,
		GateOpen:        false,
	}
	if status != want {
		t.Fatalf("status = %+v, want %+v", status, want)
	}
	stats := a.Stats()
	if stats.Requests != 1 || stats.Passed != 1 || stats.InputsBuffered != 0 {
		t.Fatalf("stats = %+v, want one passed request", stats)
	}
	if stats.Merged != 0 || stats.Voided != 0 || stats.Rejected != 0 {
		t.Fatalf("counter stats = %+v, want zero", stats)
	}
}

func TestPauseSnapshotRestoreRoundTrip(t *testing.T) {
	a := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	pauseMatch(t, a)
	if err := a.SubmitInput("peer-a", 7); err != nil {
		t.Fatalf("SubmitInput(peer-a) error = %v", err)
	}
	if err := a.SubmitInput("peer-b", 9); err != nil {
		t.Fatalf("SubmitInput(peer-b) error = %v", err)
	}
	mustAdvancePause(t, a, 103)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newPauseArbiter(t, pauseTestConfig(), pausePeers())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if status := restored.Status(); status != a.Status() {
		t.Fatalf("restored status = %+v, want %+v", status, a.Status())
	}
	if stats := restored.Stats(); stats != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", stats, a.Stats())
	}
	if inputs := restored.Inputs(); len(inputs) != 2 || inputs[0] != 7 || inputs[1] != 9 {
		t.Fatalf("restored inputs = %v, want [7 9]", inputs)
	}
	if status := mustAdvancePause(t, restored, 106); status.State != impl.MatchResuming || status.CountdownLeft != 3 {
		t.Fatalf("restored resume state = %+v, want countdown 3", status)
	}
	for _, peer := range pausePeers() {
		if err := restored.ConfirmResume(peer); err != nil {
			t.Fatalf("restored ConfirmResume(%q) error = %v", peer, err)
		}
	}
	if status := mustAdvancePause(t, restored, 109); status.State != impl.MatchRunning || !status.GateOpen {
		t.Fatalf("restored final state = %+v, want running", status)
	}
	beforeBad := restored.Status()
	beforeStats := restored.Stats()
	if err := restored.Restore([]byte("not-a-pause-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if status := restored.Status(); status != beforeBad {
		t.Fatalf("status after bad restore = %+v, want %+v", status, beforeBad)
	}
	if stats := restored.Stats(); stats != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", stats, beforeStats)
	}
}

func TestPauseConcurrentVotesPauseOnce(t *testing.T) {
	peers := []string{"peer-a", "peer-b", "peer-c", "peer-d", "peer-e", "peer-f", "peer-g", "peer-h"}
	a := newPauseArbiter(t, pauseTestConfig(), peers)
	mustBeginPause(t, a, 1, "peer-a", 100)
	var wg sync.WaitGroup
	for _, peer := range peers {
		wg.Add(1)
		go func(peer string) {
			defer wg.Done()
			_ = a.Vote(1, peer, 101)
		}(peer)
	}
	wg.Wait()
	status := a.Status()
	if status.State != impl.MatchPaused || status.GateOpen || status.PausesUsed != 1 {
		t.Fatalf("status after concurrent votes = %+v, want paused once", status)
	}
	if status.YesVotes < 2 || status.YesVotes > len(peers) {
		t.Fatalf("yes votes = %d, want between 2 and %d", status.YesVotes, len(peers))
	}
	if stats := a.Stats(); stats.Passed != 1 {
		t.Fatalf("passed requests = %d, want 1", stats.Passed)
	}
}
