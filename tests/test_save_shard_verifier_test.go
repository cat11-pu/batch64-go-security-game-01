package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-12"
)

func newShardVerifier() *impl.SaveShardVerifier {
	return impl.NewSaveShardVerifier(impl.VerifierConfig{
		MaxShardSize:   4,
		Redundancy:     1,
		MaxConsecutive: 1,
	})
}

func mustWriteShardSave(t *testing.T, v *impl.SaveShardVerifier, saveID, content string) impl.SaveLayout {
	t.Helper()
	layout, err := v.WriteSave(saveID, []byte(content))
	if err != nil {
		t.Fatalf("WriteSave(%q) failed: %v", saveID, err)
	}
	return layout
}

func mustSaveShard(t *testing.T, v *impl.SaveShardVerifier, saveID string, index int) impl.Shard {
	t.Helper()
	shard, ok := v.Shard(saveID, index)
	if !ok {
		t.Fatalf("Shard(%q, %d) not found", saveID, index)
	}
	return shard
}

func tamperSaveShard(t *testing.T, v *impl.SaveShardVerifier, saveID string, index int) {
	t.Helper()
	original := mustSaveShard(t, v, saveID, index)
	bad := impl.Shard{Index: index, Data: []byte("XXXX"), Digest: original.Digest}
	if err := v.PutShard(saveID, bad); err != nil {
		t.Fatalf("PutShard(%q, %d) failed: %v", saveID, index, err)
	}
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestWriteSaveSplitsOrderedShards(t *testing.T) {
	v := newShardVerifier()
	if _, err := v.WriteSave("", []byte("x")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank save error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.WriteSave("save-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty content error = %v, want ErrInvalidRequest", err)
	}
	layout := mustWriteShardSave(t, v, "save-1", "abcdefghij")
	if layout.Shards != 3 || layout.TotalBytes != 10 || layout.Redundancy != 1 {
		t.Fatalf("layout = %+v, want 3 shards, 10 bytes and one redundant copy", layout)
	}
	if _, err := v.WriteSave("save-1", []byte("again")); !errors.Is(err, impl.ErrSaveExists) {
		t.Fatalf("duplicate save error = %v, want ErrSaveExists", err)
	}
	count, err := v.ShardCount("save-1")
	if err != nil || count != 3 {
		t.Fatalf("ShardCount = %d/%v, want 3", count, err)
	}
}

func TestConfigAndDefaults(t *testing.T) {
	v := impl.NewSaveShardVerifier(impl.VerifierConfig{MaxShardSize: 8, Redundancy: 2, MaxConsecutive: 3})
	cfg := v.Config()
	if cfg.MaxShardSize != 8 || cfg.Redundancy != 2 || cfg.MaxConsecutive != 3 {
		t.Fatalf("Config = %+v, want the explicit limits", cfg)
	}
	empty := impl.NewSaveShardVerifier(impl.VerifierConfig{})
	defaults := empty.Config()
	if defaults.MaxShardSize != 64 || defaults.Redundancy != 1 || defaults.MaxConsecutive != 1 {
		t.Fatalf("default Config = %+v, want 64/1/1", defaults)
	}
}

func TestShardAccessAndExport(t *testing.T) {
	v := newShardVerifier()
	if _, err := v.ShardCount("save-missing"); !errors.Is(err, impl.ErrSaveNotFound) {
		t.Fatalf("unknown save count error = %v, want ErrSaveNotFound", err)
	}
	if _, ok := v.Shard("save-missing", 0); ok {
		t.Fatal("Shard found a shard of an unknown save")
	}
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	if _, ok := v.Shard("save-1", -1); ok {
		t.Fatal("Shard accepted a negative index")
	}
	if _, ok := v.Shard("save-1", 3); ok {
		t.Fatal("Shard accepted an index past the last shard")
	}
	first := mustSaveShard(t, v, "save-1", 0)
	if string(first.Data) != "abcd" || first.Digest != impl.DigestOf([]byte("abcd")) {
		t.Fatalf("first shard = %+v, want abcd with its digest", first)
	}
	if first.Redundant {
		t.Fatal("primary shard marked redundant")
	}
	exported, err := v.Export("save-1")
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	if len(exported) != 3 {
		t.Fatalf("exported shards = %d, want 3", len(exported))
	}
	var joined []byte
	for i, shard := range exported {
		if shard.Index != i {
			t.Fatalf("exported shard %d has index %d", i, shard.Index)
		}
		joined = append(joined, shard.Data...)
	}
	if string(joined) != "abcdefghij" {
		t.Fatalf("exported bytes = %q, want abcdefghij", joined)
	}
}

func TestLoadSaveRequiresVerification(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdef")
	if _, err := v.LoadSave("save-1"); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("load before verify error = %v, want ErrNotVerified", err)
	}
	report, err := v.Verify("save-1")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !report.Recoverable {
		t.Fatalf("verify report = %+v, want recoverable", report)
	}
	data, err := v.LoadSave("save-1")
	if err != nil {
		t.Fatalf("LoadSave failed: %v", err)
	}
	if string(data) != "abcdef" {
		t.Fatalf("loaded bytes = %q, want abcdef", data)
	}
}

func TestVerifyCleanSave(t *testing.T) {
	v := newShardVerifier()
	layout := mustWriteShardSave(t, v, "save-1", "abcdefghij")
	report, err := v.Verify("save-1")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if report.Shards != layout.Shards || len(report.Damaged) != 0 || len(report.Replaced) != 0 || !report.Recoverable {
		t.Fatalf("report = %+v, want a clean recoverable save", report)
	}
	status, err := v.SaveStatus("save-1")
	if err != nil {
		t.Fatalf("SaveStatus failed: %v", err)
	}
	if !status.Loadable || status.Quarantined != 0 || status.Repairs != 0 {
		t.Fatalf("status = %+v, want loadable with no repairs", status)
	}
}

func TestTamperedShardReplacedFromRedundant(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	tamperSaveShard(t, v, "save-1", 0)
	report, err := v.Verify("save-1")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !report.Recoverable {
		t.Fatalf("report = %+v, want recoverable", report)
	}
	if !sameInts(report.Damaged, []int{0}) || !sameInts(report.Replaced, []int{0}) {
		t.Fatalf("report damaged/replaced = %v/%v, want [0]/[0]", report.Damaged, report.Replaced)
	}
	data, err := v.LoadSave("save-1")
	if err != nil {
		t.Fatalf("LoadSave failed: %v", err)
	}
	if string(data) != "abcdefghij" {
		t.Fatalf("loaded bytes = %q, want the original content", data)
	}
	if status, err := v.SaveStatus("save-1"); err != nil || status.Repairs != 1 {
		t.Fatalf("status = %+v/%v, want one repaired shard", status, err)
	}
}

func TestDamagedShardEntersQuarantine(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	tamperSaveShard(t, v, "save-1", 1)
	if _, err := v.Verify("save-1"); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	quarantine := v.QuarantineShards("save-1")
	if len(quarantine) != 1 || quarantine[0].Index != 1 {
		t.Fatalf("quarantine = %+v, want one shard with index 1", quarantine)
	}
	status, err := v.SaveStatus("save-1")
	if err != nil {
		t.Fatalf("SaveStatus failed: %v", err)
	}
	if status.Quarantined != 1 {
		t.Fatalf("quarantined count = %d, want 1", status.Quarantined)
	}
}

func TestNonConsecutiveDamageIsRepaired(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	tamperSaveShard(t, v, "save-1", 0)
	tamperSaveShard(t, v, "save-1", 2)
	report, err := v.Verify("save-1")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !sameInts(report.Damaged, []int{0, 2}) || !sameInts(report.Replaced, []int{0, 2}) {
		t.Fatalf("report damaged/replaced = %v/%v, want [0 2]/[0 2]", report.Damaged, report.Replaced)
	}
	data, err := v.LoadSave("save-1")
	if err != nil || string(data) != "abcdefghij" {
		t.Fatalf("LoadSave = %q/%v, want the original content", data, err)
	}
}

func TestConsecutiveDamageOverLimitIsUnrecoverable(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	tamperSaveShard(t, v, "save-1", 0)
	tamperSaveShard(t, v, "save-1", 1)
	report, err := v.Verify("save-1")
	if !errors.Is(err, impl.ErrUnrecoverable) {
		t.Fatalf("Verify error = %v, want ErrUnrecoverable", err)
	}
	if report.Recoverable {
		t.Fatalf("report = %+v, want unrecoverable", report)
	}
	status, statusErr := v.SaveStatus("save-1")
	if statusErr != nil {
		t.Fatalf("SaveStatus failed: %v", statusErr)
	}
	if status.Loadable {
		t.Fatalf("status = %+v, want not loadable", status)
	}
	if _, err := v.LoadSave("save-1"); !errors.Is(err, impl.ErrUnrecoverable) {
		t.Fatalf("LoadSave error = %v, want ErrUnrecoverable", err)
	}
	if shard := mustSaveShard(t, v, "save-1", 0); string(shard.Data) != "XXXX" {
		t.Fatalf("primary shard changed to %q, want the damaged content kept", shard.Data)
	}
}

func TestDamageAtConsecutiveLimitIsRepairable(t *testing.T) {
	v := impl.NewSaveShardVerifier(impl.VerifierConfig{
		MaxShardSize:   4,
		Redundancy:     1,
		MaxConsecutive: 2,
	})
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	tamperSaveShard(t, v, "save-1", 0)
	tamperSaveShard(t, v, "save-1", 1)
	report, err := v.Verify("save-1")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !report.Recoverable || !sameInts(report.Replaced, []int{0, 1}) {
		t.Fatalf("report = %+v, want two repaired shards", report)
	}
	data, err := v.LoadSave("save-1")
	if err != nil || string(data) != "abcdefghij" {
		t.Fatalf("LoadSave = %q/%v, want the original content", data, err)
	}
}

func TestPutShardMarksSaveUnverified(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	if _, err := v.Verify("save-1"); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	original := mustSaveShard(t, v, "save-1", 0)
	if err := v.PutShard("save-1", original); err != nil {
		t.Fatalf("PutShard failed: %v", err)
	}
	status, err := v.SaveStatus("save-1")
	if err != nil {
		t.Fatalf("SaveStatus failed: %v", err)
	}
	if status.Loadable {
		t.Fatalf("status after PutShard = %+v, want not loadable", status)
	}
	if _, err := v.LoadSave("save-1"); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("load after PutShard error = %v, want ErrNotVerified", err)
	}
	if _, err := v.Verify("save-1"); err != nil {
		t.Fatalf("second Verify failed: %v", err)
	}
	if err := v.PutShard("save-missing", original); !errors.Is(err, impl.ErrSaveNotFound) {
		t.Fatalf("PutShard unknown save error = %v, want ErrSaveNotFound", err)
	}
	bad := impl.Shard{Index: 9, Data: []byte("x"), Digest: impl.DigestOf([]byte("x"))}
	if err := v.PutShard("save-1", bad); !errors.Is(err, impl.ErrInvalidShard) {
		t.Fatalf("PutShard out of range error = %v, want ErrInvalidShard", err)
	}
}

func TestVerifyUnknownSaveFailsClosed(t *testing.T) {
	v := newShardVerifier()
	if _, err := v.Verify("save-missing"); !errors.Is(err, impl.ErrSaveNotFound) {
		t.Fatalf("Verify unknown error = %v, want ErrSaveNotFound", err)
	}
	if _, err := v.LoadSave("save-missing"); !errors.Is(err, impl.ErrSaveNotFound) {
		t.Fatalf("LoadSave unknown error = %v, want ErrSaveNotFound", err)
	}
	if _, err := v.SaveStatus("save-missing"); !errors.Is(err, impl.ErrSaveNotFound) {
		t.Fatalf("SaveStatus unknown error = %v, want ErrSaveNotFound", err)
	}
	if len(v.QuarantineShards("save-missing")) != 0 {
		t.Fatal("unknown save reported quarantined shards")
	}
}

func TestStatsTrackRepairsAndQuarantine(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdefghij")
	mustWriteShardSave(t, v, "save-2", "abc")
	stats := v.Stats()
	if stats.Saves != 2 || stats.Shards != 4 || stats.Quarantined != 0 || stats.Repairs != 0 {
		t.Fatalf("stats = %+v, want 2 saves, 4 shards and no repairs", stats)
	}
	tamperSaveShard(t, v, "save-1", 1)
	if _, err := v.Verify("save-1"); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	stats = v.Stats()
	if stats.Quarantined != 1 || stats.Repairs != 1 {
		t.Fatalf("stats after repair = %+v, want one quarantine and one repair", stats)
	}
}

func TestConcurrentVerifyStaysConsistent(t *testing.T) {
	v := newShardVerifier()
	mustWriteShardSave(t, v, "save-1", "abcdefghij")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			report, err := v.Verify("save-1")
			if err != nil {
				errs <- err
				return
			}
			if !report.Recoverable {
				errs <- errors.New("clean save reported unrecoverable")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent verify error = %v, want nil", err)
	}
	data, err := v.LoadSave("save-1")
	if err != nil || !bytes.Equal(data, []byte("abcdefghij")) {
		t.Fatalf("LoadSave = %q/%v, want the original content", data, err)
	}
}

func TestSaveStatusTracksLoadability(t *testing.T) {
	v := newShardVerifier()
	layout := mustWriteShardSave(t, v, "save-1", "abcdefghij")
	status, err := v.SaveStatus("save-1")
	if err != nil {
		t.Fatalf("SaveStatus failed: %v", err)
	}
	if status.Shards != layout.Shards || status.Redundancy != 1 || status.Loadable || status.Quarantined != 0 || status.Repairs != 0 {
		t.Fatalf("status = %+v, want an unverified clean layout", status)
	}
	if _, err := v.Verify("save-1"); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	status, err = v.SaveStatus("save-1")
	if err != nil || !status.Loadable {
		t.Fatalf("status after verify = %+v/%v, want loadable", status, err)
	}
	tamperSaveShard(t, v, "save-1", 2)
	if _, err := v.Verify("save-1"); err != nil {
		t.Fatalf("second Verify failed: %v", err)
	}
	status, err = v.SaveStatus("save-1")
	if err != nil || status.Quarantined != 1 || status.Repairs != 1 {
		t.Fatalf("status after repair = %+v/%v, want one quarantine and one repair", status, err)
	}
}
