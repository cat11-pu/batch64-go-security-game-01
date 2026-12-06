package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-net-12"
)

func binderConfig() impl.BinderConfig {
	return impl.BinderConfig{
		MaxEndpoints:              4,
		MaxReservationsPerControl: 2,
		MaxTransferBytes:          1024,
		ExpireSteps:               5,
		BasePort:                  50000,
	}
}

func openControl(t *testing.T, b *impl.FtpDataChannelBinder, controlID, peerHost string) {
	t.Helper()
	if err := b.OpenControl(controlID, peerHost); err != nil {
		t.Fatalf("OpenControl(%q, %q) failed: %v", controlID, peerHost, err)
	}
}

func authControl(t *testing.T, b *impl.FtpDataChannelBinder, controlID, peerHost string) {
	t.Helper()
	openControl(t, b, controlID, peerHost)
	if err := b.Authenticate(controlID); err != nil {
		t.Fatalf("Authenticate(%q) failed: %v", controlID, err)
	}
}

func reserve(t *testing.T, b *impl.FtpDataChannelBinder, controlID string) impl.Reservation {
	t.Helper()
	reservation, err := b.PassiveReserve(controlID)
	if err != nil {
		t.Fatalf("PassiveReserve(%q) failed: %v", controlID, err)
	}
	return reservation
}

func TestOpenControlValidationAndConfig(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	if cfg := b.Config(); cfg.MaxEndpoints != 4 || cfg.MaxReservationsPerControl != 2 ||
		cfg.MaxTransferBytes != 1024 || cfg.ExpireSteps != 5 || cfg.BasePort != 50000 {
		t.Fatalf("Config = %+v, want the constructed limits", cfg)
	}
	if err := b.OpenControl("", "192.0.2.1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank control error = %v, want ErrInvalidRequest", err)
	}
	if err := b.OpenControl("c1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRequest", err)
	}
	openControl(t, b, "c1", "192.0.2.1")
	if err := b.OpenControl("c1", "192.0.2.1"); !errors.Is(err, impl.ErrControlExists) {
		t.Fatalf("duplicate control error = %v, want ErrControlExists", err)
	}
	if err := b.Authenticate("ghost"); !errors.Is(err, impl.ErrControlNotFound) {
		t.Fatalf("unknown authenticate error = %v, want ErrControlNotFound", err)
	}
	if step := b.Step(); step != 0 {
		t.Fatalf("initial step = %d, want 0", step)
	}
}

func TestPassiveReserveRequiresAuthentication(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	openControl(t, b, "c1", "192.0.2.1")
	if _, err := b.PassiveReserve("c1"); !errors.Is(err, impl.ErrNotAuthenticated) {
		t.Fatalf("unauthenticated reserve error = %v, want ErrNotAuthenticated", err)
	}
	if _, err := b.ActiveTarget("c1", "192.0.2.1", 50001); !errors.Is(err, impl.ErrNotAuthenticated) {
		t.Fatalf("unauthenticated active target error = %v, want ErrNotAuthenticated", err)
	}
	if err := b.Authenticate("c1"); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	reservation := reserve(t, b, "c1")
	if reservation.ControlID != "c1" || reservation.PeerHost != "192.0.2.1" {
		t.Fatalf("reservation = %+v, want control c1 bound to 192.0.2.1", reservation)
	}
	if reservation.Generation != 1 || !reservation.Active || reservation.Used {
		t.Fatalf("reservation state = %+v, want active unused generation 1", reservation)
	}
	if reservation.Local.Port < 50000 || reservation.Local.Port >= 50004 || reservation.Local.Host == "" {
		t.Fatalf("reservation endpoint = %+v, want a port from the configured pool", reservation.Local)
	}
	if reservation.ExpiresAtStep != 5 {
		t.Fatalf("expires at = %d, want 5", reservation.ExpiresAtStep)
	}
}

func TestReservationEndpointsAreUniqueAndReleased(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	first := reserve(t, b, "c1")
	second := reserve(t, b, "c1")
	if first.Local.Port == second.Local.Port {
		t.Fatalf("two reservations share port %d", first.Local.Port)
	}
	if _, err := b.FinishTransfer("c1", first.ID); err != nil {
		t.Fatalf("FinishTransfer failed: %v", err)
	}
	third := reserve(t, b, "c1")
	if third.Local.Port != first.Local.Port {
		t.Fatalf("released port = %d, want the freed port %d", third.Local.Port, first.Local.Port)
	}
	if third.Local.Port == second.Local.Port {
		t.Fatalf("reused reservation collided with active port %d", second.Local.Port)
	}
}

func TestReservationGenerationAndOldIdentifierInvalidation(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	first := reserve(t, b, "c1")
	if first.Generation != 1 {
		t.Fatalf("first generation = %d, want 1", first.Generation)
	}
	if _, err := b.FinishTransfer("c1", first.ID); err != nil {
		t.Fatalf("FinishTransfer failed: %v", err)
	}
	second := reserve(t, b, "c1")
	if second.Generation != 2 {
		t.Fatalf("second generation = %d, want 2", second.Generation)
	}
	if _, ok := b.Lookup(first.ID); ok {
		t.Fatalf("released reservation %q is still visible", first.ID)
	}
	_, err := b.AcceptData(impl.DataConn{
		ReservationID: first.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41000,
		Bytes:         16,
	})
	if !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("old reservation error = %v, want ErrReservationNotFound", err)
	}
}

func TestPerControlReservationLimit(t *testing.T) {
	cfg := binderConfig()
	cfg.MaxReservationsPerControl = 1
	b := impl.NewFtpDataChannelBinder(cfg)
	authControl(t, b, "c1", "192.0.2.1")
	reserve(t, b, "c1")
	if _, err := b.PassiveReserve("c1"); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("second reservation error = %v, want ErrReservationLimit", err)
	}
	if stats := b.Stats(); stats.ActiveReservations != 1 {
		t.Fatalf("active reservations = %d, want 1", stats.ActiveReservations)
	}
	first, err := b.PassiveReserve("c1")
	if err == nil {
		t.Fatalf("reservation limit was not enforced, got %+v", first)
	}
}

func TestEndpointPoolExhaustionAndRelease(t *testing.T) {
	cfg := binderConfig()
	cfg.MaxEndpoints = 1
	cfg.MaxReservationsPerControl = 4
	b := impl.NewFtpDataChannelBinder(cfg)
	authControl(t, b, "c1", "192.0.2.1")
	authControl(t, b, "c2", "192.0.2.2")
	first := reserve(t, b, "c1")
	if _, err := b.PassiveReserve("c2"); !errors.Is(err, impl.ErrPoolExhausted) {
		t.Fatalf("exhausted pool error = %v, want ErrPoolExhausted", err)
	}
	if _, err := b.FinishTransfer("c1", first.ID); err != nil {
		t.Fatalf("FinishTransfer failed: %v", err)
	}
	second := reserve(t, b, "c2")
	if second.ControlID != "c2" || second.Local.Port != first.Local.Port {
		t.Fatalf("released endpoint = %+v, want control c2 on port %d", second, first.Local.Port)
	}
}

func TestAcceptDataPeerMismatchKeepsReservation(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	reservation := reserve(t, b, "c1")
	_, err := b.AcceptData(impl.DataConn{
		ReservationID: reservation.ID,
		SourceHost:    "198.51.100.7",
		SourcePort:    41000,
		Bytes:         32,
	})
	if !errors.Is(err, impl.ErrPeerMismatch) {
		t.Fatalf("mismatched peer error = %v, want ErrPeerMismatch", err)
	}
	held, ok := b.Lookup(reservation.ID)
	if !ok || !held.Active || held.Used {
		t.Fatalf("reservation after mismatch = %+v/%v, want active and unused", held, ok)
	}
	accepted, err := b.AcceptData(impl.DataConn{
		ReservationID: reservation.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41001,
		Bytes:         32,
	})
	if err != nil {
		t.Fatalf("AcceptData from the bound peer failed: %v", err)
	}
	if !accepted.Used {
		t.Fatalf("accepted reservation = %+v, want used", accepted)
	}
}

func TestSecondDataConnectionRejected(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	reservation := reserve(t, b, "c1")
	conn := impl.DataConn{
		ReservationID: reservation.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41000,
		Bytes:         64,
	}
	if _, err := b.AcceptData(conn); err != nil {
		t.Fatalf("first AcceptData failed: %v", err)
	}
	if _, err := b.AcceptData(conn); !errors.Is(err, impl.ErrReservationUsed) {
		t.Fatalf("second AcceptData error = %v, want ErrReservationUsed", err)
	}
	held, ok := b.Lookup(reservation.ID)
	if !ok || !held.Used {
		t.Fatalf("reservation after second connection = %+v/%v, want used and visible", held, ok)
	}
	if _, err := b.FinishTransfer("c1", reservation.ID); err != nil {
		t.Fatalf("FinishTransfer after rejected second connection failed: %v", err)
	}
}

func TestAcceptDataTransferByteLimit(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	reservation := reserve(t, b, "c1")
	over := impl.DataConn{
		ReservationID: reservation.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41000,
		Bytes:         1025,
	}
	if _, err := b.AcceptData(over); !errors.Is(err, impl.ErrTransferLimit) {
		t.Fatalf("oversized transfer error = %v, want ErrTransferLimit", err)
	}
	negative := over
	negative.Bytes = -1
	if _, err := b.AcceptData(negative); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative transfer error = %v, want ErrInvalidRequest", err)
	}
	held, ok := b.Lookup(reservation.ID)
	if !ok || held.Used {
		t.Fatalf("reservation after byte rejections = %+v/%v, want unused", held, ok)
	}
	okConn := over
	okConn.Bytes = 1024
	if _, err := b.AcceptData(okConn); err != nil {
		t.Fatalf("AcceptData at the byte limit failed: %v", err)
	}
}

func TestFinishTransferReleasesEndpoint(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	reservation := reserve(t, b, "c1")
	if _, err := b.AcceptData(impl.DataConn{
		ReservationID: reservation.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41000,
		Bytes:         128,
	}); err != nil {
		t.Fatalf("AcceptData failed: %v", err)
	}
	info, err := b.FinishTransfer("c1", reservation.ID)
	if err != nil {
		t.Fatalf("FinishTransfer failed: %v", err)
	}
	if info.ReservationID != reservation.ID || info.ControlID != "c1" || info.Bytes != 128 || info.FinishedStep != 0 {
		t.Fatalf("transfer info = %+v, want reservation, control, 128 bytes at step 0", info)
	}
	if _, ok := b.Lookup(reservation.ID); ok {
		t.Fatalf("finished reservation %q is still visible", reservation.ID)
	}
	if _, err := b.FinishTransfer("c1", reservation.ID); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("second finish error = %v, want ErrReservationNotFound", err)
	}
	if stats := b.Stats(); stats.Transfers != 1 || stats.ActiveReservations != 0 {
		t.Fatalf("stats after finish = %+v, want one transfer and no active reservation", stats)
	}
}

func TestExpiryReleasesEndpointOnAccess(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	first := reserve(t, b, "c1")
	if step := b.Advance(4); step != 4 {
		t.Fatalf("step after advance = %d, want 4", step)
	}
	if _, err := b.AcceptData(impl.DataConn{
		ReservationID: first.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41000,
		Bytes:         16,
	}); err != nil {
		t.Fatalf("AcceptData before expiry failed: %v", err)
	}
	if _, err := b.FinishTransfer("c1", first.ID); err != nil {
		t.Fatalf("FinishTransfer failed: %v", err)
	}
	second := reserve(t, b, "c1")
	if step := b.Advance(5); step != 9 {
		t.Fatalf("step = %d, want 9", step)
	}
	_, err := b.AcceptData(impl.DataConn{
		ReservationID: second.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41002,
		Bytes:         16,
	})
	if !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("expired reservation error = %v, want ErrReservationNotFound", err)
	}
	if _, ok := b.Lookup(second.ID); ok {
		t.Fatalf("expired reservation %q is still visible", second.ID)
	}
	third := reserve(t, b, "c1")
	if third.Local.Port != second.Local.Port {
		t.Fatalf("expired endpoint port = %d, want %d to be reusable", third.Local.Port, second.Local.Port)
	}
}

func TestActiveTargetBindsToPeer(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	if _, err := b.ActiveTarget("c1", "198.51.100.9", 50001); !errors.Is(err, impl.ErrPeerMismatch) {
		t.Fatalf("foreign target error = %v, want ErrPeerMismatch", err)
	}
	if _, err := b.ActiveTarget("c1", "192.0.2.1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.ActiveTarget("c1", "192.0.2.1", 70000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of range port error = %v, want ErrInvalidRequest", err)
	}
	target, err := b.ActiveTarget("c1", "192.0.2.1", 50001)
	if err != nil {
		t.Fatalf("ActiveTarget failed: %v", err)
	}
	if target.Host != "192.0.2.1" || target.Port != 50001 {
		t.Fatalf("active target = %+v, want 192.0.2.1:50001", target)
	}
	if stats := b.Stats(); stats.ActiveReservations != 0 {
		t.Fatalf("active reservation count = %d, want 0", stats.ActiveReservations)
	}
}

func TestCloseControlReleasesReservations(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	first := reserve(t, b, "c1")
	second := reserve(t, b, "c1")
	if err := b.CloseControl("c1"); err != nil {
		t.Fatalf("CloseControl failed: %v", err)
	}
	if _, ok := b.Lookup(first.ID); ok {
		t.Fatalf("reservation %q survived control close", first.ID)
	}
	if _, ok := b.Lookup(second.ID); ok {
		t.Fatalf("reservation %q survived control close", second.ID)
	}
	if err := b.CloseControl("c1"); err != nil {
		t.Fatalf("repeated CloseControl failed: %v", err)
	}
	stats := b.Stats()
	if stats.Controls != 0 || stats.Authenticated != 0 || stats.ActiveReservations != 0 || stats.FreeEndpoints != 4 {
		t.Fatalf("stats after close = %+v, want no controls and four free endpoints", stats)
	}
}

func TestStatsCounters(t *testing.T) {
	b := impl.NewFtpDataChannelBinder(binderConfig())
	authControl(t, b, "c1", "192.0.2.1")
	openControl(t, b, "c2", "192.0.2.2")
	first := reserve(t, b, "c1")
	if _, err := b.AcceptData(impl.DataConn{
		ReservationID: first.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41000,
		Bytes:         64,
	}); err != nil {
		t.Fatalf("AcceptData failed: %v", err)
	}
	if _, err := b.FinishTransfer("c1", first.ID); err != nil {
		t.Fatalf("FinishTransfer failed: %v", err)
	}
	second := reserve(t, b, "c1")
	if _, err := b.AcceptData(impl.DataConn{
		ReservationID: second.ID,
		SourceHost:    "203.0.113.5",
		SourcePort:    41001,
		Bytes:         16,
	}); !errors.Is(err, impl.ErrPeerMismatch) {
		t.Fatalf("mismatched peer error = %v, want ErrPeerMismatch", err)
	}
	stats := b.Stats()
	if stats.Controls != 2 || stats.Authenticated != 1 || stats.ActiveReservations != 1 {
		t.Fatalf("stats controls = %+v, want two controls, one authenticated, one active reservation", stats)
	}
	if stats.FreeEndpoints != 3 || stats.Transfers != 1 || stats.Rejected != 1 {
		t.Fatalf("stats counters = %+v, want three free endpoints, one transfer and one rejection", stats)
	}
}

func TestSnapshotRestorePreservesReservations(t *testing.T) {
	cfg := binderConfig()
	b := impl.NewFtpDataChannelBinder(cfg)
	authControl(t, b, "c1", "192.0.2.1")
	b.Advance(1)
	reservation := reserve(t, b, "c1")
	b.Advance(2)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewFtpDataChannelBinder(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if step := restored.Step(); step != 3 {
		t.Fatalf("restored step = %d, want 3", step)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if step := restored.Step(); step != 3 {
		t.Fatalf("step after malformed restore = %d, want 3", step)
	}
	held, ok := restored.Lookup(reservation.ID)
	if !ok || held.Generation != 1 || held.ExpiresAtStep != 6 || !held.Active {
		t.Fatalf("restored reservation = %+v/%v, want generation 1 expiring at step 6", held, ok)
	}
	if _, err := restored.AcceptData(impl.DataConn{
		ReservationID: reservation.ID,
		SourceHost:    "192.0.2.1",
		SourcePort:    41000,
		Bytes:         256,
	}); err != nil {
		t.Fatalf("AcceptData after restore failed: %v", err)
	}
	if _, err := restored.FinishTransfer("c1", reservation.ID); err != nil {
		t.Fatalf("FinishTransfer after restore failed: %v", err)
	}
	next := reserve(t, restored, "c1")
	if next.Generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", next.Generation)
	}
}
