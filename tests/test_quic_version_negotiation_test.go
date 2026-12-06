package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-net-02"
)

func newNegotiator(t *testing.T, cfg impl.VersionConfig) *impl.QuicVersionNegotiation {
	t.Helper()
	v, err := impl.NewQuicVersionNegotiation(cfg)
	if err != nil {
		t.Fatalf("NewQuicVersionNegotiation(%+v) = %v, want nil", cfg, err)
	}
	if v == nil {
		t.Fatal("NewQuicVersionNegotiation returned nil")
	}
	return v
}

func mustNegotiate(t *testing.T, v *impl.QuicVersionNegotiation, connID string, offered []uint32) impl.VersionDecision {
	t.Helper()
	decision, err := v.Negotiate(connID, offered)
	if err != nil {
		t.Fatalf("Negotiate(%q, %v) = %v, want nil", connID, offered, err)
	}
	return decision
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name string
		cfg  impl.VersionConfig
	}{
		{name: "empty", cfg: impl.VersionConfig{}},
		{name: "duplicate supported", cfg: impl.VersionConfig{Supported: []uint32{1, 1}}},
		{name: "zero supported", cfg: impl.VersionConfig{Supported: []uint32{0}}},
		{name: "zero reserved", cfg: impl.VersionConfig{Supported: []uint32{1}, Reserved: []uint32{0}}},
		{name: "overlap", cfg: impl.VersionConfig{Supported: []uint32{1}, Reserved: []uint32{1}}},
		{name: "duplicate reserved", cfg: impl.VersionConfig{Supported: []uint32{1}, Reserved: []uint32{9, 9}}},
	}
	for _, tc := range cases {
		if _, err := impl.NewQuicVersionNegotiation(tc.cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s config error = %v, want ErrInvalidConfig", tc.name, err)
		}
	}
}

func TestConfigCopiesSlices(t *testing.T) {
	supported := []uint32{2, 1}
	reserved := []uint32{9}
	v := newNegotiator(t, impl.VersionConfig{Supported: supported, Reserved: reserved})
	supported[0] = 7
	reserved[0] = 8
	want := impl.VersionConfig{Supported: []uint32{2, 1}, Reserved: []uint32{9}}
	if got := v.Config(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Config = %+v, want %+v", got, want)
	}
	cfg := v.Config()
	cfg.Supported[0] = 5
	if got := v.Config().Supported[0]; got != 2 {
		t.Fatalf("mutating Config changed supported version to %d", got)
	}
	list := v.SupportedVersions()
	if len(list) != 2 || list[0] != 2 || list[1] != 1 {
		t.Fatalf("SupportedVersions = %v, want [2 1]", list)
	}
	list[0] = 99
	if got := v.SupportedVersions()[0]; got != 2 {
		t.Fatalf("mutating SupportedVersions changed internal order to %d", got)
	}
}

func TestPreferencesAndReservedSet(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{3, 1, 2}, Reserved: []uint32{9, 10}})
	if got := v.SupportedVersions(); !reflect.DeepEqual(got, []uint32{3, 1, 2}) {
		t.Fatalf("SupportedVersions = %v, want [3 1 2]", got)
	}
	if got := v.ReservedVersions(); !reflect.DeepEqual(got, []uint32{9, 10}) {
		t.Fatalf("ReservedVersions = %v, want [9 10]", got)
	}
	if !v.IsReserved(9) || !v.IsReserved(10) {
		t.Fatal("IsReserved missed a configured reserved version")
	}
	if v.IsReserved(3) {
		t.Fatal("IsReserved reported a supported version as reserved")
	}
	if v.IsReserved(77) {
		t.Fatal("IsReserved reported an unknown version as reserved")
	}
}

func TestNegotiateValidatesRequest(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{1, 2}})
	if _, err := v.Negotiate("", []uint32{1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.Negotiate("   ", []uint32{1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("space connection error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.Negotiate("conn-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty offer error = %v, want ErrInvalidRequest", err)
	}
	if version, ok := v.Selected("conn-1"); ok || version != 0 {
		t.Fatalf("Selected = %d/%v, want no binding", version, ok)
	}
}

func TestNegotiatePicksServerPreference(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{3, 1, 2}})
	decision := mustNegotiate(t, v, "conn-1", []uint32{2, 3})
	if !decision.Negotiated {
		t.Fatal("Negotiate did not report a negotiated version")
	}
	if decision.Version != 3 {
		t.Fatalf("selected version = %d, want 3", decision.Version)
	}
	if len(decision.ReplyVersions) != 0 {
		t.Fatalf("reply versions = %v, want none", decision.ReplyVersions)
	}
	version, ok := v.Selected("conn-1")
	if !ok || version != 3 {
		t.Fatalf("Selected = %d/%v, want 3/true", version, ok)
	}
	stats := v.Stats()
	if stats.Connections != 1 || stats.Negotiations != 1 {
		t.Fatalf("stats = %+v, want one connection and one negotiation", stats)
	}
}

func TestNegotiateEmptyIntersectionReturnsReply(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{3, 1, 2}, Reserved: []uint32{9}})
	decision := mustNegotiate(t, v, "conn-1", []uint32{9, 77})
	if decision.Negotiated {
		t.Fatalf("decision = %+v, want no negotiated version", decision)
	}
	if decision.Version != 0 {
		t.Fatalf("selected version = %d, want 0", decision.Version)
	}
	if got := decision.ReplyVersions; !reflect.DeepEqual(got, []uint32{3, 1, 2}) {
		t.Fatalf("reply versions = %v, want the supported list", got)
	}
	if _, ok := v.Selected("conn-1"); ok {
		t.Fatal("failed negotiation created a binding")
	}
	if stats := v.Stats(); stats.Rejected != 1 || stats.Connections != 0 {
		t.Fatalf("stats = %+v, want one rejected and no connection", stats)
	}
	decision = mustNegotiate(t, v, "conn-1", []uint32{1})
	if !decision.Negotiated || decision.Version != 1 {
		t.Fatalf("second negotiation = %+v, want version 1", decision)
	}
}

func TestNegotiateRejectsSecondBinding(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{3, 1}})
	if decision := mustNegotiate(t, v, "conn-1", []uint32{1}); decision.Version != 1 {
		t.Fatalf("first version = %d, want 1", decision.Version)
	}
	if _, err := v.Negotiate("conn-1", []uint32{3}); !errors.Is(err, impl.ErrConnectionBound) {
		t.Fatalf("rebinding error = %v, want ErrConnectionBound", err)
	}
	if version, ok := v.Selected("conn-1"); !ok || version != 1 {
		t.Fatalf("Selected = %d/%v, want the original version 1", version, ok)
	}
	if _, err := v.Negotiate("", []uint32{1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
}

func TestSelectedReflectsBindings(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{1, 2}})
	if _, ok := v.Selected("conn-x"); ok {
		t.Fatal("unknown connection reported a binding")
	}
	mustNegotiate(t, v, "conn-x", []uint32{2})
	if version, ok := v.Selected("conn-x"); !ok || version != 2 {
		t.Fatalf("Selected = %d/%v, want 2/true", version, ok)
	}
	if _, ok := v.Selected("conn-y"); ok {
		t.Fatal("second connection reported a binding")
	}
}

func TestAcceptPacketRequiresBinding(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{1}})
	if err := v.AcceptPacket("conn-1", 1, impl.PacketApplication); !errors.Is(err, impl.ErrNoBinding) {
		t.Fatalf("unbound packet error = %v, want ErrNoBinding", err)
	}
	if err := v.AcceptApplication("conn-1", 1); !errors.Is(err, impl.ErrNoBinding) {
		t.Fatalf("unbound application error = %v, want ErrNoBinding", err)
	}
	if stats := v.Stats(); stats.Accepted != 0 {
		t.Fatalf("accepted = %d, want 0", stats.Accepted)
	}
}

func TestAcceptPacketVersionMismatch(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{1, 2}})
	mustNegotiate(t, v, "conn-1", []uint32{1})
	if err := v.AcceptPacket("conn-1", 2, impl.PacketApplication); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("mismatched packet error = %v, want ErrVersionMismatch", err)
	}
	if stats := v.Stats(); stats.Accepted != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no accepted packet and one rejected packet", stats)
	}
}

func TestAcceptApplicationCountsAccepted(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{2}})
	mustNegotiate(t, v, "conn-1", []uint32{2})
	if err := v.AcceptApplication("conn-1", 2); err != nil {
		t.Fatalf("AcceptApplication = %v, want nil", err)
	}
	if err := v.AcceptPacket("conn-1", 2, impl.PacketHandshake); err != nil {
		t.Fatalf("handshake packet error = %v, want nil", err)
	}
	if stats := v.Stats(); stats.Accepted != 2 {
		t.Fatalf("accepted = %d, want 2", stats.Accepted)
	}
}

func TestAcceptPacketRejectsUnknownKindAndReserved(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{1}, Reserved: []uint32{9}})
	mustNegotiate(t, v, "conn-1", []uint32{1})
	if err := v.AcceptPacket("conn-1", 1, impl.PacketUnknown); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidRequest", err)
	}
	if err := v.AcceptPacket("conn-1", 9, impl.PacketApplication); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("reserved application error = %v, want ErrVersionMismatch", err)
	}
	if stats := v.Stats(); stats.Accepted != 0 {
		t.Fatalf("accepted = %d, want 0", stats.Accepted)
	}
}

func TestConcurrentNegotiationBindsOnce(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{1, 2, 3}})
	const workers = 16
	type result struct {
		decision impl.VersionDecision
		err      error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			decision, err := v.Negotiate("conn-1", []uint32{uint32(n%3 + 1)})
			results <- result{decision: decision, err: err}
		}(i)
	}
	wg.Wait()
	close(results)

	success := 0
	for res := range results {
		if res.err == nil {
			success++
			if !res.decision.Negotiated || res.decision.Version == 0 {
				t.Fatalf("successful decision = %+v, want a negotiated version", res.decision)
			}
			continue
		}
		if !errors.Is(res.err, impl.ErrConnectionBound) {
			t.Fatalf("losing negotiation error = %v, want ErrConnectionBound", res.err)
		}
	}
	if success != 1 {
		t.Fatalf("successful negotiations = %d, want 1", success)
	}
	stats := v.Stats()
	if stats.Connections != 1 || stats.Negotiations != 1 {
		t.Fatalf("stats = %+v, want one connection and one negotiation", stats)
	}
}

func TestSnapshotRestorePreservesBindings(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{2, 1}, Reserved: []uint32{9}})
	mustNegotiate(t, v, "conn-a", []uint32{1, 3})
	mustNegotiate(t, v, "conn-b", []uint32{2})
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot = %v, want nil", err)
	}
	restored := newNegotiator(t, impl.VersionConfig{Supported: []uint32{5}})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore = %v, want nil", err)
	}
	if got, want := restored.Config(), v.Config(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored config = %+v, want %+v", got, want)
	}
	if version, ok := restored.Selected("conn-a"); !ok || version != 1 {
		t.Fatalf("conn-a = %d/%v, want 1/true", version, ok)
	}
	if version, ok := restored.Selected("conn-b"); !ok || version != 2 {
		t.Fatalf("conn-b = %d/%v, want 2/true", version, ok)
	}
	if _, ok := restored.Selected("conn-c"); ok {
		t.Fatal("restored table invented a binding")
	}
	if restored.Stats() != v.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), v.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	v := newNegotiator(t, impl.VersionConfig{Supported: []uint32{1}})
	mustNegotiate(t, v, "conn-1", []uint32{1})
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if version, ok := v.Selected("conn-1"); !ok || version != 1 {
		t.Fatalf("selection after bad restore = %d/%v, want 1/true", version, ok)
	}
	if err := v.AcceptPacket("conn-1", 1, impl.PacketApplication); err != nil {
		t.Fatalf("packet after bad restore = %v, want nil", err)
	}
}
