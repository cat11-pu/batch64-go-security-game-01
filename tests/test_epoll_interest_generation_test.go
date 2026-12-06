package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-08"
)

func newInterestWatcher(cfg impl.InterestConfig) *impl.EpollInterestGeneration {
	return impl.NewEpollInterestGeneration(cfg)
}

func mustOpen(t *testing.T, e *impl.EpollInterestGeneration, path string) int {
	t.Helper()
	fd, err := e.Open(path)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", path, err)
	}
	return fd
}

func mustRegister(t *testing.T, e *impl.EpollInterestGeneration, fd int, mask uint32) impl.Watch {
	t.Helper()
	watch, err := e.Register(fd, mask)
	if err != nil {
		t.Fatalf("Register(%d, %d) failed: %v", fd, mask, err)
	}
	return watch
}

func TestOpenValidatesAndReusesLowestFD(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	if _, err := e.Open(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	first := mustOpen(t, e, "alpha")
	second := mustOpen(t, e, "beta")
	if first != 1 || second != 2 {
		t.Fatalf("fd allocation = %d/%d, want 1/2", first, second)
	}
	if err := e.Close(first); err != nil {
		t.Fatalf("Close(%d) failed: %v", first, err)
	}
	third := mustOpen(t, e, "gamma")
	if third != first {
		t.Fatalf("reused fd = %d, want %d", third, first)
	}
	stats := e.Stats()
	if stats.OpenDescriptors != 2 || stats.OpenFDs != 2 {
		t.Fatalf("stats = %+v, want two descriptions on two fds", stats)
	}
}

func TestDupSharesIdentityAndRefCount(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	original, ok := e.DescriptorStatus(fd)
	if !ok {
		t.Fatalf("DescriptorStatus(%d) missing", fd)
	}
	dup, err := e.Dup(fd)
	if err != nil {
		t.Fatalf("Dup(%d) failed: %v", fd, err)
	}
	copied, ok := e.DescriptorStatus(dup)
	if !ok || copied.Identity != original.Identity || copied.RefCount != 2 {
		t.Fatalf("duplicated descriptor = %+v/%v, want identity %d and refcount 2", copied, ok, original.Identity)
	}
	if _, err := e.Dup(99); !errors.Is(err, impl.ErrDescriptorNotFound) {
		t.Fatalf("unknown dup error = %v, want ErrDescriptorNotFound", err)
	}
}

func TestCloseDuplicateKeepsWatchActive(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	watch := mustRegister(t, e, fd, 1)
	dup, err := e.Dup(fd)
	if err != nil {
		t.Fatalf("Dup(%d) failed: %v", fd, err)
	}
	if err := e.Close(dup); err != nil {
		t.Fatalf("Close(%d) failed: %v", dup, err)
	}
	got, ok := e.Lookup(watch.Token)
	if !ok || !got.Active {
		t.Fatalf("Lookup(%q) = %+v/%v, want active watch", watch.Token, got, ok)
	}
	status, ok := e.DescriptorStatus(fd)
	if !ok || status.RefCount != 1 || !status.Watched {
		t.Fatalf("descriptor status = %+v/%v, want refcount 1 and watched", status, ok)
	}
	delivery, err := e.Deliver(fd, 1)
	if err != nil || !delivery.Delivered || delivery.Token != watch.Token {
		t.Fatalf("delivery = %+v/%v, want token %q delivered", delivery, err, watch.Token)
	}
}

func TestCloseLastReferenceInvalidatesToken(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	watch := mustRegister(t, e, fd, 1)
	if err := e.Close(fd); err != nil {
		t.Fatalf("Close(%d) failed: %v", fd, err)
	}
	if _, ok := e.Lookup(watch.Token); ok {
		t.Fatalf("Lookup(%q) still active after last close", watch.Token)
	}
	if _, ok := e.DescriptorStatus(fd); ok {
		t.Fatalf("DescriptorStatus(%d) still present after close", fd)
	}
	if _, err := e.Deliver(fd, 1); !errors.Is(err, impl.ErrDescriptorNotFound) {
		t.Fatalf("deliver on closed fd error = %v, want ErrDescriptorNotFound", err)
	}
	stats := e.Stats()
	if stats.Watches != 0 || stats.Invalidated != 1 {
		t.Fatalf("stats = %+v, want zero watches and one invalidation", stats)
	}
}

func TestRegisterValidatesMaskAndDuplicates(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	if _, err := e.Register(1, 1); !errors.Is(err, impl.ErrDescriptorNotFound) {
		t.Fatalf("register on missing fd error = %v, want ErrDescriptorNotFound", err)
	}
	fd := mustOpen(t, e, "alpha")
	if _, err := e.Register(fd, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero mask error = %v, want ErrInvalidRequest", err)
	}
	watch := mustRegister(t, e, fd, 1)
	if watch.Token == "" || !watch.Active || watch.Identity == 0 {
		t.Fatalf("watch = %+v, want active token with identity", watch)
	}
	dup, err := e.Dup(fd)
	if err != nil {
		t.Fatalf("Dup(%d) failed: %v", fd, err)
	}
	if _, err := e.Register(dup, 2); !errors.Is(err, impl.ErrAlreadyWatched) {
		t.Fatalf("duplicate register error = %v, want ErrAlreadyWatched", err)
	}
}

func TestRegisterBudgetCapsWatches(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{MaxWatches: 1})
	first := mustOpen(t, e, "alpha")
	second := mustOpen(t, e, "beta")
	mustRegister(t, e, first, 1)
	if _, err := e.Register(second, 1); !errors.Is(err, impl.ErrWatchBudget) {
		t.Fatalf("watch budget error = %v, want ErrWatchBudget", err)
	}
	if stats := e.Stats(); stats.Watches != 1 {
		t.Fatalf("watches = %d, want 1", stats.Watches)
	}
}

func TestTokenWidthCapsRegistration(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{MaxTokenBytes: 3})
	fd := mustOpen(t, e, "alpha")
	if _, err := e.Register(fd, 1); !errors.Is(err, impl.ErrTokenTooWide) {
		t.Fatalf("narrow token error = %v, want ErrTokenTooWide", err)
	}
	if stats := e.Stats(); stats.Watches != 0 || stats.Invalidated != 0 {
		t.Fatalf("stats after rejected registration = %+v, want no watches", stats)
	}
}

func TestModifyUpdatesMask(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	watch := mustRegister(t, e, fd, 1)
	if err := e.Modify("missing", 3); !errors.Is(err, impl.ErrWatchNotFound) {
		t.Fatalf("modify unknown token error = %v, want ErrWatchNotFound", err)
	}
	if err := e.Modify(watch.Token, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("modify zero mask error = %v, want ErrInvalidRequest", err)
	}
	if err := e.Modify(watch.Token, 6); err != nil {
		t.Fatalf("Modify failed: %v", err)
	}
	got, ok := e.Lookup(watch.Token)
	if !ok || got.Mask != 6 {
		t.Fatalf("watch after modify = %+v/%v, want mask 6", got, ok)
	}
}

func TestRemoveInvalidatesTokenButKeepsDescriptor(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	watch := mustRegister(t, e, fd, 1)
	if err := e.Remove(watch.Token); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, ok := e.Lookup(watch.Token); ok {
		t.Fatalf("removed watch %q still active", watch.Token)
	}
	status, ok := e.DescriptorStatus(fd)
	if !ok || status.Watched {
		t.Fatalf("descriptor status = %+v/%v, want open and unwatched", status, ok)
	}
	again := mustRegister(t, e, fd, 2)
	if again.Token == watch.Token {
		t.Fatalf("re-registration reused token %q", watch.Token)
	}
	if err := e.Remove(watch.Token); !errors.Is(err, impl.ErrWatchNotFound) {
		t.Fatalf("second remove error = %v, want ErrWatchNotFound", err)
	}
}

func TestDeliverOnlyToWatchedDescription(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	delivery, err := e.Deliver(fd, 1)
	if err != nil || delivery.Delivered {
		t.Fatalf("unwatched delivery = %+v/%v, want undelivered without error", delivery, err)
	}
	if _, err := e.Deliver(fd, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero event error = %v, want ErrInvalidRequest", err)
	}
	watch := mustRegister(t, e, fd, 1)
	delivery, err = e.Deliver(fd, 4)
	if err != nil || !delivery.Delivered || delivery.Token != watch.Token || delivery.Mask != 4 {
		t.Fatalf("delivery = %+v/%v, want token %q and mask 4", delivery, err, watch.Token)
	}
	got, ok := e.Lookup(watch.Token)
	if !ok || got.Deliveries != 1 {
		t.Fatalf("watch deliveries = %+v/%v, want 1", got, ok)
	}
}

func TestFDReuseGetsNewIdentity(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	before, ok := e.DescriptorStatus(fd)
	if !ok {
		t.Fatalf("DescriptorStatus(%d) missing", fd)
	}
	if err := e.Close(fd); err != nil {
		t.Fatalf("Close(%d) failed: %v", fd, err)
	}
	reused := mustOpen(t, e, "replacement")
	if reused != fd {
		t.Fatalf("reused fd = %d, want %d", reused, fd)
	}
	after, ok := e.DescriptorStatus(reused)
	if !ok || after.Identity == before.Identity || after.Identity <= before.Identity {
		t.Fatalf("reused identity = %+v/%v, want a fresh identity above %d", after, ok, before.Identity)
	}
}

func TestNestDepthCapped(t *testing.T) {
	parent := newInterestWatcher(impl.InterestConfig{MaxDepth: 1})
	child := newInterestWatcher(impl.InterestConfig{MaxDepth: 1})
	grandchild := newInterestWatcher(impl.InterestConfig{MaxDepth: 1})
	parentFD := mustOpen(t, parent, "parent")
	childFD := mustOpen(t, child, "child")
	grandchildFD := mustOpen(t, grandchild, "grandchild")
	parentWatch := mustRegister(t, parent, parentFD, 1)
	childWatch := mustRegister(t, child, childFD, 1)
	mustRegister(t, grandchild, grandchildFD, 1)
	if err := parent.Nest(parentWatch.Token, child); err != nil {
		t.Fatalf("first Nest failed: %v", err)
	}
	if child.Depth() != 1 {
		t.Fatalf("child depth = %d, want 1", child.Depth())
	}
	if err := child.Nest(childWatch.Token, grandchild); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("deep Nest error = %v, want ErrDepthExceeded", err)
	}
	if grandchild.Depth() != 0 {
		t.Fatalf("rejected child depth = %d, want 0", grandchild.Depth())
	}
	if err := parent.Nest("missing", grandchild); !errors.Is(err, impl.ErrWatchNotFound) {
		t.Fatalf("unknown parent token error = %v, want ErrWatchNotFound", err)
	}
	if err := parent.Nest(parentWatch.Token, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("nil child error = %v, want ErrInvalidRequest", err)
	}
	if err := parent.Nest(parentWatch.Token, parent); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self nest error = %v, want ErrInvalidRequest", err)
	}
}

func TestStatsReportsDescriptorsAndWatches(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	first := mustOpen(t, e, "alpha")
	second := mustOpen(t, e, "beta")
	if _, err := e.Dup(first); err != nil {
		t.Fatalf("Dup(%d) failed: %v", first, err)
	}
	alphaWatch := mustRegister(t, e, first, 1)
	betaWatch := mustRegister(t, e, second, 2)
	if err := e.Remove(betaWatch.Token); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	stats := e.Stats()
	if stats.OpenDescriptors != 2 || stats.OpenFDs != 3 {
		t.Fatalf("descriptor stats = %+v, want two descriptions on three fds", stats)
	}
	if stats.Watches != 1 || stats.Invalidated != 1 {
		t.Fatalf("watch stats = %+v, want one active and one invalidated", stats)
	}
	if _, ok := e.Lookup(alphaWatch.Token); !ok {
		t.Fatalf("active watch %q missing from lookup", alphaWatch.Token)
	}
}

func TestConcurrentDupAndCloseKeepsDescription(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	watch := mustRegister(t, e, fd, 1)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dup, err := e.Dup(fd)
			if err != nil {
				errs <- err
				return
			}
			errs <- e.Close(dup)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent dup/close error = %v", err)
		}
	}
	status, ok := e.DescriptorStatus(fd)
	if !ok || status.RefCount != 1 || !status.Watched {
		t.Fatalf("status after concurrent copies = %+v/%v, want refcount 1 and watched", status, ok)
	}
	if _, ok := e.Lookup(watch.Token); !ok {
		t.Fatalf("watch %q was invalidated by duplicate closes", watch.Token)
	}
	stats := e.Stats()
	if stats.OpenFDs != 1 || stats.Watches != 1 {
		t.Fatalf("stats = %+v, want one fd and one watch", stats)
	}
}

func TestConcurrentRegisterCreatesOneWatch(t *testing.T) {
	e := newInterestWatcher(impl.InterestConfig{})
	fd := mustOpen(t, e, "alpha")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.Register(fd, 1)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrAlreadyWatched):
		default:
			t.Fatalf("unexpected register error = %v", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted registrations = %d, want exactly 1", accepted)
	}
	if stats := e.Stats(); stats.Watches != 1 {
		t.Fatalf("watches = %d, want 1", stats.Watches)
	}
}
