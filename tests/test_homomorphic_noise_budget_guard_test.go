package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-other-02"
)

func newNoiseGuard(maxDepth int, freshNoise, noiseFloor, multiplyFactor float64, maxSize int) *impl.HomomorphicNoiseBudgetGuard {
	return impl.NewHomomorphicNoiseBudgetGuard(impl.HomomorphicParams{
		ParamDigest:       "params-2026",
		MaxDepth:          maxDepth,
		FreshNoise:        freshNoise,
		NoiseFloor:        noiseFloor,
		MaxNoise:          freshNoise * 2,
		MultiplyFactor:    multiplyFactor,
		MaxCiphertextSize: maxSize,
	})
}

func mustEncrypt(t *testing.T, g *impl.HomomorphicNoiseBudgetGuard, id string, size int) impl.Ciphertext {
	t.Helper()
	ct, err := g.Encrypt(id, size)
	if err != nil {
		t.Fatalf("Encrypt(%q, %d) failed: %v", id, size, err)
	}
	return ct
}

func mustKey(t *testing.T, g *impl.HomomorphicNoiseBudgetGuard, key impl.EvalKey) {
	t.Helper()
	if err := g.RegisterEvalKey(key); err != nil {
		t.Fatalf("RegisterEvalKey(%+v) failed: %v", key, err)
	}
}

func TestEncryptValidatesAndCaps(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	if _, err := g.Encrypt(" ", 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Encrypt("a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero size error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Encrypt("a", 11); !errors.Is(err, impl.ErrSizeLimit) {
		t.Fatalf("oversize ciphertext error = %v, want ErrSizeLimit", err)
	}
	fresh := mustEncrypt(t, g, "a", 2)
	if fresh.Depth != 3 || fresh.Noise != 8 || fresh.Size != 2 || fresh.ParamDigest != "params-2026" {
		t.Fatalf("fresh ciphertext = %+v, want depth 3, noise 8 and size 2", fresh)
	}
	if _, err := g.Encrypt("a", 2); !errors.Is(err, impl.ErrCiphertextExists) {
		t.Fatalf("duplicate ciphertext error = %v, want ErrCiphertextExists", err)
	}
	if stats := g.Stats(); stats.Ciphertexts != 1 {
		t.Fatalf("stats = %+v, want one ciphertext", stats)
	}
}

func TestRegisterEvalKeyValidates(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	if err := g.RegisterEvalKey(impl.EvalKey{Kind: "signature", Version: 1, ParamDigest: "params-2026", Uses: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid kind error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterEvalKey(impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "other", Bits: 2, Uses: 1}); !errors.Is(err, impl.ErrParamMismatch) {
		t.Fatalf("digest mismatch error = %v, want ErrParamMismatch", err)
	}
	if err := g.RegisterEvalKey(impl.EvalKey{Kind: impl.KeyRotation, Version: 0, ParamDigest: "params-2026", Bits: 2, Uses: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero version error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterEvalKey(impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "params-2026", Bits: 0, Uses: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero rotation bits error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterEvalKey(impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "params-2026", Bits: 2, Uses: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero uses error = %v, want ErrInvalidRequest", err)
	}
	mustKey(t, g, impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "params-2026", Bits: 2, Uses: 1})
	if err := g.RegisterEvalKey(impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "params-2026", Bits: 2, Uses: 3}); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if stats := g.Stats(); stats.Keys != 1 {
		t.Fatalf("stats = %+v, want one key", stats)
	}
}

func TestAddSameDepth(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 2)
	mustEncrypt(t, g, "b", 4)
	sum, err := g.Add("a", "b", "sum")
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if sum.Depth != 3 || sum.Noise != 8 || sum.Size != 4 {
		t.Fatalf("sum = %+v, want depth 3, noise 8 and size 4", sum)
	}
	if stats := g.Stats(); stats.Operations != 1 || stats.Ciphertexts != 3 {
		t.Fatalf("stats = %+v, want one operation and three ciphertexts", stats)
	}
}

func TestAddRejectsDepthZero(t *testing.T) {
	g := newNoiseGuard(1, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 1)
	mustEncrypt(t, g, "b", 1)
	mustEncrypt(t, g, "c", 1)
	product, err := g.Multiply("a", "b", "product")
	if err != nil {
		t.Fatalf("Multiply failed: %v", err)
	}
	if product.Depth != 0 {
		t.Fatalf("product depth = %d, want 0", product.Depth)
	}
	if _, err := g.Add("product", "c", "sum"); !errors.Is(err, impl.ErrDepthExhausted) {
		t.Fatalf("depth zero add error = %v, want ErrDepthExhausted", err)
	}
	if _, ok := g.Lookup("sum"); ok {
		t.Fatal("a rejected add stored a ciphertext")
	}
}

func TestMultiplyReducesDepthAndNoise(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 20)
	mustEncrypt(t, g, "a", 1)
	mustEncrypt(t, g, "b", 1)
	mustEncrypt(t, g, "c", 1)
	first, err := g.Multiply("a", "b", "ab")
	if err != nil {
		t.Fatalf("first Multiply failed: %v", err)
	}
	if first.Depth != 2 || first.Noise != 4 {
		t.Fatalf("first product = %+v, want depth 2 and noise 4", first)
	}
	second, err := g.Multiply("ab", "c", "abc")
	if err != nil {
		t.Fatalf("second Multiply failed: %v", err)
	}
	if second.Depth != 1 || second.Noise != 2 {
		t.Fatalf("second product = %+v, want depth 1 and noise 2", second)
	}
}

func TestMultiplyRejectsDepthZero(t *testing.T) {
	g := newNoiseGuard(1, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 1)
	mustEncrypt(t, g, "b", 1)
	if _, err := g.Multiply("a", "b", "ab"); err != nil {
		t.Fatalf("Multiply failed: %v", err)
	}
	if _, err := g.Multiply("ab", "a", "aba"); !errors.Is(err, impl.ErrDepthExhausted) {
		t.Fatalf("depth zero multiply error = %v, want ErrDepthExhausted", err)
	}
	if _, ok := g.Lookup("aba"); ok {
		t.Fatal("a rejected multiply stored a ciphertext")
	}
	before, _ := g.Lookup("ab")
	if before.Depth != 0 || before.Noise != 4 {
		t.Fatalf("source ciphertext changed to %+v", before)
	}
}

func TestMultiplyRejectsNoiseFloor(t *testing.T) {
	g := newNoiseGuard(3, 1.5, 1, 2, 10)
	mustEncrypt(t, g, "a", 1)
	mustEncrypt(t, g, "b", 1)
	if _, err := g.Multiply("a", "b", "ab"); !errors.Is(err, impl.ErrNoiseFloor) {
		t.Fatalf("noise floor error = %v, want ErrNoiseFloor", err)
	}
	if _, ok := g.Lookup("ab"); ok {
		t.Fatal("a rejected multiply stored a ciphertext")
	}
}

func TestRotateRequiresKeyAndReducesDepth(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 2)
	if _, err := g.Rotate("a", "r0", 2); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("missing rotation key error = %v, want ErrKeyNotFound", err)
	}
	mustKey(t, g, impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "params-2026", Bits: 2, Uses: 1})
	rotated, err := g.Rotate("a", "r1", 2)
	if err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if rotated.Depth != 2 || rotated.Noise != 8 {
		t.Fatalf("rotated = %+v, want depth 2 and noise 8", rotated)
	}
	if _, err := g.Rotate("a", "r2", 2); !errors.Is(err, impl.ErrKeyExhausted) {
		t.Fatalf("exhausted rotation key error = %v, want ErrKeyExhausted", err)
	}
}

func TestRelinearizeRequiresKey(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 2)
	if _, err := g.Relinearize("a", "l0"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("missing relinearization key error = %v, want ErrKeyNotFound", err)
	}
	mustKey(t, g, impl.EvalKey{Kind: impl.KeyRelinearization, Version: 1, ParamDigest: "params-2026", Uses: 1})
	linear, err := g.Relinearize("a", "l1")
	if err != nil {
		t.Fatalf("Relinearize failed: %v", err)
	}
	if linear.Depth != 3 || linear.Noise != 8 {
		t.Fatalf("relinearized = %+v, want depth 3 and noise 8", linear)
	}
	if _, err := g.Relinearize("a", "l2"); !errors.Is(err, impl.ErrKeyExhausted) {
		t.Fatalf("exhausted relinearization key error = %v, want ErrKeyExhausted", err)
	}
}

func TestBootstrapRequiresMatchingKey(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 2)
	if _, err := g.Bootstrap("a", "b0"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("missing bootstrap key error = %v, want ErrKeyNotFound", err)
	}
	mustKey(t, g, impl.EvalKey{Kind: impl.KeyBootstrap, Version: 1, ParamDigest: "params-2026", Uses: 1})
	if _, err := g.Bootstrap("a", "b1"); err != nil {
		t.Fatalf("Bootstrap failed: %v", err)
	}
	if _, err := g.Bootstrap("a", "b2"); !errors.Is(err, impl.ErrKeyExhausted) {
		t.Fatalf("exhausted bootstrap key error = %v, want ErrKeyExhausted", err)
	}
}

func TestBootstrapRejectsLowNoise(t *testing.T) {
	g := newNoiseGuard(3, 1, 1, 2, 10)
	mustKey(t, g, impl.EvalKey{Kind: impl.KeyBootstrap, Version: 1, ParamDigest: "params-2026", Uses: 1})
	mustEncrypt(t, g, "a", 2)
	if _, err := g.Bootstrap("a", "b1"); !errors.Is(err, impl.ErrNoiseFloor) {
		t.Fatalf("low noise bootstrap error = %v, want ErrNoiseFloor", err)
	}
	if _, ok := g.Lookup("b1"); ok {
		t.Fatal("a rejected bootstrap stored a ciphertext")
	}
}

func TestResultSizeCap(t *testing.T) {
	g := newNoiseGuard(2, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 6)
	mustEncrypt(t, g, "b", 6)
	if _, err := g.Add("a", "b", "sum"); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if _, err := g.Multiply("a", "b", "product"); !errors.Is(err, impl.ErrSizeLimit) {
		t.Fatalf("result size error = %v, want ErrSizeLimit", err)
	}
}

func TestStats(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	mustEncrypt(t, g, "a", 1)
	mustEncrypt(t, g, "b", 1)
	if _, err := g.Add("a", "b", "sum"); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if _, err := g.Rotate("a", "r1", 1); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("rotation without key error = %v, want ErrKeyNotFound", err)
	}
	stats := g.Stats()
	if stats.Ciphertexts != 3 || stats.Keys != 0 || stats.Operations != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want three ciphertexts, one operation and one rejection", stats)
	}
}

func TestSnapshotRestorePreservesCiphertexts(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	mustKey(t, g, impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "params-2026", Bits: 2, Uses: 2})
	mustEncrypt(t, g, "a", 2)
	mustEncrypt(t, g, "b", 2)
	if _, err := g.Multiply("a", "b", "ab"); err != nil {
		t.Fatalf("Multiply failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewHomomorphicNoiseBudgetGuard(impl.HomomorphicParams{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Params() != g.Params() {
		t.Fatalf("restored params = %+v, want %+v", restored.Params(), g.Params())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	product, ok := restored.Lookup("ab")
	if !ok || product.Depth != 2 || product.Noise != 4 {
		t.Fatalf("restored product = %+v/%v, want depth 2 and noise 4", product, ok)
	}
	if _, err := restored.Add("a", "b", "sum"); err != nil {
		t.Fatalf("Add after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup("ab"); !ok {
		t.Fatal("malformed restore discarded the ciphertext store")
	}
}

func TestConcurrentRotateConsumesKeys(t *testing.T) {
	g := newNoiseGuard(3, 8, 1, 2, 10)
	mustKey(t, g, impl.EvalKey{Kind: impl.KeyRotation, Version: 1, ParamDigest: "params-2026", Bits: 2, Uses: 2})
	mustEncrypt(t, g, "a", 1)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := g.Rotate("a", fmt.Sprintf("r-%d", index), 2)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	exhausted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrKeyExhausted):
			exhausted++
		default:
			t.Fatalf("unexpected rotate error: %v", err)
		}
	}
	if accepted != 2 || exhausted != 6 {
		t.Fatalf("accepted/exhausted = %d/%d, want 2/6", accepted, exhausted)
	}
	if stats := g.Stats(); stats.Operations != 2 {
		t.Fatalf("operations = %d, want 2", stats.Operations)
	}
}
