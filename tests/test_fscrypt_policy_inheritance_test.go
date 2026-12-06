package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-09"
)

func newCrypto(cfg impl.CryptoConfig) *impl.FscryptPolicyInheritance {
	return impl.NewFscryptPolicyInheritance(cfg)
}

func mustCryptoDir(t *testing.T, f *impl.FscryptPolicyInheritance, path string) {
	t.Helper()
	if err := f.CreateDir(path); err != nil {
		t.Fatalf("CreateDir(%q) failed: %v", path, err)
	}
}

func mustCryptoKey(t *testing.T, f *impl.FscryptPolicyInheritance, keyID string) {
	t.Helper()
	if err := f.AddKey(keyID); err != nil {
		t.Fatalf("AddKey(%q) failed: %v", keyID, err)
	}
}

func mustCryptoPolicy(t *testing.T, f *impl.FscryptPolicyInheritance, path, keyID string) {
	t.Helper()
	if err := f.SetPolicy(path, impl.Policy{KeyID: keyID}); err != nil {
		t.Fatalf("SetPolicy(%q, %q) failed: %v", path, keyID, err)
	}
}

func mustCryptoFile(t *testing.T, f *impl.FscryptPolicyInheritance, path string) {
	t.Helper()
	if err := f.CreateFile(path); err != nil {
		t.Fatalf("CreateFile(%q) failed: %v", path, err)
	}
}

func TestCreateDirValidatesPathParentAndDepth(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxPolicyDepth: 2, MaxKeys: 4})
	for _, path := range []string{"", "/a", "a//b", "a/../b", "a/"} {
		if err := f.CreateDir(path); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("CreateDir(%q) error = %v, want ErrInvalidRequest", path, err)
		}
	}
	mustCryptoDir(t, f, "a")
	if err := f.CreateDir("a"); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate dir error = %v, want ErrPathExists", err)
	}
	if err := f.CreateDir("missing/b"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("missing parent error = %v, want ErrPathNotFound", err)
	}
	mustCryptoDir(t, f, "a/b")
	if err := f.CreateDir("a/b/c"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("deep dir error = %v, want ErrDepthExceeded", err)
	}
	parent, ok := f.DirStatus("a")
	if !ok || parent.Depth != 1 || parent.Entries != 1 || !parent.Sealed {
		t.Fatalf("parent status = %+v/%v, want depth 1, one entry and sealed", parent, ok)
	}
	child, ok := f.DirStatus("a/b")
	if !ok || child.Depth != 2 || child.Entries != 0 || child.Sealed {
		t.Fatalf("child status = %+v/%v, want depth 2, no entries and unsealed", child, ok)
	}
}

func TestAddKeyValidatesAndCaps(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 2})
	if err := f.AddKey(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	mustCryptoKey(t, f, "k1")
	status, ok := f.KeyStatus("k1")
	if !ok || !status.Available || status.Generation != 1 {
		t.Fatalf("key status = %+v/%v, want available generation 1", status, ok)
	}
	if err := f.AddKey("k1"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	mustCryptoKey(t, f, "k2")
	if err := f.AddKey("k3"); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("key budget error = %v, want ErrKeyBudget", err)
	}
	stats := f.Stats()
	if stats.Keys != 2 || stats.AvailableKeys != 2 {
		t.Fatalf("key stats = %+v, want two available keys", stats)
	}
}

func TestRemoveKeyMarksUnavailable(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	if err := f.RemoveKey("k1"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown remove error = %v, want ErrKeyNotFound", err)
	}
	mustCryptoKey(t, f, "k1")
	if err := f.RemoveKey("k1"); err != nil {
		t.Fatalf("RemoveKey failed: %v", err)
	}
	status, ok := f.KeyStatus("k1")
	if !ok || status.Available || status.Generation != 1 {
		t.Fatalf("removed key = %+v/%v, want unavailable generation 1", status, ok)
	}
	if err := f.RemoveKey("k1"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("second remove error = %v, want ErrKeyNotFound", err)
	}
	stats := f.Stats()
	if stats.Keys != 1 || stats.AvailableKeys != 0 {
		t.Fatalf("key stats = %+v, want one unavailable key", stats)
	}
}

func TestSetPolicyValidatesFields(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxFlags: 3, MaxKeys: 4})
	if err := f.SetPolicy("missing", impl.Policy{KeyID: "k1"}); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("missing dir policy error = %v, want ErrPathNotFound", err)
	}
	mustCryptoDir(t, f, "d")
	if err := f.SetPolicy("d", impl.Policy{KeyID: "k1", Mode: 9}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad mode error = %v, want ErrInvalidRequest", err)
	}
	if err := f.SetPolicy("d", impl.Policy{KeyID: "k1", Flags: 4}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("flag overflow error = %v, want ErrInvalidRequest", err)
	}
	if err := f.SetPolicy("d", impl.Policy{Mode: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key id error = %v, want ErrInvalidRequest", err)
	}
}

func TestSetPolicyRequiresAvailableKey(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "d")
	if err := f.SetPolicy("d", impl.Policy{KeyID: "k1"}); !errors.Is(err, impl.ErrKeyUnavailable) {
		t.Fatalf("missing key policy error = %v, want ErrKeyUnavailable", err)
	}
	status, _ := f.DirStatus("d")
	if status.HasPolicy {
		t.Fatalf("rejected policy still recorded: %+v", status)
	}
	mustCryptoKey(t, f, "k1")
	mustCryptoPolicy(t, f, "d", "k1")
	status, ok := f.DirStatus("d")
	if !ok || !status.HasPolicy || status.Policy.KeyID != "k1" {
		t.Fatalf("policy status = %+v/%v, want key k1", status, ok)
	}
}

func TestSetPolicyChangeAllowedOnEmptyDir(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "d")
	mustCryptoKey(t, f, "k1")
	mustCryptoKey(t, f, "k2")
	mustCryptoPolicy(t, f, "d", "k1")
	mustCryptoPolicy(t, f, "d", "k2")
	status, ok := f.DirStatus("d")
	if !ok || status.Policy.KeyID != "k2" {
		t.Fatalf("changed policy = %+v/%v, want key k2", status, ok)
	}
}

func TestChildDirInheritsParentPolicy(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "parent")
	mustCryptoKey(t, f, "k1")
	mustCryptoPolicy(t, f, "parent", "k1")
	mustCryptoDir(t, f, "parent/child")
	parent, ok := f.DirStatus("parent")
	if !ok || !parent.HasPolicy {
		t.Fatalf("parent status = %+v/%v, want policy", parent, ok)
	}
	child, ok := f.DirStatus("parent/child")
	if !ok || !child.HasPolicy || child.Policy != parent.Policy {
		t.Fatalf("child status = %+v/%v, want inherited policy %+v", child, ok, parent.Policy)
	}
	stats := f.Stats()
	if stats.Dirs != 2 || stats.EncryptedDirs != 2 {
		t.Fatalf("dir stats = %+v, want two encrypted dirs", stats)
	}
}

func TestCreateFileUnderEncryptedDir(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "d")
	mustCryptoKey(t, f, "k1")
	mustCryptoPolicy(t, f, "d", "k1")
	mustCryptoFile(t, f, "d/f")
	status, ok := f.DirStatus("d")
	if !ok || status.Entries != 1 || !status.Sealed {
		t.Fatalf("dir after file = %+v/%v, want one entry and sealed", status, ok)
	}
	if _, ok := f.FileStatus("d/f"); !ok {
		t.Fatal("FileStatus missed d/f")
	}
	if stats := f.Stats(); stats.Files != 1 {
		t.Fatalf("files = %d, want 1", stats.Files)
	}
}

func TestOpenFileAllowedWhenKeyAvailable(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "plain")
	mustCryptoFile(t, f, "plain/f")
	plain, err := f.OpenFile("plain/f")
	if err != nil || !plain.Allowed || plain.Encrypted {
		t.Fatalf("plaintext open = %+v/%v, want allowed and unencrypted", plain, err)
	}
	mustCryptoDir(t, f, "secret")
	mustCryptoKey(t, f, "k1")
	mustCryptoPolicy(t, f, "secret", "k1")
	mustCryptoFile(t, f, "secret/f")
	secret, err := f.OpenFile("secret/f")
	if err != nil || !secret.Allowed || !secret.Encrypted {
		t.Fatalf("encrypted open = %+v/%v, want allowed and encrypted", secret, err)
	}
	if secret.Policy.KeyID != "k1" || secret.KeyGeneration != 1 {
		t.Fatalf("encrypted open = %+v, want key k1 generation 1", secret)
	}
}

func TestOpenFileDeniedAfterKeyRemoval(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "d")
	mustCryptoKey(t, f, "k1")
	mustCryptoPolicy(t, f, "d", "k1")
	mustCryptoFile(t, f, "d/f")
	if err := f.RemoveKey("k1"); err != nil {
		t.Fatalf("RemoveKey failed: %v", err)
	}
	result, err := f.OpenFile("d/f")
	if !errors.Is(err, impl.ErrKeyUnavailable) {
		t.Fatalf("open after key removal error = %v, want ErrKeyUnavailable", err)
	}
	if result.Allowed || !result.Encrypted {
		t.Fatalf("denied open = %+v, want blocked encrypted result", result)
	}
	if stats := f.Stats(); stats.DeniedOpens != 1 {
		t.Fatalf("denied opens = %d, want 1", stats.DeniedOpens)
	}
}

func TestRenameWithinMatchingPolicy(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoKey(t, f, "k1")
	mustCryptoDir(t, f, "d1")
	mustCryptoDir(t, f, "d2")
	mustCryptoPolicy(t, f, "d1", "k1")
	mustCryptoPolicy(t, f, "d2", "k1")
	mustCryptoFile(t, f, "d1/f")
	if err := f.Rename("d1/f", "d2/f"); err != nil {
		t.Fatalf("Rename across same policy failed: %v", err)
	}
	if _, ok := f.FileStatus("d1/f"); ok {
		t.Fatal("old path still present after rename")
	}
	if _, ok := f.FileStatus("d2/f"); !ok {
		t.Fatal("new path missing after rename")
	}
	source, _ := f.DirStatus("d1")
	target, _ := f.DirStatus("d2")
	if source.Entries != 0 || target.Entries != 1 || !target.Sealed {
		t.Fatalf("dir entries after rename = source %d target %d, want 0/1", source.Entries, target.Entries)
	}
	if err := f.Rename("d2/f", "d2/g"); err != nil {
		t.Fatalf("Rename within dir failed: %v", err)
	}
	if _, ok := f.FileStatus("d2/g"); !ok {
		t.Fatal("renamed file d2/g missing")
	}
}

func TestStatsReportsCryptoOccupancy(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoKey(t, f, "k1")
	mustCryptoDir(t, f, "secret")
	mustCryptoPolicy(t, f, "secret", "k1")
	mustCryptoFile(t, f, "secret/f")
	mustCryptoDir(t, f, "plain")
	mustCryptoFile(t, f, "plain/f")
	if err := f.RemoveKey("k1"); err != nil {
		t.Fatalf("RemoveKey failed: %v", err)
	}
	if _, err := f.OpenFile("secret/f"); !errors.Is(err, impl.ErrKeyUnavailable) {
		t.Fatalf("open after removal error = %v, want ErrKeyUnavailable", err)
	}
	stats := f.Stats()
	if stats.Dirs != 2 || stats.EncryptedDirs != 1 || stats.Files != 2 {
		t.Fatalf("occupancy = %+v, want two dirs, one encrypted and two files", stats)
	}
	if stats.Keys != 1 || stats.AvailableKeys != 0 || stats.DeniedOpens != 1 {
		t.Fatalf("key stats = %+v, want one unavailable key and one denial", stats)
	}
}

func TestConcurrentOpenAndKeyRemoval(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "d")
	mustCryptoKey(t, f, "k1")
	mustCryptoPolicy(t, f, "d", "k1")
	mustCryptoFile(t, f, "d/f")
	const workers = 32
	start := make(chan struct{})
	results := make(chan error, workers+1)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.OpenFile("d/f")
			results <- err
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		if err := f.RemoveKey("k1"); err != nil {
			results <- err
		}
	}()
	close(start)
	wg.Wait()
	close(results)
	allowed := 0
	denied := 0
	for err := range results {
		switch {
		case err == nil:
			allowed++
		case errors.Is(err, impl.ErrKeyUnavailable):
			denied++
		default:
			t.Fatalf("unexpected open error = %v", err)
		}
	}
	if allowed+denied != workers {
		t.Fatalf("allowed+denied = %d, want %d", allowed+denied, workers)
	}
	if _, err := f.OpenFile("d/f"); !errors.Is(err, impl.ErrKeyUnavailable) {
		t.Fatalf("final open error = %v, want ErrKeyUnavailable", err)
	}
	if stats := f.Stats(); stats.DeniedOpens != denied+1 {
		t.Fatalf("denied opens = %d, want %d", stats.DeniedOpens, denied+1)
	}
}

func TestSnapshotRestorePreservesPolicyAndKeys(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxPolicyDepth: 4, MaxKeys: 4})
	mustCryptoKey(t, f, "k1")
	mustCryptoDir(t, f, "parent")
	mustCryptoPolicy(t, f, "parent", "k1")
	mustCryptoDir(t, f, "parent/child")
	mustCryptoFile(t, f, "parent/f")
	if err := f.RemoveKey("k1"); err != nil {
		t.Fatalf("RemoveKey failed: %v", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCrypto(impl.CryptoConfig{MaxPolicyDepth: 4, MaxKeys: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != f.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), f.Stats())
	}
	parent, ok := restored.DirStatus("parent")
	if !ok || !parent.HasPolicy || parent.Policy.KeyID != "k1" {
		t.Fatalf("restored parent = %+v/%v, want key k1", parent, ok)
	}
	child, ok := restored.DirStatus("parent/child")
	if !ok || child.Policy != parent.Policy {
		t.Fatalf("restored child = %+v/%v, want inherited policy %+v", child, ok, parent.Policy)
	}
	key, ok := restored.KeyStatus("k1")
	if !ok || key.Available || key.Generation != 1 {
		t.Fatalf("restored key = %+v/%v, want unavailable generation 1", key, ok)
	}
	if _, err := restored.OpenFile("parent/f"); !errors.Is(err, impl.ErrKeyUnavailable) {
		t.Fatalf("restored open error = %v, want ErrKeyUnavailable", err)
	}
	if err := restored.RemoveFile("parent/f"); err != nil {
		t.Fatalf("restored RemoveFile failed: %v", err)
	}
	if _, err := restored.OpenFile("parent/f"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("open removed file error = %v, want ErrPathNotFound", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	f := newCrypto(impl.CryptoConfig{MaxKeys: 4})
	mustCryptoDir(t, f, "d")
	mustCryptoKey(t, f, "k1")
	mustCryptoPolicy(t, f, "d", "k1")
	before := f.Stats()
	if err := f.Restore([]byte("not-a-namespace")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := f.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	status, ok := f.DirStatus("d")
	if !ok || !status.HasPolicy || status.Policy.KeyID != "k1" {
		t.Fatalf("dir after bad restore = %+v/%v, want key k1", status, ok)
	}
}
