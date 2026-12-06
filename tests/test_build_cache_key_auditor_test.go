package task

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-vuln-06"
)

func newAuditor(inputs, manifest, entry int) *impl.BuildCacheKeyAuditor {
	return impl.NewBuildCacheKeyAuditor(impl.CacheConfig{
		MaxInputs:      inputs,
		MaxManifestLen: manifest,
		MaxEntryBytes:  entry,
	})
}

func baseInputs() impl.BuildInputs {
	return impl.BuildInputs{
		SourceDigest: "src-abc",
		CommandLine:  []string{"build", "-trimpath", "./..."},
		Env:          map[string]string{"PATH": "/usr/bin", "HOME": "/home/u"},
		AllowEnv:     []string{"PATH"},
		Toolchain:    "go1.23.4",
		LockDigest:   "lock-sha",
		Target:       "linux/amd64",
	}
}

func mustKey(t *testing.T, a *impl.BuildCacheKeyAuditor, in impl.BuildInputs) impl.CacheKey {
	t.Helper()
	key, err := a.ComputeKey(in)
	if err != nil {
		t.Fatalf("ComputeKey failed: %v", err)
	}
	return key
}

func manifestNames(key impl.CacheKey) []string {
	names := make([]string, 0, len(key.Inputs))
	for _, input := range key.Inputs {
		names = append(names, input.Name)
	}
	return names
}

func inputValue(key impl.CacheKey, name string) (string, bool) {
	for _, input := range key.Inputs {
		if input.Name == name {
			return input.Value, true
		}
	}
	return "", false
}

func withoutName(names []string, drop string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if name != drop {
			out = append(out, name)
		}
	}
	return out
}

func TestConfigAndInputValidation(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	cfg := a.Config()
	if cfg.MaxInputs != 32 || cfg.MaxManifestLen != 32 || cfg.MaxEntryBytes != 1024 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	cases := []func(*impl.BuildInputs){
		func(in *impl.BuildInputs) { in.SourceDigest = "" },
		func(in *impl.BuildInputs) { in.Toolchain = "" },
		func(in *impl.BuildInputs) { in.LockDigest = "" },
		func(in *impl.BuildInputs) { in.Target = "" },
		func(in *impl.BuildInputs) { in.AllowEnv = []string{"PATH", "PATH"} },
	}
	for i, mutate := range cases {
		in := baseInputs()
		mutate(&in)
		if _, err := a.ComputeKey(in); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if stats := a.Stats(); stats.Rejected != uint64(len(cases)) || stats.Computed != 0 {
		t.Fatalf("stats = %+v, want five rejections", stats)
	}
}

func TestComputeKeyDeterministicOrder(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key, err := a.ComputeKey(baseInputs())
	if err != nil {
		t.Fatalf("ComputeKey failed: %v", err)
	}
	if len(key.Digest) != 64 {
		t.Fatalf("digest length = %d, want 64", len(key.Digest))
	}
	for _, r := range key.Digest {
		if !strings.ContainsRune("0123456789abcdef", r) {
			t.Fatalf("digest %q contains %q, want lowercase hex", key.Digest, r)
		}
	}
	wantNames := []string{"src", "arg:0", "arg:1", "arg:2", "env:PATH", "tool", "lock", "target"}
	if got := manifestNames(key); !reflect.DeepEqual(got, wantNames) {
		t.Fatalf("input names = %v, want %v", got, wantNames)
	}
	if value, ok := inputValue(key, "src"); !ok || value != "src-abc" {
		t.Fatalf("src value = %q/%v, want src-abc", value, ok)
	}
	if value, ok := inputValue(key, "arg:1"); !ok || value != "-trimpath" {
		t.Fatalf("arg:1 value = %q/%v, want -trimpath", value, ok)
	}
	if value, ok := inputValue(key, "env:PATH"); !ok || value != "/usr/bin" {
		t.Fatalf("env:PATH value = %q/%v, want /usr/bin", value, ok)
	}
	again := mustKey(t, a, baseInputs())
	if again.Digest != key.Digest {
		t.Fatalf("second digest = %q, want %q", again.Digest, key.Digest)
	}
	if !reflect.DeepEqual(again.Inputs, key.Inputs) {
		t.Fatalf("second input list = %+v, want %+v", again.Inputs, key.Inputs)
	}
}

func TestComputeKeySensitiveToEveryInput(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	base := mustKey(t, a, baseInputs())
	mutations := []func(*impl.BuildInputs){
		func(in *impl.BuildInputs) { in.SourceDigest = "src-other" },
		func(in *impl.BuildInputs) { in.CommandLine = []string{"build", "-race", "./..."} },
		func(in *impl.BuildInputs) { in.Env["PATH"] = "/bin" },
		func(in *impl.BuildInputs) { in.Toolchain = "go1.24.0" },
		func(in *impl.BuildInputs) { in.LockDigest = "other-lock" },
		func(in *impl.BuildInputs) { in.Target = "linux/arm64" },
	}
	for i, mutate := range mutations {
		in := baseInputs()
		mutate(&in)
		key := mustKey(t, a, in)
		if key.Digest == base.Digest {
			t.Fatalf("mutation %d kept the digest %q", i, key.Digest)
		}
	}
}

func TestComputeKeyEnvAllowList(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	if _, ok := inputValue(key, "env:PATH"); !ok {
		t.Fatal("allow listed env var PATH did not enter the key")
	}
	if _, ok := inputValue(key, "env:HOME"); ok {
		t.Fatal("env var HOME outside the allow list entered the key")
	}
	homeChanged := baseInputs()
	homeChanged.Env["HOME"] = "/opt/home"
	if other := mustKey(t, a, homeChanged); other.Digest != key.Digest {
		t.Fatalf("unlisted env var changed the digest: %q vs %q", other.Digest, key.Digest)
	}
	pathChanged := baseInputs()
	pathChanged.Env["PATH"] = "/bin"
	if other := mustKey(t, a, pathChanged); other.Digest == key.Digest {
		t.Fatal("allow listed env var change kept the digest")
	}
	both := baseInputs()
	both.AllowEnv = []string{"PATH", "HOME"}
	bothKey := mustKey(t, a, both)
	names := manifestNames(bothKey)
	homeIndex := -1
	pathIndex := -1
	for i, name := range names {
		switch name {
		case "env:HOME":
			homeIndex = i
		case "env:PATH":
			pathIndex = i
		}
	}
	if homeIndex < 0 || pathIndex < 0 || homeIndex > pathIndex {
		t.Fatalf("env input order = %v, want HOME before PATH", names)
	}
}

func TestComputeKeyKeepsArgumentOrder(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	first := baseInputs()
	first.CommandLine = []string{"x", "y"}
	second := baseInputs()
	second.CommandLine = []string{"y", "x"}
	firstKey := mustKey(t, a, first)
	secondKey := mustKey(t, a, second)
	if firstKey.Digest == secondKey.Digest {
		t.Fatal("argument order did not change the digest")
	}
	if value, ok := inputValue(firstKey, "arg:0"); !ok || value != "x" {
		t.Fatalf("arg:0 = %q/%v, want x", value, ok)
	}
	if value, ok := inputValue(firstKey, "arg:1"); !ok || value != "y" {
		t.Fatalf("arg:1 = %q/%v, want y", value, ok)
	}
	duplicate := baseInputs()
	duplicate.CommandLine = []string{"z", "z"}
	duplicateKey := mustKey(t, a, duplicate)
	count := 0
	for _, input := range duplicateKey.Inputs {
		if strings.HasPrefix(input.Name, "arg:") {
			count++
			if input.Value != "z" {
				t.Fatalf("argument %q = %q, want z", input.Name, input.Value)
			}
		}
	}
	if count != 2 {
		t.Fatalf("argument inputs = %d, want 2", count)
	}
}

func TestComputeKeyInputBudget(t *testing.T) {
	minimal := impl.BuildInputs{SourceDigest: "s", Toolchain: "t", LockDigest: "l", Target: "x"}
	ok := newAuditor(4, 32, 1024)
	if _, err := ok.ComputeKey(minimal); err != nil {
		t.Fatalf("at limit ComputeKey failed: %v", err)
	}
	small := newAuditor(3, 32, 1024)
	if _, err := small.ComputeKey(minimal); !errors.Is(err, impl.ErrInputBudget) {
		t.Fatalf("over budget error = %v, want ErrInputBudget", err)
	}
	if stats := small.Stats(); stats.Rejected != 1 || stats.Computed != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestPutAndLookupHit(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	entry, err := a.Put(key, manifestNames(key), "artifact-a")
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if entry.Digest != key.Digest || entry.Written != 1 || entry.Artifact != "artifact-a" || entry.Quarantined {
		t.Fatalf("entry = %+v, want the first stored artifact", entry)
	}
	stored, ok := a.Entry(key.Digest)
	if !ok || stored.Artifact != "artifact-a" || stored.Written != 1 {
		t.Fatalf("Entry = %+v/%v, want the stored entry", stored, ok)
	}
	result, err := a.Lookup(baseInputs())
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if !result.Hit || result.Code != impl.CodeHit || result.Artifact != "artifact-a" || result.Digest != key.Digest {
		t.Fatalf("result = %+v, want a hit", result)
	}
	stats := a.Stats()
	if stats.Computed == 0 || stats.Writes != 1 || stats.Hits != 1 || stats.Misses != 0 {
		t.Fatalf("stats = %+v, want at least one key computation, one write and one hit", stats)
	}
}

func TestPutIdempotentSameArtifact(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	first, err := a.Put(key, manifestNames(key), "artifact-a")
	if err != nil {
		t.Fatalf("first Put failed: %v", err)
	}
	second, err := a.Put(key, manifestNames(key), "artifact-a")
	if err != nil {
		t.Fatalf("idempotent Put failed: %v", err)
	}
	if first.Written != 1 || second.Written != 1 {
		t.Fatalf("write sequence = %d/%d, want 1/1", first.Written, second.Written)
	}
	stored, ok := a.Entry(key.Digest)
	if !ok || stored.Written != 1 {
		t.Fatalf("stored entry = %+v/%v, want write sequence 1", stored, ok)
	}
	if stats := a.Stats(); stats.Writes != 1 {
		t.Fatalf("writes = %d, want 1", stats.Writes)
	}
}

func TestPutDifferentArtifactQuarantines(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	if _, err := a.Put(key, manifestNames(key), "artifact-a"); err != nil {
		t.Fatalf("first Put failed: %v", err)
	}
	if _, err := a.Put(key, manifestNames(key), "artifact-b"); !errors.Is(err, impl.ErrArtifactMismatch) {
		t.Fatalf("second Put error = %v, want ErrArtifactMismatch", err)
	}
	stored, ok := a.Entry(key.Digest)
	if !ok || !stored.Quarantined {
		t.Fatalf("stored entry = %+v/%v, want a quarantined entry", stored, ok)
	}
	if stored.Artifact != "artifact-a" {
		t.Fatalf("stored artifact = %q, want the original artifact-a", stored.Artifact)
	}
	result, err := a.Lookup(baseInputs())
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if result.Hit || result.Code != impl.CodeQuarantined {
		t.Fatalf("result = %+v, want a quarantined miss", result)
	}
	stats := a.Stats()
	if stats.Quarantined != 1 || stats.Writes != 1 {
		t.Fatalf("stats = %+v, want one quarantine and one write", stats)
	}
}

func TestLookupRejectsIncompleteManifest(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	incomplete := withoutName(manifestNames(key), "env:PATH")
	if _, err := a.Put(key, incomplete, "artifact-a"); err != nil {
		t.Fatalf("Put with an incomplete manifest failed: %v", err)
	}
	result, err := a.Lookup(baseInputs())
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if result.Hit || result.Code != impl.CodeIncomplete {
		t.Fatalf("result = %+v, want an incomplete manifest miss", result)
	}
}

func TestLookupMissingEntry(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	result, err := a.Lookup(baseInputs())
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if result.Hit || result.Code != impl.CodeMissing {
		t.Fatalf("result = %+v, want a missing entry miss", result)
	}
	if _, ok := a.Entry("0000000000000000000000000000000000000000000000000000000000000000"); ok {
		t.Fatal("Entry reported an unknown digest as present")
	}
	if stats := a.Stats(); stats.Misses != 1 {
		t.Fatalf("misses = %d, want 1", stats.Misses)
	}
}

func TestVerifyArtifactDigest(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	if _, err := a.Put(key, manifestNames(key), "artifact-a"); err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	ok, err := a.Verify(baseInputs(), "artifact-a")
	if err != nil || !ok {
		t.Fatalf("Verify match = %v/%v, want true", ok, err)
	}
	ok, err = a.Verify(baseInputs(), "artifact-b")
	if err != nil || ok {
		t.Fatalf("Verify mismatch = %v/%v, want false", ok, err)
	}
	other := baseInputs()
	other.Target = "linux/arm64"
	ok, err = a.Verify(other, "artifact-a")
	if err != nil || ok {
		t.Fatalf("Verify missing = %v/%v, want false", ok, err)
	}
	b := newAuditor(32, 32, 1024)
	keyB := mustKey(t, b, baseInputs())
	if _, err := b.Put(keyB, withoutName(manifestNames(keyB), "src"), "artifact-x"); err != nil {
		t.Fatalf("incomplete Put failed: %v", err)
	}
	ok, err = b.Verify(baseInputs(), "artifact-x")
	if ok || !errors.Is(err, impl.ErrManifestIncomplete) {
		t.Fatalf("Verify incomplete = %v/%v, want false/ErrManifestIncomplete", ok, err)
	}
}

func TestManifestAndEntryBudgets(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	if _, err := a.Put(key, []string{"src", "nope"}, "artifact-a"); !errors.Is(err, impl.ErrManifestInvalid) {
		t.Fatalf("unknown name error = %v, want ErrManifestInvalid", err)
	}
	if _, err := a.Put(key, []string{"src", "src"}, "artifact-a"); !errors.Is(err, impl.ErrManifestInvalid) {
		t.Fatalf("duplicate name error = %v, want ErrManifestInvalid", err)
	}
	small := newAuditor(32, 2, 1024)
	smallKey := mustKey(t, small, baseInputs())
	if _, err := small.Put(smallKey, manifestNames(smallKey), "artifact-a"); !errors.Is(err, impl.ErrManifestBudget) {
		t.Fatalf("manifest budget error = %v, want ErrManifestBudget", err)
	}
	tiny := newAuditor(32, 32, 4)
	tinyKey := mustKey(t, tiny, baseInputs())
	if _, err := tiny.Put(tinyKey, []string{"src"}, "0123456789"); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("entry budget error = %v, want ErrEntryBudget", err)
	}
	if _, err := tiny.Put(tinyKey, []string{"src"}, "a"); err != nil {
		t.Fatalf("entry at limit failed: %v", err)
	}
}

func TestConcurrentComputeAndLookup(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	key := mustKey(t, a, baseInputs())
	if _, err := a.Put(key, manifestNames(key), "artifact-a"); err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	const workers = 32
	var wg sync.WaitGroup
	digests := make(chan string, workers)
	hits := make(chan bool, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			computed, err := a.ComputeKey(baseInputs())
			if err != nil {
				errs <- err
				return
			}
			result, err := a.Lookup(baseInputs())
			if err != nil {
				errs <- err
				return
			}
			digests <- computed.Digest
			hits <- result.Hit
		}()
	}
	wg.Wait()
	close(digests)
	close(hits)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent operation error = %v, want nil", err)
	}
	seen := 0
	for digest := range digests {
		seen++
		if digest != key.Digest {
			t.Fatalf("concurrent digest = %q, want %q", digest, key.Digest)
		}
	}
	if seen != workers {
		t.Fatalf("computed keys = %d, want %d", seen, workers)
	}
	hitCount := 0
	for hit := range hits {
		if hit {
			hitCount++
		}
	}
	if hitCount != workers {
		t.Fatalf("hits = %d, want %d", hitCount, workers)
	}
	if stats := a.Stats(); stats.Hits != workers {
		t.Fatalf("hit counter = %d, want %d", stats.Hits, workers)
	}
}

func TestSnapshotRestoreKeepsEntries(t *testing.T) {
	a := newAuditor(32, 32, 1024)
	keyA := mustKey(t, a, baseInputs())
	otherInputs := baseInputs()
	otherInputs.Target = "linux/arm64"
	keyB := mustKey(t, a, otherInputs)
	if _, err := a.Put(keyA, manifestNames(keyA), "artifact-a"); err != nil {
		t.Fatalf("first Put failed: %v", err)
	}
	if _, err := a.Put(keyB, manifestNames(keyB), "artifact-b"); err != nil {
		t.Fatalf("second Put failed: %v", err)
	}
	if err := a.Quarantine(keyB.Digest); err != nil {
		t.Fatalf("Quarantine failed: %v", err)
	}
	if err := a.Quarantine("missing-digest"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown quarantine error = %v, want ErrEntryNotFound", err)
	}
	before := a.Stats()
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuditor(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	entryA, ok := restored.Entry(keyA.Digest)
	if !ok || entryA.Quarantined || entryA.Artifact != "artifact-a" {
		t.Fatalf("restored entry A = %+v/%v, want an active entry", entryA, ok)
	}
	entryB, ok := restored.Entry(keyB.Digest)
	if !ok || !entryB.Quarantined || entryB.Artifact != "artifact-b" {
		t.Fatalf("restored entry B = %+v/%v, want a quarantined entry", entryB, ok)
	}
	result, err := restored.Lookup(baseInputs())
	if err != nil || !result.Hit || result.Artifact != "artifact-a" {
		t.Fatalf("lookup after restore = %+v/%v, want a hit", result, err)
	}
	quarantined, err := restored.Lookup(otherInputs)
	if err != nil || quarantined.Hit || quarantined.Code != impl.CodeQuarantined {
		t.Fatalf("quarantined lookup = %+v/%v, want a quarantined miss", quarantined, err)
	}
	mid := restored.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot")} {
		if err := restored.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := restored.Stats(); after != mid {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, mid)
	}
	restored.ResetStats()
	if zero := (impl.CacheStats{}); restored.Stats() != zero {
		t.Fatalf("stats after reset = %+v, want zero", restored.Stats())
	}
}
