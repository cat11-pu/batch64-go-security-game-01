package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Errors reported while decoding keys, checking duplicates and enforcing the
// parse budgets.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrMalformedJson    = errors.New("malformed json")
	ErrInvalidEscape    = errors.New("invalid string escape")
	ErrInvalidSurrogate = errors.New("incomplete surrogate pair")
	ErrInvalidEncoding  = errors.New("invalid utf-8 encoding")
	ErrControlCharacter = errors.New("raw control character in a string")
	ErrDuplicateKey     = errors.New("duplicate object member key")
	ErrDepthBudget      = errors.New("nesting depth budget exhausted")
	ErrKeyBudget        = errors.New("object key budget exhausted")
	ErrByteBudget       = errors.New("decoded key byte budget exhausted")
	ErrPathNotFound     = errors.New("path does not resolve to an object")
	ErrBadSnapshot      = errors.New("malformed duplicate key snapshot")
)

// JsonConfig carries the bounds on nesting depth, keys per object and decoded
// key bytes. Non-positive values mean no bound.
type JsonConfig struct {
	MaxDepth         int
	MaxKeysPerObject int
	MaxDecodedBytes  int
}

// KeyRecord is one object member key with its raw, decoded and normalized
// forms plus the byte offset where it started.
type KeyRecord struct {
	Raw        string
	Decoded    string
	Normalized string
	Offset     int
}

// ObjectInfo is one accepted object and its key table in document order.
type ObjectInfo struct {
	Path  string
	Depth int
	Keys  []KeyRecord
}

// JsonDocument is the accepted object table of one input.
type JsonDocument struct {
	Objects      []ObjectInfo
	KeyCount     int
	DecodedBytes int
	MaxDepth     int
}

// JsonKeyError reports the failing object path, byte offset and key.
type JsonKeyError struct {
	Code   error
	Path   string
	Offset int
	Key    string
}

// Error renders the key failure.
func (e *JsonKeyError) Error() string {
	return fmt.Sprintf("%v at %s offset %d key %q", e.Code, e.Path, e.Offset, e.Key)
}

// Unwrap exposes the concrete failure code.
func (e *JsonKeyError) Unwrap() error {
	return e.Code
}

// JsonStats reports parse and duplicate counters.
type JsonStats struct {
	Parsed     uint64
	Accepted   uint64
	Rejected   uint64
	Duplicates uint64
	MaxDepth   int
}

const snapshotMagic = "gsb-batch64-json-duplicate-key-guard/v1"

type snapshotEnvelope struct {
	Magic   string     `json:"magic"`
	Version int        `json:"version"`
	Config  JsonConfig `json:"config"`
	Stats   JsonStats  `json:"stats"`
}

// JsonDuplicateKeyGuard owns the key decoding rules, the per object key tables
// and the parse budgets.
type JsonDuplicateKeyGuard struct {
	cfg   JsonConfig
	mu    sync.Mutex
	stats JsonStats
}

// NewJsonDuplicateKeyGuard builds an empty guard with the given bounds.
func NewJsonDuplicateKeyGuard(cfg JsonConfig) *JsonDuplicateKeyGuard {
	return &JsonDuplicateKeyGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *JsonDuplicateKeyGuard) Config() JsonConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func (g *JsonDuplicateKeyGuard) configCopy() JsonConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Parse walks the document, decodes every member key and rejects duplicates
// inside one object.
func (g *JsonDuplicateKeyGuard) Parse(data []byte) (JsonDocument, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.Parsed++
	doc, err := parseJsonDocument(g.cfg, data)
	if err != nil {
		g.stats.Rejected++
		if errors.Is(err, ErrDuplicateKey) {
			g.stats.Duplicates++
		}
		return JsonDocument{}, err
	}
	g.stats.Accepted++
	if doc.MaxDepth > g.stats.MaxDepth {
		g.stats.MaxDepth = doc.MaxDepth
	}
	return doc, nil
}

// Validate reports whether the document is well formed and free of duplicate
// object member keys.
func (g *JsonDuplicateKeyGuard) Validate(data []byte) error {
	_, err := parseJsonDocument(g.configCopy(), data)
	return err
}

// DecodeKey decodes one raw key literal without its surrounding quotes.
func (g *JsonDuplicateKeyGuard) DecodeKey(literal string) (KeyRecord, error) {
	decoded, err := decodeKeyLiteral([]byte(literal))
	if err != nil {
		return KeyRecord{}, err
	}
	return KeyRecord{Raw: literal, Decoded: decoded, Normalized: decoded, Offset: 0}, nil
}

// CanonicalKey returns the normalized form of one raw key literal.
func (g *JsonDuplicateKeyGuard) CanonicalKey(literal string) (string, error) {
	record, err := g.DecodeKey(literal)
	if err != nil {
		return "", err
	}
	return record.Normalized, nil
}

// KeysAt returns the key table of the object addressed by path.
func (g *JsonDuplicateKeyGuard) KeysAt(data []byte, path string) ([]KeyRecord, error) {
	if err := validateKeyPath(path); err != nil {
		return nil, err
	}
	doc, err := parseJsonDocument(g.configCopy(), data)
	if err != nil {
		return nil, err
	}
	for i := range doc.Objects {
		if doc.Objects[i].Path == path {
			return doc.Objects[i].Keys, nil
		}
	}
	return nil, ErrPathNotFound
}

// Stats reports parse and duplicate counters.
func (g *JsonDuplicateKeyGuard) Stats() JsonStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// ResetStats clears all counters.
func (g *JsonDuplicateKeyGuard) ResetStats() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats = JsonStats{}
}

// Snapshot exports the bounds and the counters.
func (g *JsonDuplicateKeyGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return json.Marshal(snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: 1,
		Config:  g.cfg,
		Stats:   g.stats,
	})
}

// Restore replaces the whole guard state from a snapshot.
func (g *JsonDuplicateKeyGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != 1 {
		return ErrBadSnapshot
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = envelope.Config
	g.stats = envelope.Stats
	return nil
}

// jsonParser is a strict recursive-descent parser specialized for the key
// guard. It builds the per-object key tables and enforces every parse budget.
type jsonParser struct {
	data []byte
	cfg  JsonConfig
	pos  int
	doc  JsonDocument
}

func parseJsonDocument(cfg JsonConfig, data []byte) (JsonDocument, error) {
	parser := &jsonParser{data: data, cfg: cfg}
	if !utf8.Valid(data) {
		return JsonDocument{}, ErrInvalidEncoding
	}
	parser.skipWhitespace()
	if parser.pos >= len(data) {
		return JsonDocument{}, ErrInvalidRequest
	}
	if err := parser.parseValue("$", 0); err != nil {
		return JsonDocument{}, err
	}
	parser.skipWhitespace()
	if parser.pos != len(data) {
		return JsonDocument{}, parser.malformed("trailing content after document")
	}
	if parser.doc.Objects == nil {
		parser.doc.Objects = []ObjectInfo{}
	}
	return parser.doc, nil
}

func (p *jsonParser) malformed(message string) error {
	return fmt.Errorf("%w: %s at byte offset %d", ErrMalformedJson, message, p.pos)
}

func (p *jsonParser) skipWhitespace() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

// parseValue parses one JSON value living at path. parentDepth is the container
// depth of the enclosing container (0 for the document root); a newly entered
// container gets parentDepth+1.
func (p *jsonParser) parseValue(path string, parentDepth int) error {
	p.skipWhitespace()
	if p.pos >= len(p.data) {
		return p.malformed("unexpected end of input")
	}
	switch p.data[p.pos] {
	case '{':
		depth := parentDepth + 1
		if p.cfg.MaxDepth > 0 && depth > p.cfg.MaxDepth {
			return ErrDepthBudget
		}
		p.noteDepth(depth)
		return p.parseObject(path, depth)
	case '[':
		depth := parentDepth + 1
		if p.cfg.MaxDepth > 0 && depth > p.cfg.MaxDepth {
			return ErrDepthBudget
		}
		p.noteDepth(depth)
		return p.parseArray(path, depth)
	case '"':
		return p.parseStringValue()
	case 't':
		return p.parseLiteral("true")
	case 'f':
		return p.parseLiteral("false")
	case 'n':
		return p.parseLiteral("null")
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return p.parseNumber()
	default:
		return p.malformed(fmt.Sprintf("unexpected byte %q", p.data[p.pos]))
	}
}

func (p *jsonParser) noteDepth(depth int) {
	if depth > p.doc.MaxDepth {
		p.doc.MaxDepth = depth
	}
}

func (p *jsonParser) parseLiteral(literal string) error {
	if p.pos+len(literal) > len(p.data) || string(p.data[p.pos:p.pos+len(literal)]) != literal {
		return p.malformed(fmt.Sprintf("expected literal %q", literal))
	}
	p.pos += len(literal)
	return nil
}

func (p *jsonParser) parseNumber() error {
	i := p.pos
	if p.data[i] == '-' {
		i++
		if i >= len(p.data) {
			return p.malformed("invalid number")
		}
	}
	switch {
	case p.data[i] == '0':
		i++
	case p.data[i] >= '1' && p.data[i] <= '9':
		for i < len(p.data) && isDigit(p.data[i]) {
			i++
		}
	default:
		return p.malformed("invalid number")
	}
	if i < len(p.data) && p.data[i] == '.' {
		i++
		fractionStart := i
		for i < len(p.data) && isDigit(p.data[i]) {
			i++
		}
		if i == fractionStart {
			return p.malformed("number fraction must contain digits")
		}
	}
	if i < len(p.data) && (p.data[i] == 'e' || p.data[i] == 'E') {
		i++
		if i < len(p.data) && (p.data[i] == '+' || p.data[i] == '-') {
			i++
		}
		exponentStart := i
		for i < len(p.data) && isDigit(p.data[i]) {
			i++
		}
		if i == exponentStart {
			return p.malformed("number exponent must contain digits")
		}
	}
	p.pos = i
	return nil
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// scanQuotedString consumes a JSON string whose opening quote is at p.pos and
// returns the raw content between the quotes. Escape pairs are skipped so an
// escaped quote does not close the string. A missing closing quote is a
// structural malformed-JSON error.
func (p *jsonParser) scanQuotedString() ([]byte, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != '"' {
		return nil, p.malformed("expected a string")
	}
	contentStart := p.pos + 1
	i := contentStart
	for i < len(p.data) {
		switch p.data[i] {
		case '"':
			content := p.data[contentStart:i]
			p.pos = i + 1
			return content, nil
		case '\\':
			i += 2
		default:
			i++
		}
	}
	return nil, p.malformed("unterminated string")
}

func (p *jsonParser) parseStringValue() error {
	content, err := p.scanQuotedString()
	if err != nil {
		return err
	}
	_, err = decodeKeyLiteral(content)
	return err
}

func (p *jsonParser) parseObject(objectPath string, depth int) error {
	p.pos++ // consume the opening brace
	objectIndex := len(p.doc.Objects)
	p.doc.Objects = append(p.doc.Objects, ObjectInfo{
		Path:  objectPath,
		Depth: depth,
		Keys:  []KeyRecord{},
	})

	p.skipWhitespace()
	if p.pos >= len(p.data) {
		return p.malformed("unterminated object")
	}
	if p.data[p.pos] == '}' {
		p.pos++
		return nil
	}

	// seen maps a normalized key to the offset of its first occurrence in this
	// object only; each object gets its own map and its own key table.
	seen := make(map[string]int)
	for {
		p.skipWhitespace()
		if p.pos >= len(p.data) {
			return p.malformed("unterminated object")
		}
		if p.data[p.pos] != '"' {
			return p.malformed("object member key must be a quoted string")
		}
		keyOffset := p.pos
		record, err := p.parseKeyRecord(objectPath, keyOffset)
		if err != nil {
			return err
		}

		existingKeys := p.doc.Objects[objectIndex].Keys
		if p.cfg.MaxKeysPerObject > 0 && len(existingKeys) >= p.cfg.MaxKeysPerObject {
			return ErrKeyBudget
		}
		if _, duplicated := seen[record.Normalized]; duplicated {
			return &JsonKeyError{
				Code:   ErrDuplicateKey,
				Path:   objectPath,
				Offset: keyOffset,
				Key:    record.Normalized,
			}
		}
		if p.cfg.MaxDecodedBytes > 0 && p.doc.DecodedBytes+len(record.Decoded) > p.cfg.MaxDecodedBytes {
			return ErrByteBudget
		}

		// Decode, normalize, duplicate check and table insertion commit together
		// for this member; a failed object never exposes a partial table because
		// the whole document is discarded on error.
		seen[record.Normalized] = keyOffset
		p.doc.Objects[objectIndex].Keys = append(p.doc.Objects[objectIndex].Keys, record)
		p.doc.KeyCount++
		p.doc.DecodedBytes += len(record.Decoded)

		p.skipWhitespace()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return p.malformed("expected ':' after object key")
		}
		p.pos++
		p.skipWhitespace()
		if p.pos >= len(p.data) {
			return p.malformed("missing object member value")
		}
		memberPath := objectPath + "." + record.Decoded
		if err := p.parseValue(memberPath, depth); err != nil {
			return err
		}

		p.skipWhitespace()
		if p.pos >= len(p.data) {
			return p.malformed("unterminated object")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return nil
		default:
			return p.malformed("expected ',' or '}' after object member")
		}
	}
}

func (p *jsonParser) parseKeyRecord(objectPath string, keyOffset int) (KeyRecord, error) {
	rawContent, err := p.scanQuotedString()
	if err != nil {
		return KeyRecord{}, err
	}
	decoded, err := decodeKeyLiteral(rawContent)
	if err != nil {
		return KeyRecord{}, &JsonKeyError{
			Code:   err,
			Path:   objectPath,
			Offset: keyOffset,
			Key:    string(rawContent),
		}
	}
	return KeyRecord{
		Raw:        string(rawContent),
		Decoded:    decoded,
		Normalized: decoded,
		Offset:     keyOffset,
	}, nil
}

func (p *jsonParser) parseArray(arrayPath string, depth int) error {
	p.pos++ // consume the opening bracket
	elementIndex := 0

	p.skipWhitespace()
	if p.pos >= len(p.data) {
		return p.malformed("unterminated array")
	}
	if p.data[p.pos] == ']' {
		p.pos++
		return nil
	}

	for {
		p.skipWhitespace()
		if p.pos >= len(p.data) {
			return p.malformed("unterminated array")
		}
		elementPath := fmt.Sprintf("%s[%d]", arrayPath, elementIndex)
		if err := p.parseValue(elementPath, depth); err != nil {
			return err
		}
		elementIndex++

		p.skipWhitespace()
		if p.pos >= len(p.data) {
			return p.malformed("unterminated array")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return nil
		default:
			return p.malformed("expected ',' or ']' after array element")
		}
	}
}

// decodeKeyLiteral decodes the content of one JSON key string without its
// surrounding quotes. Supported escapes are \" \\ \/ \b \f \n \r \t and
// \uXXXX; a high surrogate must be immediately followed by a low surrogate
// and the pair is assembled into a single rune. The returned string is the
// canonical normalized key used for duplicate detection.
func decodeKeyLiteral(raw []byte) (string, error) {
	if !utf8.Valid(raw) {
		return "", ErrInvalidEncoding
	}
	decoded := make([]byte, 0, len(raw))

	for i := 0; i < len(raw); {
		current := raw[i]
		if current != '\\' {
			if current < 0x20 || current == 0x7f {
				return "", ErrControlCharacter
			}
			if current < 0x80 {
				decoded = append(decoded, current)
				i++
				continue
			}
			r, size := utf8.DecodeRune(raw[i:])
			if r == utf8.RuneError && size == 1 {
				return "", ErrInvalidEncoding
			}
			if unicode.IsControl(r) {
				return "", ErrControlCharacter
			}
			decoded = appendRune(decoded, r)
			i += size
			continue
		}

		if i+1 >= len(raw) {
			return "", ErrInvalidEscape
		}
		switch raw[i+1] {
		case '"':
			decoded = append(decoded, '"')
			i += 2
		case '\\':
			decoded = append(decoded, '\\')
			i += 2
		case '/':
			decoded = append(decoded, '/')
			i += 2
		case 'b':
			decoded = append(decoded, '\b')
			i += 2
		case 'f':
			decoded = append(decoded, '\f')
			i += 2
		case 'n':
			decoded = append(decoded, '\n')
			i += 2
		case 'r':
			decoded = append(decoded, '\r')
			i += 2
		case 't':
			decoded = append(decoded, '\t')
			i += 2
		case 'u':
			codepoint, next, ok := readHex4(raw, i+2)
			if !ok {
				return "", ErrInvalidEscape
			}
			i = next
			switch {
			case isHighSurrogate(codepoint):
				low, after, paired := readFollowingLowSurrogate(raw, i)
				if !paired {
					return "", ErrInvalidSurrogate
				}
				i = after
				combined := 0x10000 + (codepoint-0xd800)<<10 + (low - 0xdc00)
				decoded = appendRune(decoded, rune(combined))
			case isLowSurrogate(codepoint):
				return "", ErrInvalidSurrogate
			default:
				decoded = appendRune(decoded, rune(codepoint))
			}
		default:
			return "", ErrInvalidEscape
		}
	}
	return string(decoded), nil
}

func appendRune(dst []byte, r rune) []byte {
	var buffer [4]byte
	size := utf8.EncodeRune(buffer[:], r)
	return append(dst, buffer[:size]...)
}

// readHex4 reads exactly four hexadecimal digits starting at offset and
// returns the decoded value together with the offset just past the digits.
func readHex4(raw []byte, offset int) (int, int, bool) {
	if offset < 0 || offset+4 > len(raw) {
		return 0, offset, false
	}
	value := 0
	for k := 0; k < 4; k++ {
		digit, ok := hexDigitValue(raw[offset+k])
		if !ok {
			return 0, offset, false
		}
		value = value<<4 | digit
	}
	return value, offset + 4, true
}

func hexDigitValue(b byte) (int, bool) {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0'), true
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10, true
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10, true
	default:
		return 0, false
	}
}

func isHighSurrogate(codepoint int) bool {
	return codepoint >= 0xd800 && codepoint <= 0xdbff
}

func isLowSurrogate(codepoint int) bool {
	return codepoint >= 0xdc00 && codepoint <= 0xdfff
}

// readFollowingLowSurrogate expects the immediately following bytes to be an
// escape of the form \uXXXX encoding a low surrogate.
func readFollowingLowSurrogate(raw []byte, offset int) (int, int, bool) {
	if offset+2 > len(raw) || raw[offset] != '\\' || raw[offset+1] != 'u' {
		return 0, offset, false
	}
	low, after, ok := readHex4(raw, offset+2)
	if !ok || !isLowSurrogate(low) {
		return 0, after, false
	}
	return low, after, true
}

// validateKeyPath checks the KeysAt path grammar: "$" is the root object,
// ".name" selects an object member and "[index]" selects an array element;
// segments may be chained.
func validateKeyPath(path string) error {
	if path == "" || path[0] != '$' {
		return ErrInvalidRequest
	}
	i := 1
	for i < len(path) {
		switch path[i] {
		case '.':
			i++
			nameStart := i
			for i < len(path) && path[i] != '.' && path[i] != '[' && path[i] != ']' {
				i++
			}
			if i == nameStart {
				return ErrInvalidRequest
			}
		case '[':
			contentStart := i + 1
			closeBracket := -1
			for j := contentStart; j < len(path); j++ {
				if path[j] == ']' {
					closeBracket = j
					break
				}
			}
			if closeBracket < 0 {
				return ErrInvalidRequest
			}
			content := path[contentStart:closeBracket]
			if content == "" {
				return ErrInvalidRequest
			}
			for j := 0; j < len(content); j++ {
				if !isDigit(content[j]) {
					return ErrInvalidRequest
				}
			}
			if _, err := strconv.Atoi(content); err != nil {
				return ErrInvalidRequest
			}
			i = closeBracket + 1
		default:
			return ErrInvalidRequest
		}
	}
	return nil
}
