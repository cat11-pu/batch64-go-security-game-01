package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-10"
)

func newLoopWarden(cfg impl.LoopConfig) *impl.LoopAutoclearWarden {
	return impl.NewLoopAutoclearWarden(cfg)
}

func mustLoopDevice(t *testing.T, w *impl.LoopAutoclearWarden, deviceID string) {
	t.Helper()
	if err := w.CreateDevice(deviceID); err != nil {
		t.Fatalf("CreateDevice(%q) failed: %v", deviceID, err)
	}
}

func mustLoopBacking(t *testing.T, w *impl.LoopAutoclearWarden, path string, size int64) impl.BackingFile {
	t.Helper()
	file, err := w.RegisterBacking(path, size)
	if err != nil {
		t.Fatalf("RegisterBacking(%q, %d) failed: %v", path, size, err)
	}
	return file
}

func mustLoopBind(t *testing.T, w *impl.LoopAutoclearWarden, deviceID, path string, autoclear bool) impl.BindResult {
	t.Helper()
	result, err := w.Bind(deviceID, path, autoclear)
	if err != nil {
		t.Fatalf("Bind(%q, %q, %v) failed: %v", deviceID, path, autoclear, err)
	}
	return result
}

func TestCreateDeviceValidatesAndCaps(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{MaxDevices: 1})
	if err := w.CreateDevice(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	mustLoopDevice(t, w, "loop0")
	if err := w.CreateDevice("loop0"); !errors.Is(err, impl.ErrDeviceExists) {
		t.Fatalf("duplicate device error = %v, want ErrDeviceExists", err)
	}
	if err := w.CreateDevice("loop1"); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("device limit error = %v, want ErrDeviceLimit", err)
	}
}

func TestRegisterBackingValidatesSize(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{MaxBackingSize: 1024})
	if _, err := w.RegisterBacking("", 512); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank backing error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.RegisterBacking("a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero size error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.RegisterBacking("a", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("undersized backing error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.RegisterBacking("big", 2048); !errors.Is(err, impl.ErrBackingTooLarge) {
		t.Fatalf("oversized backing error = %v, want ErrBackingTooLarge", err)
	}
	file := mustLoopBacking(t, w, "a", 512)
	if file.Identity == 0 || file.Size != 512 {
		t.Fatalf("backing = %+v, want identity and size 512", file)
	}
	if _, err := w.RegisterBacking("a", 512); !errors.Is(err, impl.ErrBackingExists) {
		t.Fatalf("duplicate backing error = %v, want ErrBackingExists", err)
	}
}

func TestBindRequiresDeviceAndBacking(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopBacking(t, w, "a", 512)
	if _, err := w.Bind("loop0", "a", false); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("unknown device bind error = %v, want ErrDeviceNotFound", err)
	}
	mustLoopDevice(t, w, "loop0")
	if _, err := w.Bind("loop0", "missing", false); !errors.Is(err, impl.ErrBackingNotFound) {
		t.Fatalf("unknown backing bind error = %v, want ErrBackingNotFound", err)
	}
	status, ok := w.DeviceStatus("loop0")
	if !ok || status.Bound {
		t.Fatalf("device after rejected bind = %+v/%v, want unbound", status, ok)
	}
}

func TestBindRejectsSectorBudget(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{MaxSectors: 1})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "big", 1024)
	if _, err := w.Bind("loop0", "big", false); !errors.Is(err, impl.ErrSectorBudget) {
		t.Fatalf("sector budget error = %v, want ErrSectorBudget", err)
	}
	mustLoopBacking(t, w, "small", 512)
	result := mustLoopBind(t, w, "loop0", "small", false)
	if result.Sectors != 1 {
		t.Fatalf("sectors = %d, want 1", result.Sectors)
	}
}

func TestExclusiveBindingRejectsSecondDevice(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopDevice(t, w, "loop1")
	first := mustLoopBacking(t, w, "a", 1024)
	mustLoopBacking(t, w, "b", 512)
	bound := mustLoopBind(t, w, "loop0", "a", false)
	if bound.BackingIdentity != first.Identity {
		t.Fatalf("bound identity = %d, want %d", bound.BackingIdentity, first.Identity)
	}
	if _, err := w.Bind("loop1", "a", false); !errors.Is(err, impl.ErrBackingInUse) {
		t.Fatalf("second bind error = %v, want ErrBackingInUse", err)
	}
	status, ok := w.DeviceStatus("loop0")
	if !ok || !status.Bound || status.BackingIdentity != first.Identity {
		t.Fatalf("first binding = %+v/%v, want identity %d", status, ok, first.Identity)
	}
	if stats := w.Stats(); stats.RejectedBinds != 1 {
		t.Fatalf("rejected binds = %d, want 1", stats.RejectedBinds)
	}
	mustLoopBind(t, w, "loop1", "b", false)
}

func TestOpenAndCloseTrackOpeners(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "a", 512)
	mustLoopBind(t, w, "loop0", "a", false)
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("second Open failed: %v", err)
	}
	status, _ := w.DeviceStatus("loop0")
	if status.Openers != 2 {
		t.Fatalf("openers = %d, want 2", status.Openers)
	}
	if err := w.Close("loop0"); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	if err := w.Close("loop0"); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	status, _ = w.DeviceStatus("loop0")
	if status.Openers != 0 || !status.Bound {
		t.Fatalf("status after closes = %+v, want bound with zero openers", status)
	}
	if err := w.Close("loop0"); !errors.Is(err, impl.ErrDeviceNotOpen) {
		t.Fatalf("extra Close error = %v, want ErrDeviceNotOpen", err)
	}
}

func TestAutoclearOnLastCloseReleasesDevice(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "a", 1024)
	mustLoopBacking(t, w, "b", 512)
	mustLoopBind(t, w, "loop0", "a", true)
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("second Open failed: %v", err)
	}
	if err := w.Close("loop0"); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	status, _ := w.DeviceStatus("loop0")
	if !status.Bound || status.Openers != 1 {
		t.Fatalf("status after first close = %+v, want still bound with one opener", status)
	}
	if err := w.Close("loop0"); err != nil {
		t.Fatalf("last Close failed: %v", err)
	}
	status, ok := w.DeviceStatus("loop0")
	if !ok || status.Bound || status.Openers != 0 || !status.Cleared {
		t.Fatalf("status after last close = %+v/%v, want cleared and unbound", status, ok)
	}
	if stats := w.Stats(); stats.Cleared != 1 {
		t.Fatalf("cleared count = %d, want 1", stats.Cleared)
	}
	mustLoopBind(t, w, "loop0", "b", false)
}

func TestManualUnbindRequiresNoOpeners(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "a", 512)
	mustLoopBacking(t, w, "b", 512)
	mustLoopBind(t, w, "loop0", "a", false)
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if err := w.Unbind("loop0"); !errors.Is(err, impl.ErrDeviceBusy) {
		t.Fatalf("busy unbind error = %v, want ErrDeviceBusy", err)
	}
	if err := w.Close("loop0"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := w.Unbind("loop0"); err != nil {
		t.Fatalf("Unbind failed: %v", err)
	}
	status, _ := w.DeviceStatus("loop0")
	if status.Bound {
		t.Fatalf("status after unbind = %+v, want unbound", status)
	}
	if err := w.Unbind("loop0"); !errors.Is(err, impl.ErrDeviceUnbound) {
		t.Fatalf("second unbind error = %v, want ErrDeviceUnbound", err)
	}
	mustLoopBind(t, w, "loop0", "b", false)
}

func TestReadWriteRequireOpenAndBounds(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "a", 1024)
	mustLoopBind(t, w, "loop0", "a", false)
	if _, err := w.Read("loop0", 1); !errors.Is(err, impl.ErrDeviceNotOpen) {
		t.Fatalf("closed read error = %v, want ErrDeviceNotOpen", err)
	}
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := w.Read("loop0", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero read error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.Read("loop0", 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized read error = %v, want ErrInvalidRequest", err)
	}
	read, err := w.Read("loop0", 2)
	if err != nil || read.Sectors != 2 || read.Bytes != 1024 {
		t.Fatalf("read = %+v/%v, want two sectors and 1024 bytes", read, err)
	}
	write, err := w.Write("loop0", 1)
	if err != nil || write.Sectors != 1 || write.Bytes != 512 {
		t.Fatalf("write = %+v/%v, want one sector and 512 bytes", write, err)
	}
}

func TestIdentityMismatchFailsIO(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	original := mustLoopBacking(t, w, "a", 1024)
	mustLoopBind(t, w, "loop0", "a", false)
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	replacement, err := w.ReplaceBacking("a")
	if err != nil {
		t.Fatalf("ReplaceBacking failed: %v", err)
	}
	if replacement.Identity == original.Identity {
		t.Fatalf("replacement identity = %d, want a fresh value", replacement.Identity)
	}
	if _, err := w.Read("loop0", 1); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("read after replacement error = %v, want ErrIdentityMismatch", err)
	}
	if _, err := w.Write("loop0", 1); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("write after replacement error = %v, want ErrIdentityMismatch", err)
	}
	status, ok := w.DeviceStatus("loop0")
	if !ok || !status.Bound || status.BackingIdentity != original.Identity {
		t.Fatalf("binding after mismatch = %+v/%v, want original identity %d", status, ok, original.Identity)
	}
	if stats := w.Stats(); stats.IdentityMismatches != 2 {
		t.Fatalf("identity mismatches = %d, want 2", stats.IdentityMismatches)
	}
}

func TestResizeBackingUpdatesBinding(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "a", 512)
	mustLoopBind(t, w, "loop0", "a", false)
	if err := w.ResizeBacking("a", 2048); err != nil {
		t.Fatalf("ResizeBacking failed: %v", err)
	}
	if err := w.ResizeBacking("missing", 512); !errors.Is(err, impl.ErrBackingNotFound) {
		t.Fatalf("unknown resize error = %v, want ErrBackingNotFound", err)
	}
	if err := w.ResizeBacking("a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero resize error = %v, want ErrInvalidRequest", err)
	}
	if err := w.Unbind("loop0"); err != nil {
		t.Fatalf("Unbind failed: %v", err)
	}
	result, err := w.Bind("loop0", "a", false)
	if err != nil || result.Sectors != 4 {
		t.Fatalf("rebind = %+v/%v, want four sectors", result, err)
	}
}

func TestDeviceStatusAndStats(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopDevice(t, w, "loop1")
	mustLoopBacking(t, w, "a", 1024)
	mustLoopBacking(t, w, "b", 512)
	mustLoopBind(t, w, "loop0", "a", true)
	mustLoopBind(t, w, "loop1", "b", false)
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	status, ok := w.DeviceStatus("loop1")
	if !ok || !status.Bound || status.Autoclear || status.Sectors != 1 {
		t.Fatalf("loop1 status = %+v/%v, want bound without autoclear and one sector", status, ok)
	}
	stats := w.Stats()
	if stats.Devices != 2 || stats.Bound != 2 || stats.Opened != 1 {
		t.Fatalf("stats = %+v, want two devices, two bound and one open", stats)
	}
	if _, ok := w.DeviceStatus("missing"); ok {
		t.Fatal("DeviceStatus reported an unknown device")
	}
}

func TestConcurrentOpenCloseTracksOpeners(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "a", 512)
	mustLoopBind(t, w, "loop0", "a", false)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.Open("loop0"); err != nil {
				errs <- err
				return
			}
			errs <- w.Close("loop0")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent open/close error = %v", err)
		}
	}
	status, ok := w.DeviceStatus("loop0")
	if !ok || !status.Bound || status.Openers != 0 {
		t.Fatalf("status after concurrent openers = %+v/%v, want bound with zero openers", status, ok)
	}
	if stats := w.Stats(); stats.Opened != 0 {
		t.Fatalf("open devices = %d, want 0", stats.Opened)
	}
}

func TestSnapshotRestorePreservesBindings(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopDevice(t, w, "loop1")
	first := mustLoopBacking(t, w, "a", 1024)
	mustLoopBacking(t, w, "b", 512)
	mustLoopBind(t, w, "loop0", "a", true)
	mustLoopBind(t, w, "loop1", "b", false)
	if err := w.Open("loop0"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLoopWarden(impl.LoopConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	status, ok := restored.DeviceStatus("loop0")
	if !ok || !status.Bound || !status.Autoclear || status.Openers != 0 {
		t.Fatalf("restored loop0 = %+v/%v, want bound autoclear device with zero openers", status, ok)
	}
	if status.BackingIdentity != first.Identity || status.BackingSize != 1024 || status.Sectors != 2 {
		t.Fatalf("restored binding = %+v, want identity %d, size 1024 and two sectors", status, first.Identity)
	}
	other, ok := restored.DeviceStatus("loop1")
	if !ok || !other.Bound || other.BackingPath != "b" {
		t.Fatalf("restored loop1 = %+v/%v, want bound to b", other, ok)
	}
	if err := restored.Open("loop0"); err != nil {
		t.Fatalf("restored Open failed: %v", err)
	}
	read, err := restored.Read("loop0", 2)
	if err != nil || read.Bytes != 1024 {
		t.Fatalf("restored read = %+v/%v, want 1024 bytes", read, err)
	}
	if stats := restored.Stats(); stats.Devices != 2 || stats.Bound != 2 || stats.Opened != 1 {
		t.Fatalf("restored stats = %+v, want two devices, two bound and one open", stats)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	w := newLoopWarden(impl.LoopConfig{})
	mustLoopDevice(t, w, "loop0")
	mustLoopBacking(t, w, "a", 512)
	mustLoopBind(t, w, "loop0", "a", true)
	before, ok := w.DeviceStatus("loop0")
	if !ok {
		t.Fatal("DeviceStatus missing before restore")
	}
	if err := w.Restore([]byte("not-a-loop")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := w.DeviceStatus("loop0")
	if !ok || after != before {
		t.Fatalf("device after bad restore = %+v/%v, want %+v", after, ok, before)
	}
	if stats := w.Stats(); stats.Devices != 1 || stats.Bound != 1 {
		t.Fatalf("stats after bad restore = %+v, want one bound device", stats)
	}
}
