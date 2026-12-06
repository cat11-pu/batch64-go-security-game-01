package task

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	protocolFixedBodyBytes = 7
	lengthPrefixBytes      = 2
	snapshotMagic          = "dns-stream-frame-guard-v1"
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

type streamConn struct {
	id           string
	state        ConnState
	buffer       []byte
	declared     int
	expectations map[uint16]Expectation
	seq          int
}

// DnsStreamFrameGuard owns per-connection read state, length prefix buffering
// and response validation.
type DnsStreamFrameGuard struct {
	mu sync.Mutex

	cfg       FrameConfig
	conns     map[string]*streamConn
	buffered  int
	open      int
	delivered int
	discarded int
	closed    int
}

// NewDnsStreamFrameGuard builds an empty guard with the given limits.
func NewDnsStreamFrameGuard(cfg FrameConfig) *DnsStreamFrameGuard {
	return &DnsStreamFrameGuard{
		cfg:   cfg,
		conns: make(map[string]*streamConn),
	}
}

// Config returns the limits the guard was built with.
func (g *DnsStreamFrameGuard) Config() FrameConfig {
	return g.cfg
}

// OpenConn registers one stream connection.
func (g *DnsStreamFrameGuard) OpenConn(connID string) error {
	if strings.TrimSpace(connID) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.conns[connID]; ok {
		return ErrConnExists
	}
	g.conns[connID] = &streamConn{
		id:           connID,
		state:        ConnIdle,
		expectations: make(map[uint16]Expectation),
	}
	g.open++
	return nil
}

// ExpectResponse registers one outstanding response expectation.
func (g *DnsStreamFrameGuard) ExpectResponse(connID string, id uint16, questionName string, questionType uint16) error {
	if strings.TrimSpace(questionName) == "" {
		return ErrInvalidRequest
	}
	questionName = normalizeQuestionName(questionName)
	if questionName == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	c, err := g.lookupLocked(connID)
	if err != nil {
		return err
	}
	if c.state == ConnClosed {
		return ErrConnClosed
	}
	if _, ok := c.expectations[id]; ok {
		return ErrInvalidRequest
	}
	if len(c.expectations) >= g.maxMessagesPerConn() {
		return ErrLimitExceeded
	}
	c.expectations[id] = Expectation{
		ID:           id,
		QuestionName: questionName,
		QuestionType: questionType,
	}
	return nil
}

// Feed appends bytes to one connection and returns every complete frame.
func (g *DnsStreamFrameGuard) Feed(connID string, chunk []byte) ([]Frame, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	c, err := g.lookupLocked(connID)
	if err != nil {
		return nil, err
	}
	if c.state == ConnClosed {
		return nil, ErrConnClosed
	}

	frames := make([]Frame, 0)
	for len(chunk) > 0 {
		switch c.state {
		case ConnIdle, ConnReadingLength:
			need := lengthPrefixBytes - len(c.buffer)
			take := minInt(need, len(chunk))
			if err := g.appendLocked(c, chunk[:take]); err != nil {
				return frames, err
			}
			chunk = chunk[take:]
			if len(c.buffer) < lengthPrefixBytes {
				c.state = ConnReadingLength
				continue
			}
			if err := g.finishLengthLocked(c); err != nil {
				return frames, err
			}

		case ConnReadingMessage:
			bodyHave := len(c.buffer) - lengthPrefixBytes
			need := c.declared - bodyHave
			take := minInt(need, len(chunk))
			if err := g.appendLocked(c, chunk[:take]); err != nil {
				return frames, err
			}
			chunk = chunk[take:]
			if len(c.buffer) < lengthPrefixBytes+c.declared {
				continue
			}
			frame, err := g.finishMessageLocked(c)
			if err != nil {
				return frames, err
			}
			frames = append(frames, frame)

		default:
			return frames, ErrConnClosed
		}
	}

	return frames, nil
}

// State reports the read state of one connection.
func (g *DnsStreamFrameGuard) State(connID string) (ConnState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	c, err := g.lookupLocked(connID)
	if err != nil {
		return ConnIdle, err
	}
	return c.state, nil
}

// PendingBytes reports the bytes buffered for one connection.
func (g *DnsStreamFrameGuard) PendingBytes(connID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	c, err := g.lookupLocked(connID)
	if err != nil {
		return 0, err
	}
	if c.state == ConnClosed {
		return 0, nil
	}
	return len(c.buffer), nil
}

// BufferTotal reports the bytes buffered across every connection.
func (g *DnsStreamFrameGuard) BufferTotal() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.buffered
}

// CloseConn closes one connection and releases its buffered bytes.
func (g *DnsStreamFrameGuard) CloseConn(connID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	c, err := g.lookupLocked(connID)
	if err != nil {
		return err
	}
	g.closeConnLocked(c)
	return nil
}

// Stats reports connection, delivery and buffering counters.
func (g *DnsStreamFrameGuard) Stats() FrameStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	return FrameStats{
		Conns:         len(g.conns),
		Open:          g.open,
		Delivered:     g.delivered,
		Discarded:     g.discarded,
		BufferedBytes: g.buffered,
		Closed:        g.closed,
	}
}

type snapshotDoc struct {
	Magic     string            `json:"magic"`
	Version   int               `json:"version"`
	Delivered int               `json:"delivered"`
	Discarded int               `json:"discarded"`
	Closed    int               `json:"closed"`
	Conns     []snapshotConnDoc `json:"conns"`
}

type snapshotConnDoc struct {
	ID           string        `json:"id"`
	State        ConnState     `json:"state"`
	Declared     int           `json:"declared"`
	Buffer       []byte        `json:"buffer,omitempty"`
	Expectations []Expectation `json:"expectations,omitempty"`
	Seq          int           `json:"seq"`
}

// Snapshot exports the connection, buffer and expectation state.
func (g *DnsStreamFrameGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.conns))
	for id := range g.conns {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	doc := snapshotDoc{
		Magic:     snapshotMagic,
		Version:   1,
		Delivered: g.delivered,
		Discarded: g.discarded,
		Closed:    g.closed,
		Conns:     make([]snapshotConnDoc, 0, len(ids)),
	}
	for _, id := range ids {
		c := g.conns[id]
		expectations := make([]Expectation, 0, len(c.expectations))
		for _, exp := range c.expectations {
			expectations = append(expectations, exp)
		}
		sort.Slice(expectations, func(i, j int) bool {
			return expectations[i].ID < expectations[j].ID
		})

		var buffer []byte
		if len(c.buffer) > 0 {
			buffer = append([]byte(nil), c.buffer...)
		}
		doc.Conns = append(doc.Conns, snapshotConnDoc{
			ID:           c.id,
			State:        c.state,
			Declared:     c.declared,
			Buffer:       buffer,
			Expectations: expectations,
			Seq:          c.seq,
		})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the connection state from a snapshot.
func (g *DnsStreamFrameGuard) Restore(data []byte) error {
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != 1 {
		return ErrBadSnapshot
	}
	if doc.Delivered < 0 || doc.Discarded < 0 || doc.Closed < 0 {
		return ErrBadSnapshot
	}

	restored := make(map[string]*streamConn, len(doc.Conns))
	buffered := 0
	open := 0
	closed := 0
	delivered := 0

	for _, sc := range doc.Conns {
		if strings.TrimSpace(sc.ID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := restored[sc.ID]; exists {
			return ErrBadSnapshot
		}
		if sc.Seq < 0 {
			return ErrBadSnapshot
		}

		expectations := make(map[uint16]Expectation, len(sc.Expectations))
		for _, exp := range sc.Expectations {
			if normalizeQuestionName(exp.QuestionName) != exp.QuestionName || exp.QuestionName == "" {
				return ErrBadSnapshot
			}
			if _, exists := expectations[exp.ID]; exists {
				return ErrBadSnapshot
			}
			expectations[exp.ID] = exp
		}

		switch sc.State {
		case ConnClosed:
			if len(sc.Buffer) != 0 || sc.Declared != 0 || len(expectations) != 0 {
				return ErrBadSnapshot
			}
			closed++
		case ConnIdle:
			if len(sc.Buffer) != 0 || sc.Declared != 0 {
				return ErrBadSnapshot
			}
			if len(expectations) > g.maxMessagesPerConn() {
				return ErrBadSnapshot
			}
			open++
		case ConnReadingLength:
			if len(sc.Buffer) < 1 || len(sc.Buffer) >= lengthPrefixBytes || sc.Declared != 0 {
				return ErrBadSnapshot
			}
			if len(expectations) > g.maxMessagesPerConn() {
				return ErrBadSnapshot
			}
			open++
		case ConnReadingMessage:
			if len(sc.Buffer) < lengthPrefixBytes || sc.Declared < g.minMessageBytes() || sc.Declared > g.maxMessageBytes() {
				return ErrBadSnapshot
			}
			if len(sc.Buffer) > lengthPrefixBytes+sc.Declared {
				return ErrBadSnapshot
			}
			if len(sc.Buffer) == lengthPrefixBytes+sc.Declared {
				return ErrBadSnapshot
			}
			if len(expectations) > g.maxMessagesPerConn() {
				return ErrBadSnapshot
			}
			open++
		default:
			return ErrBadSnapshot
		}

		buffered += len(sc.Buffer)
		if buffered > g.maxBufferedBytes() {
			return ErrBadSnapshot
		}
		delivered += sc.Seq

		var buffer []byte
		if len(sc.Buffer) > 0 {
			buffer = append([]byte(nil), sc.Buffer...)
		}
		restored[sc.ID] = &streamConn{
			id:           sc.ID,
			state:        sc.State,
			buffer:       buffer,
			declared:     sc.Declared,
			expectations: expectations,
			seq:          sc.Seq,
		}
	}

	if closed != doc.Closed || delivered != doc.Delivered {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.conns = restored
	g.buffered = buffered
	g.open = open
	g.delivered = doc.Delivered
	g.discarded = doc.Discarded
	g.closed = doc.Closed
	return nil
}

func (g *DnsStreamFrameGuard) lookupLocked(connID string) (*streamConn, error) {
	c, ok := g.conns[connID]
	if !ok {
		return nil, ErrConnNotFound
	}
	return c, nil
}

func (g *DnsStreamFrameGuard) appendLocked(c *streamConn, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	limit := g.maxBufferedBytes()
	if g.buffered > limit || len(data) > limit-g.buffered {
		g.closeConnLocked(c)
		return ErrBufferBudget
	}
	c.buffer = append(c.buffer, data...)
	g.buffered += len(data)
	return nil
}

func (g *DnsStreamFrameGuard) finishLengthLocked(c *streamConn) error {
	declared := int(binary.BigEndian.Uint16(c.buffer[:lengthPrefixBytes]))
	if declared < g.minMessageBytes() {
		g.closeConnLocked(c)
		return ErrMessageTooSmall
	}
	if declared > g.maxMessageBytes() {
		g.closeConnLocked(c)
		return ErrMessageTooLarge
	}
	c.declared = declared
	c.state = ConnReadingMessage
	return nil
}

func (g *DnsStreamFrameGuard) finishMessageLocked(c *streamConn) (Frame, error) {
	body := c.buffer[lengthPrefixBytes : lengthPrefixBytes+c.declared]
	if err := validateQuestionSection(body); err != nil {
		g.discarded++
		g.closeConnLocked(c)
		return Frame{}, err
	}

	id := binary.BigEndian.Uint16(body[0:2])
	nameLen := int(body[4])
	questionName := normalizeQuestionName(string(body[5 : 5+nameLen]))
	questionType := binary.BigEndian.Uint16(body[5+nameLen : 5+nameLen+2])

	exp, ok := c.expectations[id]
	if !ok || exp.QuestionName != questionName || exp.QuestionType != questionType {
		g.discarded++
		g.closeConnLocked(c)
		return Frame{}, ErrResponseMismatch
	}

	delete(c.expectations, id)
	frame := Frame{
		ConnID:       c.id,
		Seq:          c.seq + 1,
		ID:           id,
		QuestionName: questionName,
		QuestionType: questionType,
		Length:       c.declared,
		Body:         append([]byte(nil), body...),
	}
	c.seq++

	g.buffered -= len(c.buffer)
	if g.buffered < 0 {
		g.buffered = 0
	}
	c.buffer = nil
	c.declared = 0
	c.state = ConnIdle
	g.delivered++
	return frame, nil
}

func validateQuestionSection(body []byte) error {
	if len(body) < protocolFixedBodyBytes {
		return ErrMalformedMessage
	}
	if binary.BigEndian.Uint16(body[2:4]) != 1 {
		return ErrMalformedMessage
	}
	nameLen := int(body[4])
	if 5+nameLen+2 > len(body) {
		return ErrMalformedMessage
	}
	return nil
}

func (g *DnsStreamFrameGuard) closeConnLocked(c *streamConn) {
	if c.state == ConnClosed {
		return
	}
	g.buffered -= len(c.buffer)
	if g.buffered < 0 {
		g.buffered = 0
	}
	c.buffer = nil
	c.declared = 0
	c.state = ConnClosed
	c.expectations = nil
	if g.open > 0 {
		g.open--
	}
	g.closed++
}

func (g *DnsStreamFrameGuard) minMessageBytes() int {
	if g.cfg.MinMessageBytes > protocolFixedBodyBytes {
		return g.cfg.MinMessageBytes
	}
	return protocolFixedBodyBytes
}

func (g *DnsStreamFrameGuard) maxMessageBytes() int {
	if g.cfg.MaxMessageBytes < 0 {
		return 0
	}
	return g.cfg.MaxMessageBytes
}

func (g *DnsStreamFrameGuard) maxMessagesPerConn() int {
	if g.cfg.MaxMessagesPerConn < 0 {
		return 0
	}
	return g.cfg.MaxMessagesPerConn
}

func (g *DnsStreamFrameGuard) maxBufferedBytes() int {
	if g.cfg.MaxBufferedBytes < 0 {
		return 0
	}
	return g.cfg.MaxBufferedBytes
}

func normalizeQuestionName(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, "."))
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
