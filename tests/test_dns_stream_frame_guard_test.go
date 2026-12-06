package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-net-14"
)

func frameConfig() impl.FrameConfig {
	return impl.FrameConfig{
		MinMessageBytes:    7,
		MaxMessageBytes:    64,
		MaxMessagesPerConn: 2,
		MaxBufferedBytes:   512,
	}
}

func wireFrame(id uint16, question string, questionType uint16, payload []byte) []byte {
	return rawFrame(id, 1, byte(len(question)), []byte(question), questionType, payload)
}

func rawFrame(id uint16, qdcount uint16, nameLen byte, question []byte, questionType uint16, payload []byte) []byte {
	body := make([]byte, 0, 7+len(question)+len(payload))
	body = append(body, byte(id>>8), byte(id))
	body = append(body, byte(qdcount>>8), byte(qdcount))
	body = append(body, nameLen)
	body = append(body, question...)
	body = append(body, byte(questionType>>8), byte(questionType))
	body = append(body, payload...)
	out := make([]byte, 2, 2+len(body))
	out[0] = byte(len(body) >> 8)
	out[1] = byte(len(body))
	return append(out, body...)
}

func openConn(t *testing.T, g *impl.DnsStreamFrameGuard, connID string) {
	t.Helper()
	if err := g.OpenConn(connID); err != nil {
		t.Fatalf("OpenConn(%q) failed: %v", connID, err)
	}
}

func expectResponse(t *testing.T, g *impl.DnsStreamFrameGuard, connID string, id uint16, name string, qtype uint16) {
	t.Helper()
	if err := g.ExpectResponse(connID, id, name, qtype); err != nil {
		t.Fatalf("ExpectResponse(%q, %d) failed: %v", connID, id, err)
	}
}

func TestOpenConnValidation(t *testing.T) {
	g := impl.NewDnsStreamFrameGuard(frameConfig())
	if err := g.OpenConn(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	openConn(t, g, "c1")
	if err := g.OpenConn("c1"); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnExists", err)
	}
	if _, err := g.State("missing"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown state error = %v, want ErrConnNotFound", err)
	}
	if _, err := g.PendingBytes("missing"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown pending error = %v, want ErrConnNotFound", err)
	}
	if err := g.CloseConn("missing"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown close error = %v, want ErrConnNotFound", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnIdle {
		t.Fatalf("initial state = %v/%v, want idle", state, err)
	}
	if err := g.CloseConn("c1"); err != nil {
		t.Fatalf("CloseConn failed: %v", err)
	}
	if err := g.CloseConn("c1"); err != nil {
		t.Fatalf("repeated CloseConn failed: %v", err)
	}
	if _, err := g.Feed("c1", []byte("x")); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("feed on closed connection error = %v, want ErrConnClosed", err)
	}
}

func TestExpectResponseValidationAndLimit(t *testing.T) {
	g := impl.NewDnsStreamFrameGuard(frameConfig())
	openConn(t, g, "c1")
	if err := g.ExpectResponse("c1", 1, " ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank question error = %v, want ErrInvalidRequest", err)
	}
	expectResponse(t, g, "c1", 1, "www.example", 1)
	if err := g.ExpectResponse("c1", 1, "other.example", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate expectation error = %v, want ErrInvalidRequest", err)
	}
	expectResponse(t, g, "c1", 2, "mail.example", 15)
	if err := g.ExpectResponse("c1", 3, "third.example", 1); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("third expectation error = %v, want ErrLimitExceeded", err)
	}
	frames, err := g.Feed("c1", wireFrame(1, "www.example", 1, nil))
	if err != nil {
		t.Fatalf("Feed failed: %v", err)
	}
	if len(frames) != 1 || frames[0].ID != 1 {
		t.Fatalf("frames = %+v, want the first expectation delivered", frames)
	}
	if err := g.ExpectResponse("c1", 3, "third.example", 1); err != nil {
		t.Fatalf("expectation after delivery failed: %v", err)
	}
}

func TestFeedSingleCompleteMessage(t *testing.T) {
	cfg := frameConfig()
	cfg.MaxMessageBytes = 128
	size := 5
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 7, "www.example", 1)
	wire := wireFrame(7, "www.example", 1, []byte{1, 2, 3, 4, 5})
	frames, err := g.Feed("c1", wire)
	if err != nil {
		t.Fatalf("Feed failed: %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frames = %d, want 1", len(frames))
	}
	frame := frames[0]
	if frame.ConnID != "c1" || frame.Seq != 1 || frame.ID != 7 || frame.QuestionName != "www.example" || frame.QuestionType != 1 {
		t.Fatalf("frame = %+v, want connection c1 sequence 1 id 7 www.example type 1", frame)
	}
	if frame.Length != 7+len("www.example")+size {
		t.Fatalf("frame length = %d, want %d", frame.Length, 7+len("www.example")+size)
	}
	if len(frame.Body) != frame.Length {
		t.Fatalf("body length = %d, want %d", len(frame.Body), frame.Length)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnIdle {
		t.Fatalf("state after delivery = %v/%v, want idle", state, err)
	}
	if pending, err := g.PendingBytes("c1"); err != nil || pending != 0 {
		t.Fatalf("pending after delivery = %d/%v, want 0", pending, err)
	}
	if total := g.BufferTotal(); total != 0 {
		t.Fatalf("buffer total = %d, want 0", total)
	}
	if stats := g.Stats(); stats.Delivered != 1 || stats.Conns != 1 || stats.Open != 1 {
		t.Fatalf("stats = %+v, want one connection and one delivery", stats)
	}
}

func TestFeedPartialPrefixAndBody(t *testing.T) {
	cfg := frameConfig()
	cfg.MaxMessageBytes = 128
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 9, "service.example", 1)
	wire := wireFrame(9, "service.example", 1, []byte{9, 9, 9})
	if frames, err := g.Feed("c1", wire[:1]); err != nil || len(frames) != 0 {
		t.Fatalf("first byte feed = %+v/%v, want no frames", frames, err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnReadingLength {
		t.Fatalf("state after one prefix byte = %v/%v, want reading length", state, err)
	}
	if pending, err := g.PendingBytes("c1"); err != nil || pending != 1 {
		t.Fatalf("pending after one prefix byte = %d/%v, want 1", pending, err)
	}
	if frames, err := g.Feed("c1", wire[1:6]); err != nil || len(frames) != 0 {
		t.Fatalf("body fragment feed = %+v/%v, want no frames", frames, err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnReadingMessage {
		t.Fatalf("state after prefix and fragment = %v/%v, want reading message", state, err)
	}
	if pending, err := g.PendingBytes("c1"); err != nil || pending != 6 {
		t.Fatalf("pending after fragment = %d/%v, want 6", pending, err)
	}
	frames, err := g.Feed("c1", wire[6:])
	if err != nil {
		t.Fatalf("final fragment feed failed: %v", err)
	}
	if len(frames) != 1 || frames[0].Seq != 1 {
		t.Fatalf("frames = %+v, want one sequence 1 frame", frames)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnIdle {
		t.Fatalf("state after delivery = %v/%v, want idle", state, err)
	}
}

func TestFeedTwoMessagesInOneChunk(t *testing.T) {
	cfg := frameConfig()
	cfg.MaxMessageBytes = 128
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 11, "one.example", 1)
	expectResponse(t, g, "c1", 12, "two.example", 28)
	chunk := append(wireFrame(11, "one.example", 1, []byte{1}), wireFrame(12, "two.example", 28, []byte{2})...)
	frames, err := g.Feed("c1", chunk)
	if err != nil {
		t.Fatalf("Feed failed: %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("frames = %d, want 2", len(frames))
	}
	if frames[0].ID != 11 || frames[0].Seq != 1 || frames[1].ID != 12 || frames[1].Seq != 2 {
		t.Fatalf("frames = %+v, want ids 11 and 12 with sequences 1 and 2", frames)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnIdle {
		t.Fatalf("state after two messages = %v/%v, want idle", state, err)
	}
	if stats := g.Stats(); stats.Delivered != 2 {
		t.Fatalf("delivered = %d, want 2", stats.Delivered)
	}
}

func TestFeedMalformedQuestionCount(t *testing.T) {
	g := impl.NewDnsStreamFrameGuard(frameConfig())
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 3, "a.example", 1)
	if _, err := g.Feed("c1", rawFrame(3, 2, 9, []byte("a.example"), 1, nil)); !errors.Is(err, impl.ErrMalformedMessage) {
		t.Fatalf("bad question count error = %v, want ErrMalformedMessage", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state after malformed message = %v/%v, want closed", state, err)
	}
	if total := g.BufferTotal(); total != 0 {
		t.Fatalf("buffer total after malformed message = %d, want 0", total)
	}
}

func TestFeedDeclaredLengthAboveMaximum(t *testing.T) {
	cfg := frameConfig()
	cfg.MaxMessageBytes = 64
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	if _, err := g.Feed("c1", []byte{0, 65}); !errors.Is(err, impl.ErrMessageTooLarge) {
		t.Fatalf("oversized length error = %v, want ErrMessageTooLarge", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state after oversized length = %v/%v, want closed", state, err)
	}
	if total := g.BufferTotal(); total != 0 {
		t.Fatalf("buffer total after oversized length = %d, want 0", total)
	}
	if stats := g.Stats(); stats.BufferedBytes != 0 || stats.Delivered != 0 {
		t.Fatalf("stats after oversized length = %+v, want no buffer and no delivery", stats)
	}
}

func TestFeedInconsistentQuestionLength(t *testing.T) {
	g := impl.NewDnsStreamFrameGuard(frameConfig())
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 4, "abc", 1)
	body := []byte{0, 4, 0, 1, 200, 'a', 'b', 'c', 0, 1}
	wire := []byte{0, byte(len(body))}
	wire = append(wire, body...)
	if _, err := g.Feed("c1", wire); !errors.Is(err, impl.ErrMalformedMessage) {
		t.Fatalf("inconsistent question length error = %v, want ErrMalformedMessage", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state after inconsistent question = %v/%v, want closed", state, err)
	}
}

func TestFeedUnknownResponseID(t *testing.T) {
	g := impl.NewDnsStreamFrameGuard(frameConfig())
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 7, "www.example", 1)
	if _, err := g.Feed("c1", wireFrame(8, "www.example", 1, nil)); !errors.Is(err, impl.ErrResponseMismatch) {
		t.Fatalf("unknown identifier error = %v, want ErrResponseMismatch", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state after unknown identifier = %v/%v, want closed", state, err)
	}
	if stats := g.Stats(); stats.Delivered != 0 || stats.Discarded != 1 {
		t.Fatalf("stats after unknown identifier = %+v, want one discarded message", stats)
	}
}

func TestFeedQuestionMismatch(t *testing.T) {
	g := impl.NewDnsStreamFrameGuard(frameConfig())
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 7, "www.example", 1)
	if _, err := g.Feed("c1", wireFrame(7, "mail.example", 1, nil)); !errors.Is(err, impl.ErrResponseMismatch) {
		t.Fatalf("mismatched question name error = %v, want ErrResponseMismatch", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state after question mismatch = %v/%v, want closed", state, err)
	}
	if stats := g.Stats(); stats.Discarded != 1 {
		t.Fatalf("discarded = %d, want 1", stats.Discarded)
	}
}

func TestFeedWithoutOutstandingRequest(t *testing.T) {
	g := impl.NewDnsStreamFrameGuard(frameConfig())
	openConn(t, g, "c1")
	if _, err := g.Feed("c1", wireFrame(1, "www.example", 1, nil)); !errors.Is(err, impl.ErrResponseMismatch) {
		t.Fatalf("unexpected response error = %v, want ErrResponseMismatch", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state after unexpected response = %v/%v, want closed", state, err)
	}
}

func TestBufferBudgetAcrossConnections(t *testing.T) {
	cfg := impl.FrameConfig{
		MinMessageBytes:    7,
		MaxMessageBytes:    90,
		MaxMessagesPerConn: 2,
		MaxBufferedBytes:   100,
	}
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	openConn(t, g, "c2")
	expectResponse(t, g, "c1", 1, "a", 1)
	payload := make([]byte, 82)
	wire := wireFrame(1, "a", 1, payload)
	if len(wire) != 92 {
		t.Fatalf("test frame length = %d, want 92", len(wire))
	}
	if frames, err := g.Feed("c1", wire[:60]); err != nil || len(frames) != 0 {
		t.Fatalf("first connection fragment = %+v/%v, want buffered", frames, err)
	}
	if _, err := g.Feed("c2", wire[:60]); !errors.Is(err, impl.ErrBufferBudget) {
		t.Fatalf("budget error = %v, want ErrBufferBudget", err)
	}
	if state, err := g.State("c2"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state of over budget connection = %v/%v, want closed", state, err)
	}
	if total := g.BufferTotal(); total != 60 {
		t.Fatalf("buffer total = %d, want only the first connection's 60 bytes", total)
	}
	frames, err := g.Feed("c1", wire[60:])
	if err != nil {
		t.Fatalf("completing the first connection failed: %v", err)
	}
	if len(frames) != 1 || frames[0].ID != 1 {
		t.Fatalf("frames = %+v, want the first connection's message", frames)
	}
	if total := g.BufferTotal(); total != 0 {
		t.Fatalf("buffer total after delivery = %d, want 0", total)
	}
}

func TestCloseConnDiscardsPartialMessage(t *testing.T) {
	cfg := frameConfig()
	cfg.MaxMessageBytes = 128
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 5, "www.example", 1)
	wire := wireFrame(5, "www.example", 1, []byte{1, 2, 3})
	if _, err := g.Feed("c1", wire[:10]); err != nil {
		t.Fatalf("partial feed failed: %v", err)
	}
	if err := g.CloseConn("c1"); err != nil {
		t.Fatalf("CloseConn failed: %v", err)
	}
	if err := g.CloseConn("c1"); err != nil {
		t.Fatalf("repeated CloseConn failed: %v", err)
	}
	if state, err := g.State("c1"); err != nil || state != impl.ConnClosed {
		t.Fatalf("state after close = %v/%v, want closed", state, err)
	}
	if pending, err := g.PendingBytes("c1"); err != nil || pending != 0 {
		t.Fatalf("pending after close = %d/%v, want 0", pending, err)
	}
	if total := g.BufferTotal(); total != 0 {
		t.Fatalf("buffer total after close = %d, want 0", total)
	}
	if _, err := g.Feed("c1", wire[10:]); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("feed after close error = %v, want ErrConnClosed", err)
	}
}

func TestStatsCounters(t *testing.T) {
	cfg := frameConfig()
	cfg.MaxMessageBytes = 128
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	openConn(t, g, "c2")
	expectResponse(t, g, "c1", 21, "one.example", 1)
	expectResponse(t, g, "c2", 22, "two.example", 1)
	if _, err := g.Feed("c1", wireFrame(21, "one.example", 1, nil)); err != nil {
		t.Fatalf("delivery feed failed: %v", err)
	}
	if _, err := g.Feed("c2", wireFrame(23, "two.example", 1, nil)); !errors.Is(err, impl.ErrResponseMismatch) {
		t.Fatalf("mismatch feed error = %v, want ErrResponseMismatch", err)
	}
	stats := g.Stats()
	if stats.Conns != 2 || stats.Open != 1 || stats.Delivered != 1 {
		t.Fatalf("stats = %+v, want two connections, one open and one delivery", stats)
	}
	if stats.Discarded != 1 || stats.Closed != 1 || stats.BufferedBytes != 0 {
		t.Fatalf("stats counters = %+v, want one discard, one closed and no buffer", stats)
	}
}

func TestSnapshotRestoreContinuesPartialMessage(t *testing.T) {
	cfg := frameConfig()
	cfg.MaxMessageBytes = 128
	g := impl.NewDnsStreamFrameGuard(cfg)
	openConn(t, g, "c1")
	expectResponse(t, g, "c1", 31, "www.example", 1)
	wire := wireFrame(31, "www.example", 1, []byte{3, 1, 4})
	if _, err := g.Feed("c1", wire[:6]); err != nil {
		t.Fatalf("partial feed failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDnsStreamFrameGuard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if pending, err := restored.PendingBytes("c1"); err != nil || pending != 6 {
		t.Fatalf("restored pending = %d/%v, want 6", pending, err)
	}
	if state, err := restored.State("c1"); err != nil || state != impl.ConnReadingMessage {
		t.Fatalf("restored state = %v/%v, want reading message", state, err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if pending, err := restored.PendingBytes("c1"); err != nil || pending != 6 {
		t.Fatalf("pending after malformed restore = %d/%v, want 6", pending, err)
	}
	frames, err := restored.Feed("c1", wire[6:])
	if err != nil {
		t.Fatalf("completing after restore failed: %v", err)
	}
	if len(frames) != 1 || frames[0].ID != 31 || frames[0].Seq != 1 {
		t.Fatalf("frames = %+v, want sequence 1 id 31", frames)
	}
}
