package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-other-01"
)

func newCharacterRegistry() *impl.CharacterSlotRegistry {
	return impl.NewCharacterSlotRegistry(impl.CharacterSlotConfig{
		SlotsPerAccount: 3,
		RetentionFrames: 5,
		MaxNameLength:   8,
	})
}

func mustCreateCharacter(t *testing.T, r *impl.CharacterSlotRegistry, req impl.CreateCharacterRequest) impl.Character {
	t.Helper()
	character, err := r.CreateCharacter(req)
	if err != nil {
		t.Fatalf("CreateCharacter(%+v) failed: %v", req, err)
	}
	return character
}

func TestConfigAndFrameClock(t *testing.T) {
	cfg := impl.CharacterSlotConfig{SlotsPerAccount: 3, RetentionFrames: 5, MaxNameLength: 8}
	r := impl.NewCharacterSlotRegistry(cfg)
	if r.Config() != cfg {
		t.Fatalf("Config = %+v, want %+v", r.Config(), cfg)
	}
	if err := r.SetFrame(10); err != nil {
		t.Fatalf("SetFrame(10) failed: %v", err)
	}
	if err := r.SetFrame(9); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("backwards frame error = %v, want ErrFrameRegression", err)
	}
	if err := r.SetFrame(10); err != nil {
		t.Fatalf("SetFrame to the same frame failed: %v", err)
	}
	if err := r.SetFrame(-1); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("negative frame error = %v, want ErrFrameRegression", err)
	}
}

func TestCreateCharacterValidatesInput(t *testing.T) {
	r := newCharacterRegistry()
	base := impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"}

	bad := base
	bad.RequestID = " "
	if _, err := r.CreateCharacter(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request id error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.AccountID = ""
	if _, err := r.CreateCharacter(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Name = " "
	if _, err := r.CreateCharacter(bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Slot = -1
	if _, err := r.CreateCharacter(bad); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("negative slot error = %v, want ErrSlotOutOfRange", err)
	}
	bad = base
	bad.Slot = 3
	if _, err := r.CreateCharacter(bad); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("slot at the limit error = %v, want ErrSlotOutOfRange", err)
	}
	if _, err := r.CreateCharacter(base); err != nil {
		t.Fatalf("valid CreateCharacter failed: %v", err)
	}
}

func TestCreateCharacterOccupiesSlotAndName(t *testing.T) {
	r := newCharacterRegistry()
	if err := r.SetFrame(0); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	req := impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"}
	character := mustCreateCharacter(t, r, req)
	if character.Status != impl.CharacterActive || character.Slot != 0 || character.Name != "Aria" || character.AccountID != "acc-1" {
		t.Fatalf("created character = %+v, want an active Aria in slot 0", character)
	}
	if character.CreatedAtFrame != 0 {
		t.Fatalf("created at frame = %d, want 0", character.CreatedAtFrame)
	}
	stored, ok := r.CharacterAt("acc-1", 0)
	if !ok || stored.Name != "Aria" || stored.Status != impl.CharacterActive {
		t.Fatalf("CharacterAt = %+v/%v, want the active character", stored, ok)
	}
	account, slot, ok := r.NameOwner("Aria")
	if !ok || account != "acc-1" || slot != 0 {
		t.Fatalf("NameOwner = %q/%d/%v, want acc-1/0/true", account, slot, ok)
	}
	if r.NameAvailable("Aria") {
		t.Fatal("NameAvailable reported the registered name as free")
	}
	want := impl.CharacterRegistryStats{Accounts: 1, Active: 1, Retained: 0, Finalized: 0, Names: 1}
	if got := r.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}

func TestCreateCharacterRejectsDuplicateName(t *testing.T) {
	r := newCharacterRegistry()
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	_, err := r.CreateCharacter(impl.CreateCharacterRequest{RequestID: "req-2", AccountID: "acc-2", Slot: 0, Name: "Aria"})
	if !errors.Is(err, impl.ErrNameTaken) {
		t.Fatalf("duplicate name error = %v, want ErrNameTaken", err)
	}
	if _, ok := r.CharacterAt("acc-2", 0); ok {
		t.Fatal("rejected creation still occupied the second account slot")
	}
	account, slot, ok := r.NameOwner("Aria")
	if !ok || account != "acc-1" || slot != 0 {
		t.Fatalf("NameOwner = %q/%d/%v, want acc-1/0/true", account, slot, ok)
	}
}

func TestCreateCharacterRejectsOccupiedSlot(t *testing.T) {
	r := newCharacterRegistry()
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	_, err := r.CreateCharacter(impl.CreateCharacterRequest{RequestID: "req-2", AccountID: "acc-1", Slot: 0, Name: "Bria"})
	if !errors.Is(err, impl.ErrSlotOccupied) {
		t.Fatalf("occupied slot error = %v, want ErrSlotOccupied", err)
	}
	if _, _, ok := r.NameOwner("Bria"); ok {
		t.Fatal("rejected creation registered the second name")
	}
	if stats := r.Stats(); stats.Active != 1 || stats.Names != 1 {
		t.Fatalf("Stats = %+v, want one active character and one name", stats)
	}
}

func TestCreateCharacterIsIdempotentByRequestID(t *testing.T) {
	r := newCharacterRegistry()
	req := impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"}
	first := mustCreateCharacter(t, r, req)
	second := mustCreateCharacter(t, r, req)
	if first != second {
		t.Fatalf("repeated request returned %+v, want %+v", second, first)
	}
	if stats := r.Stats(); stats.Active != 1 || stats.Names != 1 {
		t.Fatalf("Stats after repeat = %+v, want one character", stats)
	}
	conflict := req
	conflict.Name = "Bria"
	if _, err := r.CreateCharacter(conflict); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting request error = %v, want ErrRequestConflict", err)
	}
	if _, _, ok := r.NameOwner("Bria"); ok {
		t.Fatal("conflicting request registered a second name")
	}
}

func TestCharacterNameLengthBoundary(t *testing.T) {
	r := impl.NewCharacterSlotRegistry(impl.CharacterSlotConfig{SlotsPerAccount: 3, RetentionFrames: 5, MaxNameLength: 5})
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Ariaa"})
	_, err := r.CreateCharacter(impl.CreateCharacterRequest{RequestID: "req-2", AccountID: "acc-1", Slot: 1, Name: "Ariaaa"})
	if !errors.Is(err, impl.ErrNameTooLong) {
		t.Fatalf("over-long name error = %v, want ErrNameTooLong", err)
	}
	if _, ok := r.CharacterAt("acc-1", 1); ok {
		t.Fatal("over-long name still occupied the slot")
	}
}

func TestDeleteCharacterEntersRetention(t *testing.T) {
	r := newCharacterRegistry()
	if err := r.SetFrame(10); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	character, err := r.DeleteCharacter("acc-1", 0)
	if err != nil {
		t.Fatalf("DeleteCharacter failed: %v", err)
	}
	if character.Status != impl.CharacterRetained || character.DeletedAtFrame != 10 || character.RestoreDeadlineFrame != 15 {
		t.Fatalf("deleted character = %+v, want retained until frame 15", character)
	}
	stored, ok := r.CharacterAt("acc-1", 0)
	if !ok || stored.Status != impl.CharacterRetained {
		t.Fatalf("CharacterAt = %+v/%v, want the retained character", stored, ok)
	}
	if stats := r.Stats(); stats.Active != 0 || stats.Retained != 1 {
		t.Fatalf("Stats = %+v, want no active and one retained character", stats)
	}
}

func TestDeleteCharacterRejectsNonActiveCharacter(t *testing.T) {
	r := newCharacterRegistry()
	if _, err := r.DeleteCharacter("acc-ghost", 0); !errors.Is(err, impl.ErrCharacterNotFound) {
		t.Fatalf("unknown character error = %v, want ErrCharacterNotFound", err)
	}
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	if _, err := r.DeleteCharacter("acc-1", 0); err != nil {
		t.Fatalf("first delete failed: %v", err)
	}
	if _, err := r.DeleteCharacter("acc-1", 0); !errors.Is(err, impl.ErrCharacterNotActive) {
		t.Fatalf("second delete error = %v, want ErrCharacterNotActive", err)
	}
}

func TestRestoreCharacterWithinRetention(t *testing.T) {
	r := newCharacterRegistry()
	if err := r.SetFrame(2); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	if err := r.SetFrame(3); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	if _, err := r.DeleteCharacter("acc-1", 0); err != nil {
		t.Fatalf("DeleteCharacter failed: %v", err)
	}
	if err := r.SetFrame(7); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	character, err := r.RestoreCharacter("acc-1", 0)
	if err != nil {
		t.Fatalf("RestoreCharacter failed: %v", err)
	}
	if character.Status != impl.CharacterActive || character.DeletedAtFrame != 0 || character.RestoreDeadlineFrame != 0 {
		t.Fatalf("restored character = %+v, want active without a deadline", character)
	}
	if stats := r.Stats(); stats.Active != 1 || stats.Retained != 0 {
		t.Fatalf("Stats = %+v, want one active character", stats)
	}
}

func TestRestoreCharacterAfterRetentionFails(t *testing.T) {
	r := newCharacterRegistry()
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	if _, err := r.DeleteCharacter("acc-1", 0); err != nil {
		t.Fatalf("DeleteCharacter failed: %v", err)
	}
	if err := r.SetFrame(5); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	if _, err := r.RestoreCharacter("acc-1", 0); !errors.Is(err, impl.ErrRetentionExpired) {
		t.Fatalf("expired restore error = %v, want ErrRetentionExpired", err)
	}
	stored, ok := r.CharacterAt("acc-1", 0)
	if !ok || stored.Status != impl.CharacterRetained {
		t.Fatalf("CharacterAt = %+v/%v, want the retained character", stored, ok)
	}
	if finalized := r.FinalizeDeletions(); finalized != 1 {
		t.Fatalf("FinalizeDeletions = %d, want 1", finalized)
	}
	if _, ok := r.CharacterAt("acc-1", 0); ok {
		t.Fatal("finalised character still occupies its slot")
	}
}

func TestFinalizeDeletionsWaitsForDeadline(t *testing.T) {
	r := newCharacterRegistry()
	if err := r.SetFrame(10); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	if _, err := r.DeleteCharacter("acc-1", 0); err != nil {
		t.Fatalf("DeleteCharacter failed: %v", err)
	}
	if err := r.SetFrame(14); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	if finalized := r.FinalizeDeletions(); finalized != 0 {
		t.Fatalf("FinalizeDeletions before the deadline = %d, want 0", finalized)
	}
	if stored, ok := r.CharacterAt("acc-1", 0); !ok || stored.Status != impl.CharacterRetained {
		t.Fatalf("CharacterAt = %+v/%v, want the retained character", stored, ok)
	}
	if err := r.SetFrame(15); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	if finalized := r.FinalizeDeletions(); finalized != 1 {
		t.Fatalf("FinalizeDeletions at the deadline = %d, want 1", finalized)
	}
	if _, ok := r.CharacterAt("acc-1", 0); ok {
		t.Fatal("expired character still occupies its slot")
	}
	if stats := r.Stats(); stats.Retained != 0 || stats.Finalized != 1 {
		t.Fatalf("Stats = %+v, want one permanent deletion", stats)
	}
}

func TestFinalizeDeletionsReleasesSlotAndName(t *testing.T) {
	r := newCharacterRegistry()
	if err := r.SetFrame(10); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	if _, err := r.DeleteCharacter("acc-1", 0); err != nil {
		t.Fatalf("DeleteCharacter failed: %v", err)
	}
	if err := r.SetFrame(15); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	if finalized := r.FinalizeDeletions(); finalized != 1 {
		t.Fatalf("FinalizeDeletions = %d, want 1", finalized)
	}
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-2", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	account, slot, ok := r.NameOwner("Aria")
	if !ok || account != "acc-1" || slot != 0 {
		t.Fatalf("NameOwner = %q/%d/%v, want the released name", account, slot, ok)
	}
}

func TestSnapshotRestorePreservesRegistry(t *testing.T) {
	r := newCharacterRegistry()
	if err := r.SetFrame(20); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"})
	mustCreateCharacter(t, r, impl.CreateCharacterRequest{RequestID: "req-2", AccountID: "acc-2", Slot: 0, Name: "Bria"})
	if _, err := r.DeleteCharacter("acc-2", 0); err != nil {
		t.Fatalf("DeleteCharacter failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCharacterRegistry()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if character, ok := restored.CharacterAt("acc-1", 0); !ok || character.Status != impl.CharacterActive {
		t.Fatalf("restored active character = %+v/%v", character, ok)
	}
	if character, ok := restored.CharacterAt("acc-2", 0); !ok || character.Status != impl.CharacterRetained {
		t.Fatalf("restored retained character = %+v/%v", character, ok)
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if character, ok := restored.CharacterAt("acc-1", 0); !ok || character.Status != impl.CharacterActive {
		t.Fatalf("character after bad restore = %+v/%v, want active", character, ok)
	}
}

func TestConcurrentCreateSameRequest(t *testing.T) {
	r := newCharacterRegistry()
	req := impl.CreateCharacterRequest{RequestID: "req-1", AccountID: "acc-1", Slot: 0, Name: "Aria"}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.Character, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			character, err := r.CreateCharacter(req)
			results <- character
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent create error = %v", err)
		}
	}
	var first impl.Character
	for character := range results {
		if first.Name == "" {
			first = character
			continue
		}
		if character != first {
			t.Fatalf("concurrent result = %+v, want %+v", character, first)
		}
	}
	if stats := r.Stats(); stats.Active != 1 || stats.Names != 1 {
		t.Fatalf("Stats = %+v, want exactly one character", stats)
	}
}
