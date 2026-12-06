package task

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	impl "gsb/batch64-go-game-other-03"
)

func newLoadoutCodec(currentVersion, maxLength, maxSlots, maxMigrations int) *impl.LoadoutShareCodec {
	return impl.NewLoadoutShareCodec(impl.ShareCodecConfig{
		CurrentVersion: currentVersion,
		MaxCodeLength:  maxLength,
		MaxSlots:       maxSlots,
		MaxMigrations:  maxMigrations,
	})
}

func raidLoadout() impl.Loadout {
	return impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{
		{Slot: "weapon", Item: "sword", Count: 1},
		{Slot: "helm", Item: "helm-01", Count: 1},
		{Slot: "weapon", Item: "shield", Count: 2},
	}}
}

func mustExportLoadout(t *testing.T, c *impl.LoadoutShareCodec, loadout impl.Loadout) string {
	t.Helper()
	code, err := c.Export(loadout)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	return code
}

func TestValidateLoadout(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	base := raidLoadout()

	bad := base
	bad.Name = ""
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("blank name error = %v, want ErrInvalidLoadout", err)
	}
	bad = base
	bad.Items = nil
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("empty item list error = %v, want ErrInvalidLoadout", err)
	}
	bad = base
	bad.Items = []impl.LoadoutItem{{Slot: " ", Item: "sword", Count: 1}}
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("blank slot error = %v, want ErrInvalidLoadout", err)
	}
	bad = base
	bad.Items = []impl.LoadoutItem{{Slot: "weapon", Item: "", Count: 1}}
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("blank item error = %v, want ErrInvalidLoadout", err)
	}
	bad = base
	bad.Items = []impl.LoadoutItem{{Slot: "weapon", Item: "sword", Count: 0}}
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("zero count error = %v, want ErrInvalidLoadout", err)
	}
	bad = base
	bad.Items = []impl.LoadoutItem{{Slot: "weapon", Item: "sword", Count: 100}}
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("over count error = %v, want ErrInvalidLoadout", err)
	}
	bad = base
	bad.Items = append(append([]impl.LoadoutItem(nil), base.Items...), impl.LoadoutItem{Slot: "weapon", Item: "sword", Count: 2})
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("duplicate slot item error = %v, want ErrInvalidLoadout", err)
	}
	bad = impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{
		{Slot: "a", Item: "x", Count: 1},
		{Slot: "b", Item: "x", Count: 1},
		{Slot: "c", Item: "x", Count: 1},
		{Slot: "d", Item: "x", Count: 1},
	}}
	if err := c.Validate(bad); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("slot limit error = %v, want ErrInvalidLoadout", err)
	}
	if err := c.Validate(base); err != nil {
		t.Fatalf("valid loadout rejected: %v", err)
	}
}

func TestExportProducesParseableCode(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	code := mustExportLoadout(t, c, raidLoadout())
	if code == "" {
		t.Fatal("Export returned an empty code")
	}
	if len(code) > 512 {
		t.Fatalf("code length = %d, want at most 512", len(code))
	}
	version, err := c.CodeVersion(code)
	if err != nil {
		t.Fatalf("CodeVersion failed: %v", err)
	}
	if version != 2 {
		t.Fatalf("code version = %d, want 2", version)
	}
}

func TestExportIsCanonicalAndDeterministic(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	first := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{
		{Slot: "weapon", Item: "sword", Count: 1},
		{Slot: "helm", Item: "helm-01", Count: 1},
		{Slot: "weapon", Item: "shield", Count: 2},
	}}
	second := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{
		{Slot: "weapon", Item: "shield", Count: 2},
		{Slot: "weapon", Item: "sword", Count: 1},
		{Slot: "helm", Item: "helm-01", Count: 1},
	}}
	if mustExportLoadout(t, c, first) != mustExportLoadout(t, c, second) {
		t.Fatal("the same items in a different order produced different codes")
	}
}

func TestExportRejectsInvalidLoadout(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	code, err := c.Export(impl.Loadout{Name: "raid"})
	if !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("invalid export error = %v, want ErrInvalidLoadout", err)
	}
	if code != "" {
		t.Fatalf("invalid export returned code %q, want empty", code)
	}
}

func TestExportHonorsCodeLengthLimit(t *testing.T) {
	c := newLoadoutCodec(2, 20, 3, 3)
	code, err := c.Export(raidLoadout())
	if !errors.Is(err, impl.ErrCodeTooLong) {
		t.Fatalf("length limit error = %v, want ErrCodeTooLong", err)
	}
	if code != "" {
		t.Fatalf("over-long export returned code %q, want empty", code)
	}
}

func TestImportRoundTrip(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	if err := c.SetLocalLoadout(impl.Loadout{Name: "local", Items: []impl.LoadoutItem{{Slot: "weapon", Item: "old", Count: 1}}}); err != nil {
		t.Fatalf("SetLocalLoadout failed: %v", err)
	}
	code := mustExportLoadout(t, c, raidLoadout())
	result, err := c.Import(code)
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if result.Version != 2 || result.FromVersion != 2 || result.Migrated || result.Steps != 0 {
		t.Fatalf("import result = %+v, want a direct version 2 import", result)
	}
	if result.Slots != 2 || result.CodeLength != len(code) {
		t.Fatalf("import result = %+v, want two slots and code length %d", result, len(code))
	}
	want := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{
		{Slot: "helm", Item: "helm-01", Count: 1},
		{Slot: "weapon", Item: "shield", Count: 2},
		{Slot: "weapon", Item: "sword", Count: 1},
	}}
	if got := c.LocalLoadout(); !reflect.DeepEqual(got, want) {
		t.Fatalf("local loadout = %+v, want %+v", got, want)
	}
}

func TestImportRejectsTamperedCode(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	before := impl.Loadout{Name: "local", Items: []impl.LoadoutItem{{Slot: "weapon", Item: "old", Count: 1}}}
	if err := c.SetLocalLoadout(before); err != nil {
		t.Fatalf("SetLocalLoadout failed: %v", err)
	}
	code := mustExportLoadout(t, c, raidLoadout())
	last := code[len(code)-1]
	replacement := byte('0')
	if last == '0' {
		replacement = '1'
	}
	tampered := code[:len(code)-1] + string(replacement)
	if _, err := c.Import(tampered); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("tampered code error = %v, want ErrDigestMismatch", err)
	}
	if got := c.LocalLoadout(); !reflect.DeepEqual(got, before) {
		t.Fatalf("local loadout after tampered import = %+v, want %+v", got, before)
	}
}

func TestImportRejectsMalformedCode(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	before := impl.Loadout{Name: "local", Items: []impl.LoadoutItem{{Slot: "weapon", Item: "old", Count: 1}}}
	if err := c.SetLocalLoadout(before); err != nil {
		t.Fatalf("SetLocalLoadout failed: %v", err)
	}
	code := mustExportLoadout(t, c, raidLoadout())
	dot := strings.IndexByte(code, '.')
	if dot <= 0 {
		t.Fatalf("exported code %q has no prefix separator", code)
	}
	cases := []string{
		"",
		"not-a-code",
		"a.b",
		"a.b.c.d.e",
		"#" + code[dot:],
	}
	for _, candidate := range cases {
		if _, err := c.Import(candidate); !errors.Is(err, impl.ErrMalformedCode) {
			t.Fatalf("Import(%q) error = %v, want ErrMalformedCode", candidate, err)
		}
	}
	if got := c.LocalLoadout(); !reflect.DeepEqual(got, before) {
		t.Fatalf("local loadout after malformed imports = %+v, want %+v", got, before)
	}
}

func TestImportRejectsOverLongCode(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 3)
	if _, err := c.Import(strings.Repeat("x", 513)); !errors.Is(err, impl.ErrCodeTooLong) {
		t.Fatalf("over-long code error = %v, want ErrCodeTooLong", err)
	}
}

func TestImportMigratesOldVersion(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 4)
	migration := impl.LoadoutMigration{
		FromVersion: 1,
		ToVersion:   2,
		SlotRenames: map[string]string{"main": "primary"},
		ItemRenames: map[string]string{"sword": "sword-v2"},
	}
	if err := c.RegisterMigration(migration); err != nil {
		t.Fatalf("RegisterMigration failed: %v", err)
	}
	old := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{
		{Slot: "main", Item: "sword", Count: 1},
		{Slot: "main", Item: "shield", Count: 2},
	}}
	code, err := c.ExportVersion(old, 1)
	if err != nil {
		t.Fatalf("ExportVersion failed: %v", err)
	}
	result, err := c.Import(code)
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if result.Version != 2 || result.FromVersion != 1 || !result.Migrated || result.Steps != 1 {
		t.Fatalf("import result = %+v, want a one-step migration from version 1", result)
	}
	want := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{
		{Slot: "primary", Item: "shield", Count: 2},
		{Slot: "primary", Item: "sword-v2", Count: 1},
	}}
	if got := c.LocalLoadout(); !reflect.DeepEqual(got, want) {
		t.Fatalf("local loadout = %+v, want %+v", got, want)
	}
}

func TestImportAppliesMultiStepMigration(t *testing.T) {
	c := newLoadoutCodec(3, 512, 3, 4)
	if err := c.RegisterMigration(impl.LoadoutMigration{
		FromVersion: 1,
		ToVersion:   2,
		SlotRenames: map[string]string{"main": "primary"},
		ItemRenames: map[string]string{"sword": "sword-v2"},
	}); err != nil {
		t.Fatalf("first RegisterMigration failed: %v", err)
	}
	if err := c.RegisterMigration(impl.LoadoutMigration{
		FromVersion: 2,
		ToVersion:   3,
		SlotRenames: map[string]string{"primary": "core"},
		ItemRenames: map[string]string{"sword-v2": "sword-v3"},
	}); err != nil {
		t.Fatalf("second RegisterMigration failed: %v", err)
	}
	old := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{{Slot: "main", Item: "sword", Count: 1}}}
	code, err := c.ExportVersion(old, 1)
	if err != nil {
		t.Fatalf("ExportVersion failed: %v", err)
	}
	result, err := c.Import(code)
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if result.Version != 3 || result.FromVersion != 1 || result.Steps != 2 {
		t.Fatalf("import result = %+v, want two migration steps", result)
	}
	want := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{{Slot: "core", Item: "sword-v3", Count: 1}}}
	if got := c.LocalLoadout(); !reflect.DeepEqual(got, want) {
		t.Fatalf("local loadout = %+v, want %+v", got, want)
	}
}

func TestImportRequiresContiguousMigrationChain(t *testing.T) {
	c := newLoadoutCodec(3, 512, 3, 4)
	if err := c.RegisterMigration(impl.LoadoutMigration{FromVersion: 1, ToVersion: 2}); err != nil {
		t.Fatalf("RegisterMigration failed: %v", err)
	}
	before := impl.Loadout{Name: "local", Items: []impl.LoadoutItem{{Slot: "weapon", Item: "old", Count: 1}}}
	if err := c.SetLocalLoadout(before); err != nil {
		t.Fatalf("SetLocalLoadout failed: %v", err)
	}
	code, err := c.ExportVersion(raidLoadout(), 1)
	if err != nil {
		t.Fatalf("ExportVersion failed: %v", err)
	}
	if _, err := c.Import(code); !errors.Is(err, impl.ErrMigrationMissing) {
		t.Fatalf("missing migration error = %v, want ErrMigrationMissing", err)
	}
	if got := c.LocalLoadout(); !reflect.DeepEqual(got, before) {
		t.Fatalf("local loadout after missing migration = %+v, want %+v", got, before)
	}
}

func TestRegisterMigrationValidation(t *testing.T) {
	c := newLoadoutCodec(3, 512, 3, 2)
	if err := c.RegisterMigration(impl.LoadoutMigration{FromVersion: 1, ToVersion: 3}); !errors.Is(err, impl.ErrInvalidMigration) {
		t.Fatalf("skipped version error = %v, want ErrInvalidMigration", err)
	}
	if err := c.RegisterMigration(impl.LoadoutMigration{FromVersion: 0, ToVersion: 1}); !errors.Is(err, impl.ErrInvalidMigration) {
		t.Fatalf("zero source version error = %v, want ErrInvalidMigration", err)
	}
	if err := c.RegisterMigration(impl.LoadoutMigration{FromVersion: 2, ToVersion: 4}); !errors.Is(err, impl.ErrInvalidMigration) {
		t.Fatalf("future target version error = %v, want ErrInvalidMigration", err)
	}
	valid := impl.LoadoutMigration{FromVersion: 1, ToVersion: 2, SlotRenames: map[string]string{"main": "primary"}}
	if err := c.RegisterMigration(valid); err != nil {
		t.Fatalf("valid RegisterMigration failed: %v", err)
	}
	if err := c.RegisterMigration(valid); !errors.Is(err, impl.ErrMigrationExists) {
		t.Fatalf("duplicate migration error = %v, want ErrMigrationExists", err)
	}
	migrations := c.Migrations()
	if len(migrations) != 1 || migrations[0].FromVersion != 1 || migrations[0].ToVersion != 2 {
		t.Fatalf("Migrations = %+v, want one step from 1 to 2", migrations)
	}
}

func TestImportRejectsInvalidMigratedLoadoutAtomically(t *testing.T) {
	c := newLoadoutCodec(2, 512, 3, 4)
	if err := c.RegisterMigration(impl.LoadoutMigration{
		FromVersion: 1,
		ToVersion:   2,
		DropSlots:   []string{"main"},
	}); err != nil {
		t.Fatalf("RegisterMigration failed: %v", err)
	}
	before := impl.Loadout{Name: "local", Items: []impl.LoadoutItem{{Slot: "weapon", Item: "old", Count: 1}}}
	if err := c.SetLocalLoadout(before); err != nil {
		t.Fatalf("SetLocalLoadout failed: %v", err)
	}
	old := impl.Loadout{Name: "raid", Items: []impl.LoadoutItem{{Slot: "main", Item: "sword", Count: 1}}}
	code, err := c.ExportVersion(old, 1)
	if err != nil {
		t.Fatalf("ExportVersion failed: %v", err)
	}
	if _, err := c.Import(code); !errors.Is(err, impl.ErrInvalidLoadout) {
		t.Fatalf("invalid migrated loadout error = %v, want ErrInvalidLoadout", err)
	}
	if got := c.LocalLoadout(); !reflect.DeepEqual(got, before) {
		t.Fatalf("local loadout after failed migration = %+v, want %+v", got, before)
	}
}

func TestSnapshotRestorePreservesCodec(t *testing.T) {
	c := newLoadoutCodec(3, 512, 3, 3)
	if err := c.RegisterMigration(impl.LoadoutMigration{FromVersion: 1, ToVersion: 2}); err != nil {
		t.Fatalf("RegisterMigration failed: %v", err)
	}
	if err := c.SetLocalLoadout(raidLoadout()); err != nil {
		t.Fatalf("SetLocalLoadout failed: %v", err)
	}
	code := mustExportLoadout(t, c, raidLoadout())
	if _, err := c.Import(code); err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLoadoutCodec(3, 512, 3, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.LocalLoadout(), c.LocalLoadout(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored local loadout = %+v, want %+v", got, want)
	}
	if got, want := restored.Migrations(), c.Migrations(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored migrations = %+v, want %+v", got, want)
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got, want := restored.LocalLoadout(), c.LocalLoadout(); !reflect.DeepEqual(got, want) {
		t.Fatalf("local loadout after bad restore = %+v, want %+v", got, want)
	}
}
