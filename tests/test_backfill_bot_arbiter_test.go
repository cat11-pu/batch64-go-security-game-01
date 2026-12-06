package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-10"
)

func newBackfillArbiter() *impl.BackfillBotArbiter {
	return impl.NewBackfillBotArbiter(impl.BackfillConfig{
		VacancyFrames:   3,
		SegmentFrames:   3,
		MaxRenewals:     2,
		MaxBotsPerMatch: 4,
	})
}

func mustVacateSeat(t *testing.T, arbiter *impl.BackfillBotArbiter, seat int, faction string, frame, position, score int) {
	t.Helper()
	if err := arbiter.Vacate(seat, faction, frame, position, score); err != nil {
		t.Fatalf("Vacate(%d, %q, %d) failed: %v", seat, faction, frame, err)
	}
}

func mustAdvanceFrame(t *testing.T, arbiter *impl.BackfillBotArbiter, frame int) impl.FrameReport {
	t.Helper()
	report, err := arbiter.AdvanceFrame(frame)
	if err != nil {
		t.Fatalf("AdvanceFrame(%d) failed: %v", frame, err)
	}
	return report
}

func TestVacateValidation(t *testing.T) {
	arbiter := newBackfillArbiter()
	if err := arbiter.Vacate(0, "red", 0, 0, 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero seat error = %v, want ErrInvalidInput", err)
	}
	if err := arbiter.Vacate(1, "", 0, 0, 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank faction error = %v, want ErrInvalidInput", err)
	}
	if err := arbiter.Vacate(1, "red", -1, 0, 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("negative frame error = %v, want ErrInvalidInput", err)
	}
	mustVacateSeat(t, arbiter, 1, "red", 0, 10, 5)
	seat, ok := arbiter.Seat(1)
	if !ok || seat.Faction != "red" || seat.Occupant != "" || seat.IsBot {
		t.Fatalf("vacant seat = %+v/%v, want empty red seat", seat, ok)
	}
	if seat.Position != 10 || seat.Score != 5 {
		t.Fatalf("vacant seat carry = %+v, want position 10 and score 5", seat)
	}
	if err := arbiter.Vacate(1, "red", 1, 10, 5); !errors.Is(err, impl.ErrSeatVacant) {
		t.Fatalf("second vacancy error = %v, want ErrSeatVacant", err)
	}
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	mustAdvanceFrame(t, arbiter, 2)
	if err := arbiter.Vacate(1, "red", 3, 10, 5); !errors.Is(err, impl.ErrSeatOccupied) {
		t.Fatalf("vacate with bot error = %v, want ErrSeatOccupied", err)
	}
}

func TestNoBotBeforeVacancyFrames(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 0, 0)
	first := mustAdvanceFrame(t, arbiter, 0)
	second := mustAdvanceFrame(t, arbiter, 1)
	if len(first.CreatedBots) != 0 || len(second.CreatedBots) != 0 {
		t.Fatalf("early creation = %v/%v, want none before the vacancy frame budget", first.CreatedBots, second.CreatedBots)
	}
	if seat, _ := arbiter.Seat(1); seat.Occupant != "" {
		t.Fatalf("seat before budget = %+v, want no bot", seat)
	}
	third := mustAdvanceFrame(t, arbiter, 2)
	if len(third.CreatedBots) != 1 {
		t.Fatalf("bots at frame 2 = %v, want exactly one", third.CreatedBots)
	}
	seat, _ := arbiter.Seat(1)
	if !seat.IsBot || seat.Occupant != third.CreatedBots[0] {
		t.Fatalf("seat at frame 2 = %+v, want bot %q", seat, third.CreatedBots[0])
	}
}

func TestBotInheritsSeatState(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 2, "blue", 0, 7, 42)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	report := mustAdvanceFrame(t, arbiter, 2)
	if len(report.CreatedBots) != 1 {
		t.Fatalf("created bots = %v, want one", report.CreatedBots)
	}
	botID := report.CreatedBots[0]
	bot, ok := arbiter.Bot(botID)
	if !ok {
		t.Fatalf("Bot(%q) not found", botID)
	}
	if bot.Seat != 2 || bot.Faction != "blue" || bot.Position != 7 || bot.Score != 42 {
		t.Fatalf("bot = %+v, want seat 2 blue at position 7 with score 42", bot)
	}
	if bot.Segment != 1 || bot.Renewals != 0 || bot.ExpiresFrame != 5 || !bot.Active {
		t.Fatalf("bot credential = %+v, want segment 1 expiring at frame 5", bot)
	}
	seat, _ := arbiter.Seat(2)
	if seat.Occupant != botID || !seat.IsBot || seat.Position != 7 || seat.Score != 42 {
		t.Fatalf("seat = %+v, want the bot holding the inherited state", seat)
	}
	if _, ok := arbiter.Seat(99); ok {
		t.Fatal("Seat reported an unknown seat")
	}
	if _, ok := arbiter.Bot("bot-ghost"); ok {
		t.Fatal("Bot reported an unknown credential")
	}
}

func TestBotCapRejectsCreation(t *testing.T) {
	arbiter := impl.NewBackfillBotArbiter(impl.BackfillConfig{
		VacancyFrames:   3,
		SegmentFrames:   3,
		MaxRenewals:     2,
		MaxBotsPerMatch: 1,
	})
	mustVacateSeat(t, arbiter, 1, "red", 0, 0, 0)
	mustVacateSeat(t, arbiter, 2, "blue", 0, 0, 0)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	report := mustAdvanceFrame(t, arbiter, 2)
	if len(report.CreatedBots) != 1 {
		t.Fatalf("created bots = %v, want exactly one under the cap", report.CreatedBots)
	}
	first, _ := arbiter.Seat(1)
	second, _ := arbiter.Seat(2)
	if !first.IsBot {
		t.Fatalf("seat 1 = %+v, want the first bot", first)
	}
	if second.Occupant != "" || second.IsBot {
		t.Fatalf("seat 2 = %+v, want to stay vacant under the bot cap", second)
	}
	if stats := arbiter.Stats(); stats.CreatedBots != 1 || stats.ActiveBots != 1 {
		t.Fatalf("stats = %+v, want one created and one active bot", stats)
	}
}

func TestSegmentBoundaryRenews(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 0, 0)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	created := mustAdvanceFrame(t, arbiter, 2)
	if len(created.CreatedBots) != 1 {
		t.Fatalf("created bots = %v, want one", created.CreatedBots)
	}
	botID := created.CreatedBots[0]
	mustAdvanceFrame(t, arbiter, 3)
	mustAdvanceFrame(t, arbiter, 4)
	report := mustAdvanceFrame(t, arbiter, 5)
	if len(report.RenewedBots) != 1 || report.RenewedBots[0] != botID {
		t.Fatalf("renewed bots = %v, want %q", report.RenewedBots, botID)
	}
	bot, _ := arbiter.Bot(botID)
	if bot.Segment != 2 || bot.Renewals != 1 || bot.ExpiresFrame != 8 || !bot.Active {
		t.Fatalf("renewed bot = %+v, want segment 2 expiring at frame 8", bot)
	}
}

func TestRenewalExhaustionRecycles(t *testing.T) {
	arbiter := impl.NewBackfillBotArbiter(impl.BackfillConfig{
		VacancyFrames:   3,
		SegmentFrames:   3,
		MaxRenewals:     1,
		MaxBotsPerMatch: 4,
	})
	mustVacateSeat(t, arbiter, 1, "red", 0, 4, 8)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	created := mustAdvanceFrame(t, arbiter, 2)
	botID := created.CreatedBots[0]
	firstBoundary := mustAdvanceFrame(t, arbiter, 5)
	if len(firstBoundary.RenewedBots) != 1 {
		t.Fatalf("first boundary renewals = %v, want one", firstBoundary.RenewedBots)
	}
	mustAdvanceFrame(t, arbiter, 6)
	mustAdvanceFrame(t, arbiter, 7)
	recycle := mustAdvanceFrame(t, arbiter, 8)
	if len(recycle.RecycledBots) != 1 || recycle.RecycledBots[0] != botID {
		t.Fatalf("recycled bots = %v, want %q", recycle.RecycledBots, botID)
	}
	if bot, _ := arbiter.Bot(botID); bot.Active {
		t.Fatalf("recycled bot = %+v, want an inactive credential", bot)
	}
	if seat, _ := arbiter.Seat(1); seat.Occupant != "" || seat.IsBot {
		t.Fatalf("seat after recycle = %+v, want a vacant seat", seat)
	}
	mustAdvanceFrame(t, arbiter, 9)
	recreated := mustAdvanceFrame(t, arbiter, 10)
	if len(recreated.CreatedBots) != 1 || recreated.CreatedBots[0] == botID {
		t.Fatalf("recreated bots = %v, want a fresh bot", recreated.CreatedBots)
	}
	if stats := arbiter.Stats(); stats.CreatedBots != 2 || stats.Recycled != 1 {
		t.Fatalf("stats = %+v, want two created and one recycled bot", stats)
	}
}

func TestCandidateAtBoundaryReplaces(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 7, 42)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	created := mustAdvanceFrame(t, arbiter, 2)
	botID := created.CreatedBots[0]
	if err := arbiter.JoinCandidate("p1", "red", 3); err != nil {
		t.Fatalf("JoinCandidate failed: %v", err)
	}
	mustAdvanceFrame(t, arbiter, 3)
	mustAdvanceFrame(t, arbiter, 4)
	report := mustAdvanceFrame(t, arbiter, 5)
	if len(report.ReplacedBots) != 1 || report.ReplacedBots[0] != botID {
		t.Fatalf("replaced bots = %v, want %q", report.ReplacedBots, botID)
	}
	seat, _ := arbiter.Seat(1)
	if seat.Occupant != "p1" || seat.IsBot {
		t.Fatalf("seat after replacement = %+v, want p1 as the human occupant", seat)
	}
	if seat.Position != 7 || seat.Score != 42 || seat.Faction != "red" {
		t.Fatalf("seat after replacement = %+v, want the bot position and score", seat)
	}
	if bot, _ := arbiter.Bot(botID); bot.Active {
		t.Fatalf("bot after replacement = %+v, want a terminated credential", bot)
	}
	if stats := arbiter.Stats(); stats.Replacements != 1 {
		t.Fatalf("stats = %+v, want one replacement", stats)
	}
}

func TestCandidateOrder(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 0, 0)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	mustAdvanceFrame(t, arbiter, 2)
	if err := arbiter.JoinCandidate("p-late", "red", 2); err != nil {
		t.Fatalf("JoinCandidate(p-late) failed: %v", err)
	}
	if err := arbiter.JoinCandidate("p-a", "red", 2); err != nil {
		t.Fatalf("JoinCandidate(p-a) failed: %v", err)
	}
	if err := arbiter.JoinCandidate("p-early", "red", 1); err != nil {
		t.Fatalf("JoinCandidate(p-early) failed: %v", err)
	}
	mustAdvanceFrame(t, arbiter, 3)
	mustAdvanceFrame(t, arbiter, 4)
	report := mustAdvanceFrame(t, arbiter, 5)
	if len(report.ReplacedBots) != 1 {
		t.Fatalf("replaced bots = %v, want one replacement", report.ReplacedBots)
	}
	seat, _ := arbiter.Seat(1)
	if seat.Occupant != "p-early" {
		t.Fatalf("replacement occupant = %q, want the earliest join frame", seat.Occupant)
	}
}

func TestFactionMismatch(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 0, 0)
	if err := arbiter.JoinCandidate("p-blue", "blue", 1); err != nil {
		t.Fatalf("JoinCandidate failed: %v", err)
	}
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	created := mustAdvanceFrame(t, arbiter, 2)
	botID := created.CreatedBots[0]
	mustAdvanceFrame(t, arbiter, 3)
	mustAdvanceFrame(t, arbiter, 4)
	report := mustAdvanceFrame(t, arbiter, 5)
	if len(report.ReplacedBots) != 0 {
		t.Fatalf("replaced bots = %v, want none for a mismatched faction", report.ReplacedBots)
	}
	if len(report.RenewedBots) != 1 || report.RenewedBots[0] != botID {
		t.Fatalf("renewed bots = %v, want %q", report.RenewedBots, botID)
	}
	seat, _ := arbiter.Seat(1)
	if !seat.IsBot || seat.Occupant != botID {
		t.Fatalf("seat = %+v, want the bot still holding it", seat)
	}
}

func TestSequentialFrames(t *testing.T) {
	arbiter := newBackfillArbiter()
	if _, err := arbiter.AdvanceFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("first frame error = %v, want ErrFrameOrder", err)
	}
	mustVacateSeat(t, arbiter, 1, "red", 0, 0, 0)
	mustAdvanceFrame(t, arbiter, 0)
	if _, err := arbiter.AdvanceFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("skipped frame error = %v, want ErrFrameOrder", err)
	}
	mustAdvanceFrame(t, arbiter, 1)
}

func TestEndMatchTerminatesBots(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 1, 2)
	mustVacateSeat(t, arbiter, 2, "blue", 0, 3, 4)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	created := mustAdvanceFrame(t, arbiter, 2)
	if len(created.CreatedBots) != 2 {
		t.Fatalf("created bots = %v, want two", created.CreatedBots)
	}
	report, err := arbiter.EndMatch(2)
	if err != nil {
		t.Fatalf("EndMatch failed: %v", err)
	}
	if len(report.TerminatedBots) != 2 {
		t.Fatalf("terminated bots = %v, want two", report.TerminatedBots)
	}
	for _, botID := range report.TerminatedBots {
		bot, ok := arbiter.Bot(botID)
		if !ok || bot.Active {
			t.Fatalf("bot %q after end = %+v/%v, want an inactive credential", botID, bot, ok)
		}
	}
	if seat, _ := arbiter.Seat(1); seat.Occupant != "" || seat.IsBot {
		t.Fatalf("seat 1 after end = %+v, want vacant", seat)
	}
	if _, err := arbiter.AdvanceFrame(3); !errors.Is(err, impl.ErrMatchEnded) {
		t.Fatalf("frame after end error = %v, want ErrMatchEnded", err)
	}
	if _, err := arbiter.EndMatch(3); !errors.Is(err, impl.ErrMatchEnded) {
		t.Fatalf("second end error = %v, want ErrMatchEnded", err)
	}
}

func TestEndMatchBeforeBots(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 0, 0)
	report, err := arbiter.EndMatch(0)
	if err != nil {
		t.Fatalf("EndMatch failed: %v", err)
	}
	if len(report.TerminatedBots) != 0 {
		t.Fatalf("terminated bots = %v, want none", report.TerminatedBots)
	}
	if stats := arbiter.Stats(); stats.ActiveBots != 0 {
		t.Fatalf("stats = %+v, want no active bots", stats)
	}
}

func TestJoinCandidateValidation(t *testing.T) {
	arbiter := newBackfillArbiter()
	if err := arbiter.JoinCandidate("", "red", 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank player error = %v, want ErrInvalidInput", err)
	}
	if err := arbiter.JoinCandidate("p1", "", 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank faction error = %v, want ErrInvalidInput", err)
	}
	if err := arbiter.JoinCandidate("p1", "red", -1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("negative join frame error = %v, want ErrInvalidInput", err)
	}
	if err := arbiter.JoinCandidate("p1", "red", 0); err != nil {
		t.Fatalf("valid candidate failed: %v", err)
	}
	if err := arbiter.JoinCandidate("p1", "red", 1); !errors.Is(err, impl.ErrCandidateExists) {
		t.Fatalf("duplicate candidate error = %v, want ErrCandidateExists", err)
	}
	if stats := arbiter.Stats(); stats.Candidates != 1 {
		t.Fatalf("stats = %+v, want one candidate", stats)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 7, 42)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	created := mustAdvanceFrame(t, arbiter, 2)
	botID := created.CreatedBots[0]
	if err := arbiter.JoinCandidate("p1", "red", 3); err != nil {
		t.Fatalf("JoinCandidate failed: %v", err)
	}
	data, err := arbiter.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBackfillArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	wantSeat, _ := arbiter.Seat(1)
	gotSeat, ok := restored.Seat(1)
	if !ok || gotSeat != wantSeat {
		t.Fatalf("restored seat = %+v/%v, want %+v", gotSeat, ok, wantSeat)
	}
	wantBot, _ := arbiter.Bot(botID)
	gotBot, ok := restored.Bot(botID)
	if !ok || gotBot != wantBot {
		t.Fatalf("restored bot = %+v/%v, want %+v", gotBot, ok, wantBot)
	}
	mustAdvanceFrame(t, restored, 3)
	mustAdvanceFrame(t, restored, 4)
	report := mustAdvanceFrame(t, restored, 5)
	if len(report.ReplacedBots) != 1 || report.ReplacedBots[0] != botID {
		t.Fatalf("replacement after restore = %v, want %q", report.ReplacedBots, botID)
	}
	if seat, _ := restored.Seat(1); seat.Occupant != "p1" {
		t.Fatalf("seat after restored replacement = %+v, want p1", seat)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	arbiter := newBackfillArbiter()
	mustVacateSeat(t, arbiter, 1, "red", 0, 5, 9)
	mustAdvanceFrame(t, arbiter, 0)
	mustAdvanceFrame(t, arbiter, 1)
	created := mustAdvanceFrame(t, arbiter, 2)
	botID := created.CreatedBots[0]
	beforeSeat, _ := arbiter.Seat(1)
	beforeBot, _ := arbiter.Bot(botID)
	if err := arbiter.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := arbiter.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	afterSeat, ok := arbiter.Seat(1)
	if !ok || afterSeat != beforeSeat {
		t.Fatalf("seat after bad restore = %+v/%v, want %+v", afterSeat, ok, beforeSeat)
	}
	if afterBot, ok := arbiter.Bot(botID); !ok || afterBot != beforeBot {
		t.Fatalf("bot after bad restore = %+v/%v, want %+v", afterBot, ok, beforeBot)
	}
}
