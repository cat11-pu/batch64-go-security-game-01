package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-net-08"
)

var leaseNow = time.Date(2026, 10, 9, 10, 0, 0, 0, time.UTC)

const leaseAddr = "198.51.100.10"

func newLeaseTable(maxBlocks int) *impl.PortBlockLease {
	l := impl.NewPortBlockLease(impl.LeaseConfig{
		BasePort:            20000,
		BlockLength:         10,
		LeaseTTL:            30 * time.Minute,
		QuarantineTTL:       10 * time.Minute,
		MaxBlocks:           maxBlocks,
		MaxMappingsPerBlock: 4,
	})
	l.SetNow(leaseNow)
	return l
}

func mustLease(t *testing.T, l *impl.PortBlockLease, subscriberID, addr string) impl.PortBlock {
	t.Helper()
	block, err := l.LeaseBlock(subscriberID, addr)
	if err != nil {
		t.Fatalf("LeaseBlock(%q, %q) failed: %v", subscriberID, addr, err)
	}
	return block
}

func mustMap(t *testing.T, l *impl.PortBlockLease, subscriberID string, port int) impl.PortMapping {
	t.Helper()
	mapping, err := l.MapPort(subscriberID, port)
	if err != nil {
		t.Fatalf("MapPort(%q, %d) failed: %v", subscriberID, port, err)
	}
	return mapping
}

func TestLeaseBlockValidatesInput(t *testing.T) {
	l := newLeaseTable(8)
	if _, err := l.LeaseBlock("  ", leaseAddr); !errors.Is(err, impl.ErrInvalidLease) {
		t.Fatalf("blank subscriber error = %v, want ErrInvalidLease", err)
	}
	if _, err := l.LeaseBlock("sub-a", "  "); !errors.Is(err, impl.ErrInvalidLease) {
		t.Fatalf("blank address error = %v, want ErrInvalidLease", err)
	}
	broken := impl.NewPortBlockLease(impl.LeaseConfig{BasePort: 20000, BlockLength: 0, LeaseTTL: time.Minute, QuarantineTTL: time.Minute})
	broken.SetNow(leaseNow)
	if _, err := broken.LeaseBlock("sub-a", leaseAddr); !errors.Is(err, impl.ErrInvalidLease) {
		t.Fatalf("zero block length error = %v, want ErrInvalidLease", err)
	}
	if stats := l.Stats(); stats.Blocks != 0 || stats.Quarantined != 0 {
		t.Fatalf("stats after rejected leases = %+v, want an empty table", stats)
	}
}

func TestLeaseBlockAllocatesContiguousBlocks(t *testing.T) {
	l := newLeaseTable(8)
	first := mustLease(t, l, "sub-a", leaseAddr)
	if first.StartPort != 20000 || first.Length != 10 {
		t.Fatalf("first block = %+v, want ports 20000..20009", first)
	}
	if first.State != impl.BlockLeased || first.ActiveMappings != 0 {
		t.Fatalf("first block state = %+v, want a leased block without mappings", first)
	}
	if !first.ExpiresAt.Equal(leaseNow.Add(30 * time.Minute)) {
		t.Fatalf("expires at = %v, want %v", first.ExpiresAt, leaseNow.Add(30*time.Minute))
	}
	second := mustLease(t, l, "sub-b", leaseAddr)
	if second.StartPort != 20010 {
		t.Fatalf("second block start = %d, want 20010", second.StartPort)
	}
	other := mustLease(t, l, "sub-c", "198.51.100.11")
	if other.StartPort != 20000 {
		t.Fatalf("block on another address = %d, want 20000", other.StartPort)
	}
	if stats := l.Stats(); stats.Blocks != 3 {
		t.Fatalf("stats = %+v, want three blocks", stats)
	}
}

func TestLeaseBlockCapsActiveBlocks(t *testing.T) {
	l := newLeaseTable(2)
	mustLease(t, l, "sub-a", leaseAddr)
	mustLease(t, l, "sub-b", leaseAddr)
	if _, err := l.LeaseBlock("sub-c", leaseAddr); !errors.Is(err, impl.ErrBlockBudget) {
		t.Fatalf("third lease error = %v, want ErrBlockBudget", err)
	}
	if stats := l.Stats(); stats.Blocks != 2 {
		t.Fatalf("stats at the block bound = %+v, want two blocks", stats)
	}
	if err := l.ReleaseBlock("sub-a"); err != nil {
		t.Fatalf("ReleaseBlock failed: %v", err)
	}
	third := mustLease(t, l, "sub-c", leaseAddr)
	if third.StartPort != 20020 {
		t.Fatalf("block after release = %d, want 20020", third.StartPort)
	}
	if stats := l.Stats(); stats.Blocks != 2 || stats.Quarantined != 1 {
		t.Fatalf("stats after release = %+v, want two blocks and one quarantined range", stats)
	}
}

func TestMapPortWithinBlock(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	first := mustMap(t, l, "sub-a", 20000)
	if first.SubscriberID != "sub-a" || first.ExternalAddr != leaseAddr || first.ExternalPort != 20000 {
		t.Fatalf("first mapping = %+v, want sub-a on 20000", first)
	}
	if !first.CreatedAt.Equal(leaseNow) {
		t.Fatalf("created at = %v, want %v", first.CreatedAt, leaseNow)
	}
	last := mustMap(t, l, "sub-a", 20009)
	if last.ExternalPort != 20009 {
		t.Fatalf("last mapping = %+v, want port 20009", last)
	}
	for _, port := range []int{20000, 20009} {
		mapping, ok := l.LookupPort("sub-a", port)
		if !ok || mapping.ExternalPort != port {
			t.Fatalf("LookupPort(%d) = %+v/%v, want the bound mapping", port, mapping, ok)
		}
		owner, ok := l.Owner(leaseAddr, port)
		if !ok || owner != "sub-a" {
			t.Fatalf("Owner(%d) = %q/%v, want sub-a", port, owner, ok)
		}
	}
	block, ok := l.Block("sub-a")
	if !ok || block.State != impl.BlockInUse || block.ActiveMappings != 2 {
		t.Fatalf("block = %+v/%v, want an in-use block with two mappings", block, ok)
	}
	if stats := l.Stats(); stats.ActiveMappings != 2 {
		t.Fatalf("stats = %+v, want two active mappings", stats)
	}
}

func TestMapPortOutsideBlockRejected(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	for _, port := range []int{19999, 20010} {
		if _, err := l.MapPort("sub-a", port); !errors.Is(err, impl.ErrPortOutOfBlock) {
			t.Fatalf("MapPort(%d) error = %v, want ErrPortOutOfBlock", port, err)
		}
		if _, ok := l.Owner(leaseAddr, port); ok {
			t.Fatalf("port %d became owned after a rejected mapping", port)
		}
	}
	block, ok := l.Block("sub-a")
	if !ok || block.ActiveMappings != 0 {
		t.Fatalf("block after rejected mappings = %+v/%v, want no mappings", block, ok)
	}
}

func TestMapPortRejectsDuplicate(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	mustMap(t, l, "sub-a", 20003)
	if _, err := l.MapPort("sub-a", 20003); !errors.Is(err, impl.ErrPortInUse) {
		t.Fatalf("duplicate mapping error = %v, want ErrPortInUse", err)
	}
	if stats := l.Stats(); stats.ActiveMappings != 1 {
		t.Fatalf("stats = %+v, want one active mapping", stats)
	}
}

func TestUnmapPortFreesPort(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	mustMap(t, l, "sub-a", 20007)
	if err := l.UnmapPort("sub-a", 20007); err != nil {
		t.Fatalf("UnmapPort failed: %v", err)
	}
	if _, ok := l.LookupPort("sub-a", 20007); ok {
		t.Fatal("LookupPort still reports an unbound port")
	}
	if _, ok := l.Owner(leaseAddr, 20007); ok {
		t.Fatal("Owner still reports an unbound port")
	}
	if err := l.UnmapPort("sub-a", 20007); !errors.Is(err, impl.ErrPortNotMapped) {
		t.Fatalf("repeated unmap error = %v, want ErrPortNotMapped", err)
	}
	if err := l.UnmapPort("sub-a", 20008); !errors.Is(err, impl.ErrPortNotMapped) {
		t.Fatalf("unknown port unmap error = %v, want ErrPortNotMapped", err)
	}
	mustMap(t, l, "sub-a", 20007)
	if stats := l.Stats(); stats.ActiveMappings != 1 {
		t.Fatalf("stats after remap = %+v, want one active mapping", stats)
	}
}

func TestReleaseBlockEntersQuarantine(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	mustMap(t, l, "sub-a", 20001)
	if err := l.UnmapPort("sub-a", 20001); err != nil {
		t.Fatalf("UnmapPort failed: %v", err)
	}
	if err := l.ReleaseBlock("sub-a"); err != nil {
		t.Fatalf("ReleaseBlock failed: %v", err)
	}
	if _, ok := l.Block("sub-a"); ok {
		t.Fatal("a released block is still reported for the subscriber")
	}
	stats := l.Stats()
	if stats.Blocks != 0 || stats.ActiveMappings != 0 || stats.Quarantined != 1 {
		t.Fatalf("stats after release = %+v, want one quarantined range", stats)
	}
	if err := l.ReleaseBlock("sub-a"); !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("repeated release error = %v, want ErrBlockNotFound", err)
	}
}

func TestQuarantineSkipsReallocation(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	if err := l.ReleaseBlock("sub-a"); err != nil {
		t.Fatalf("ReleaseBlock failed: %v", err)
	}
	block := mustLease(t, l, "sub-b", leaseAddr)
	if block.StartPort != 20010 {
		t.Fatalf("block during quarantine = %d, want 20010", block.StartPort)
	}
	if _, ok := l.Owner(leaseAddr, 20000); ok {
		t.Fatal("a quarantined port is still owned")
	}
	if stats := l.Stats(); stats.Quarantined != 1 || stats.Blocks != 1 {
		t.Fatalf("stats = %+v, want one block and one quarantined range", stats)
	}
}

func TestQuarantineExpiresAndReusesRange(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	if err := l.ReleaseBlock("sub-a"); err != nil {
		t.Fatalf("ReleaseBlock failed: %v", err)
	}
	l.SetNow(leaseNow.Add(10*time.Minute + time.Second))
	block := mustLease(t, l, "sub-b", leaseAddr)
	if block.StartPort != 20000 {
		t.Fatalf("block after quarantine = %d, want 20000", block.StartPort)
	}
	if stats := l.Stats(); stats.Quarantined != 0 || stats.Blocks != 1 {
		t.Fatalf("stats after quarantine = %+v, want the range freed", stats)
	}
}

func TestRenewBlockExtendsExpiry(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	l.SetNow(leaseNow.Add(20 * time.Minute))
	renewed, err := l.RenewBlock("sub-a")
	if err != nil {
		t.Fatalf("RenewBlock failed: %v", err)
	}
	if !renewed.ExpiresAt.Equal(leaseNow.Add(50 * time.Minute)) {
		t.Fatalf("expires at = %v, want %v", renewed.ExpiresAt, leaseNow.Add(50*time.Minute))
	}
	if renewed.StartPort != 20000 || renewed.State != impl.BlockLeased {
		t.Fatalf("renewed block = %+v, want the same leased block", renewed)
	}
	if _, err := l.RenewBlock("sub-missing"); !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("renew unknown block error = %v, want ErrBlockNotFound", err)
	}
}

func TestLeaseExpiryMovesToQuarantine(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	l.SetNow(leaseNow.Add(30*time.Minute + time.Minute))
	if _, ok := l.Block("sub-a"); ok {
		t.Fatal("an expired block is still reported for the subscriber")
	}
	if stats := l.Stats(); stats.Quarantined != 1 || stats.Blocks != 0 {
		t.Fatalf("stats after expiry = %+v, want one quarantined range", stats)
	}
	second := mustLease(t, l, "sub-b", leaseAddr)
	if second.StartPort != 20010 {
		t.Fatalf("block after expiry = %d, want 20010", second.StartPort)
	}
	l.SetNow(leaseNow.Add(42 * time.Minute))
	third := mustLease(t, l, "sub-c", leaseAddr)
	if third.StartPort != 20000 {
		t.Fatalf("block after quarantine = %d, want 20000", third.StartPort)
	}
}

func TestSnapshotRestorePreservesLeases(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	mustMap(t, l, "sub-a", 20002)
	mustLease(t, l, "sub-b", leaseAddr)
	mustLease(t, l, "sub-c", leaseAddr)
	if err := l.ReleaseBlock("sub-c"); err != nil {
		t.Fatalf("ReleaseBlock failed: %v", err)
	}
	l.SetNow(leaseNow.Add(5 * time.Minute))
	wantStats := l.Stats()
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPortBlockLease(impl.LeaseConfig{
		BasePort:            30000,
		BlockLength:         4,
		LeaseTTL:            time.Minute,
		QuarantineTTL:       time.Minute,
		MaxBlocks:           1,
		MaxMappingsPerBlock: 1,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != l.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), l.Config())
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("restored stats = %+v, want %+v", got, wantStats)
	}
	mapping, ok := restored.LookupPort("sub-a", 20002)
	if !ok || mapping.ExternalAddr != leaseAddr {
		t.Fatalf("restored mapping = %+v/%v, want the original mapping", mapping, ok)
	}
	owner, ok := restored.Owner(leaseAddr, 20002)
	if !ok || owner != "sub-a" {
		t.Fatalf("restored owner = %q/%v, want sub-a", owner, ok)
	}
	block, ok := restored.Block("sub-b")
	if !ok || block.StartPort != 20010 || block.Length != 10 {
		t.Fatalf("restored block = %+v/%v, want the original geometry", block, ok)
	}
	restored.SetNow(leaseNow.Add(20 * time.Minute))
	fresh := mustLease(t, restored, "sub-d", leaseAddr)
	if fresh.StartPort != 20020 {
		t.Fatalf("block after restored quarantine = %d, want 20020", fresh.StartPort)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	mustMap(t, l, "sub-a", 20002)
	before := l.Stats()
	if err := l.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := l.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := l.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, ok := l.LookupPort("sub-a", 20002); !ok {
		t.Fatal("the mapping disappeared after a bad restore")
	}
	if _, ok := l.Block("sub-a"); !ok {
		t.Fatal("the block disappeared after a bad restore")
	}
}

func TestConcurrentMapSamePort(t *testing.T) {
	l := newLeaseTable(8)
	mustLease(t, l, "sub-a", leaseAddr)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.MapPort("sub-a", 20005)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	var success, inUse, other int
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrPortInUse):
			inUse++
		default:
			other++
		}
	}
	if success != 1 || inUse != workers-1 || other != 0 {
		t.Fatalf("mapping results = success %d, in use %d, other %d, want one winner", success, inUse, other)
	}
	if stats := l.Stats(); stats.ActiveMappings != 1 {
		t.Fatalf("stats = %+v, want one active mapping", stats)
	}
	if _, ok := l.LookupPort("sub-a", 20005); !ok {
		t.Fatal("the winning mapping is missing")
	}
}
