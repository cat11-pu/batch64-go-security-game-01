package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while framing messages on stream connections.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrConnExists       = errors.New("stream connection already exists")
	ErrConnNotFound     = errors.New("stream connection not found")
	ErrConnClosed       = errors.New("stream connection closed")
	ErrMessageTooSmall  = errors.New("declared message length below minimum")
	ErrMessageTooLarge  = errors.New("declared message length above maximum")
	ErrMalformedMessage = errors.New("malformed message body")
	ErrResponseMismatch = errors.New("response does not match an outstanding request")
	ErrBufferBudget     = errors.New("stream buffer budget exceeded")
	ErrLimitExceeded    = errors.New("outstanding request limit exceeded")
	ErrBadSnapshot      = errors.New("malformed stream snapshot")
)

// FrameConfig carries message size, outstanding request and buffer limits.
type FrameConfig struct {
	MinMessageBytes    int
	MaxMessageBytes    int
	MaxMessagesPerConn int
	MaxBufferedBytes   int
}

// ConnState is the read state of one stream connection.
type ConnState int

const (
	ConnIdle ConnState = iota
	ConnReadingLength
	ConnReadingMessage
	ConnClosed
)

// Expectation is one outstanding request registered on a connection.
type Expectation struct {
	ID           uint16
	QuestionName string
	QuestionType uint16
}

// Frame is one complete message delivered from a stream connection.
type Frame struct {
	ConnID       string
	Seq          int
	ID           uint16
	QuestionName string
	QuestionType uint16
	Length       int
	Body         []byte
}

// FrameStats reports connection, delivery and buffering counters.
type FrameStats struct {
	Conns         int
	Open          int
	Delivered     int
	Discarded     int
	BufferedBytes int
	Closed        int
}

// DnsStreamFrameGuard owns per-connection read state, length prefix buffering
// and response validation.
type DnsStreamFrameGuard struct {
	cfg FrameConfig
}

// NewDnsStreamFrameGuard builds an empty guard with the given limits.
func NewDnsStreamFrameGuard(cfg FrameConfig) *DnsStreamFrameGuard {
	return &DnsStreamFrameGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *DnsStreamFrameGuard) Config() FrameConfig {
	return g.cfg
}

// OpenConn registers one stream connection.
func (g *DnsStreamFrameGuard) OpenConn(connID string) error {
	return errNotImplemented
}

// ExpectResponse registers one outstanding response expectation.
func (g *DnsStreamFrameGuard) ExpectResponse(connID string, id uint16, questionName string, questionType uint16) error {
	return errNotImplemented
}

// Feed appends bytes to one connection and returns every complete frame.
func (g *DnsStreamFrameGuard) Feed(connID string, chunk []byte) ([]Frame, error) {
	return nil, errNotImplemented
}

// State reports the read state of one connection.
func (g *DnsStreamFrameGuard) State(connID string) (ConnState, error) {
	return ConnIdle, errNotImplemented
}

// PendingBytes reports the bytes buffered for one connection.
func (g *DnsStreamFrameGuard) PendingBytes(connID string) (int, error) {
	return 0, errNotImplemented
}

// BufferTotal reports the bytes buffered across every connection.
func (g *DnsStreamFrameGuard) BufferTotal() int {
	return 0
}

// CloseConn closes one connection and releases its buffered bytes.
func (g *DnsStreamFrameGuard) CloseConn(connID string) error {
	return errNotImplemented
}

// Stats reports connection, delivery and buffering counters.
func (g *DnsStreamFrameGuard) Stats() FrameStats {
	return FrameStats{}
}

// Snapshot exports the connection, buffer and expectation state.
func (g *DnsStreamFrameGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the connection state from a snapshot.
func (g *DnsStreamFrameGuard) Restore(data []byte) error {
	return errNotImplemented
}
