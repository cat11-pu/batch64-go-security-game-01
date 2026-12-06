package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// Errors reported while validating values, assembling filters and replaying
// the assembled filter.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrAttributeNotAllowed = errors.New("attribute not allowed")
	ErrOptionNotAllowed    = errors.New("attribute option not allowed")
	ErrInvalidValue        = errors.New("invalid value encoding")
	ErrValueTooLong        = errors.New("value length exceeded")
	ErrFilterTooLong       = errors.New("filter length exceeded")
	ErrDepthExceeded       = errors.New("filter nesting depth exceeded")
	ErrAttributeBudget     = errors.New("attribute budget exhausted")
	ErrInvalidFilter       = errors.New("malformed filter")
	ErrBadSnapshot         = errors.New("malformed filter snapshot")
)

// Filter kind names used by FilterPredicate.Kind.
const (
	FilterAnd     = "and"
	FilterOr      = "or"
	FilterNot     = "not"
	FilterEqual   = "eq"
	FilterPresent = "present"
)

const (
	snapshotMagic   = "gsb-ldap-filter-escape-guard-v1\n"
	snapshotVersion = 1
)

// FilterConfig carries the budgets applied while assembling and parsing a
// filter.
type FilterConfig struct {
	MaxFilterLength int
	MaxDepth        int
	MaxAttributes   int
	MaxValueLength  int
}

// FilterPredicate is one node of a directory query filter. Attribute may carry
// options separated by semicolons. Children are used by and, or and not.
type FilterPredicate struct {
	Kind      string
	Attribute string
	Value     string
	Children  []FilterPredicate
}

// FilterStats reports the registered attribute and option counts plus the
// assembly outcomes.
type FilterStats struct {
	Attributes int
	Options    int
	Built      int
	Rejected   int
}

// LdapFilterEscapeGuard owns the attribute descriptor allow list, the option
// allow list and the filter assembly budgets.
type LdapFilterEscapeGuard struct {
	cfg        FilterConfig
	attributes map[string]bool
	options    map[string]bool
	stats      FilterStats
	mu         sync.RWMutex
}

// NewLdapFilterEscapeGuard builds an empty guard with the given budgets.
func NewLdapFilterEscapeGuard(cfg FilterConfig) *LdapFilterEscapeGuard {
	return &LdapFilterEscapeGuard{
		cfg:        cfg,
		attributes: make(map[string]bool),
		options:    make(map[string]bool),
	}
}

// Config returns the budgets the guard was built with.
func (g *LdapFilterEscapeGuard) Config() FilterConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// AllowAttribute registers one attribute base name.
func (g *LdapFilterEscapeGuard) AllowAttribute(name string) error {
	if strings.TrimSpace(name) == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.attributes == nil {
		g.attributes = make(map[string]bool)
	}
	g.attributes[name] = true
	g.stats.Attributes = len(g.attributes)
	return nil
}

// AllowOption registers one attribute option name.
func (g *LdapFilterEscapeGuard) AllowOption(option string) error {
	if strings.TrimSpace(option) == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.options == nil {
		g.options = make(map[string]bool)
	}
	g.options[option] = true
	g.stats.Options = len(g.options)
	return nil
}

// ValidateValue checks the raw value encoding before any escaping happens.
func (g *LdapFilterEscapeGuard) ValidateValue(value string) error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return validateRawValue(value, g.cfg.MaxValueLength)
}

// EscapeValue encodes the special characters of one raw value.
func (g *LdapFilterEscapeGuard) EscapeValue(value string) (string, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	var b strings.Builder
	if err := writeEscapedValue(&b, value, g.cfg.MaxValueLength); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Build escapes every fragment, assembles the filter and re-parses the result
// before returning it.
func (g *LdapFilterEscapeGuard) Build(predicate FilterPredicate) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	attrCount := 0
	if err := g.checkPredicate(predicate, 1, &attrCount); err != nil {
		g.stats.Rejected++
		return "", err
	}

	var b strings.Builder
	if err := g.writePredicate(&b, predicate, 1); err != nil {
		g.stats.Rejected++
		return "", err
	}
	filter := b.String()
	if exceeds(len(filter), g.cfg.MaxFilterLength) {
		g.stats.Rejected++
		return "", ErrFilterTooLong
	}

	parsed, err := g.parseFilter(filter, g.cfg)
	if err != nil {
		g.stats.Rejected++
		return "", err
	}
	if !predicatesEqual(parsed, predicate) {
		g.stats.Rejected++
		return "", ErrInvalidFilter
	}

	g.stats.Built++
	return filter, nil
}

// Parse turns one filter string back into a predicate tree.
func (g *LdapFilterEscapeGuard) Parse(filter string) (FilterPredicate, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.parseFilter(filter, g.cfg)
}

// Validate parses one filter string and checks every attribute descriptor
// against the allow lists.
func (g *LdapFilterEscapeGuard) Validate(filter string) error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	predicate, err := g.parseFilter(filter, g.cfg)
	if err != nil {
		return err
	}
	return g.checkPredicateDescriptors(predicate)
}

// Stats reports registered names and assembly outcomes.
func (g *LdapFilterEscapeGuard) Stats() FilterStats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	stats := g.stats
	stats.Attributes = len(g.attributes)
	stats.Options = len(g.options)
	return stats
}

// Snapshot exports the configuration, allow lists and counters.
func (g *LdapFilterEscapeGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	payload := snapshotPayload{
		Version: snapshotVersion,
		Config:  g.cfg,
		Stats:   g.stats,
	}
	payload.Stats.Attributes = len(g.attributes)
	payload.Stats.Options = len(g.options)
	payload.Attributes = make([]string, 0, len(g.attributes))
	for name := range g.attributes {
		payload.Attributes = append(payload.Attributes, name)
	}
	payload.Options = make([]string, 0, len(g.options))
	for name := range g.options {
		payload.Options = append(payload.Options, name)
	}
	g.mu.RUnlock()

	sort.Strings(payload.Attributes)
	sort.Strings(payload.Options)
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(body)
	out := make([]byte, 0, len(snapshotMagic)+hex.EncodedLen(len(digest))+1+len(body))
	out = append(out, snapshotMagic...)
	out = append(out, []byte(hex.EncodeToString(digest[:]))...)
	out = append(out, '\n')
	out = append(out, body...)
	return out, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *LdapFilterEscapeGuard) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	attributes := make(map[string]bool, len(payload.Attributes))
	for _, name := range payload.Attributes {
		if strings.TrimSpace(name) == "" || attributes[name] {
			return ErrBadSnapshot
		}
		attributes[name] = true
	}
	options := make(map[string]bool, len(payload.Options))
	for _, name := range payload.Options {
		if strings.TrimSpace(name) == "" || options[name] {
			return ErrBadSnapshot
		}
		options[name] = true
	}
	if payload.Stats.Attributes != len(attributes) || payload.Stats.Options != len(options) {
		return ErrBadSnapshot
	}
	if payload.Stats.Built < 0 || payload.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = payload.Config
	g.attributes = attributes
	g.options = options
	g.stats = payload.Stats
	g.stats.Attributes = len(g.attributes)
	g.stats.Options = len(g.options)
	return nil
}

type snapshotPayload struct {
	Version    int          `json:"version"`
	Config     FilterConfig `json:"config"`
	Attributes []string     `json:"attributes"`
	Options    []string     `json:"options"`
	Stats      FilterStats  `json:"stats"`
}

func decodeSnapshot(data []byte) (snapshotPayload, error) {
	var empty snapshotPayload
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return empty, ErrBadSnapshot
	}
	rest := data[len(snapshotMagic):]
	lineEnd := bytes.IndexByte(rest, '\n')
	if lineEnd < 0 || lineEnd != sha256.Size*2 {
		return empty, ErrBadSnapshot
	}
	want, err := hex.DecodeString(string(rest[:lineEnd]))
	if err != nil || len(want) != sha256.Size {
		return empty, ErrBadSnapshot
	}
	body := rest[lineEnd+1:]
	if len(body) == 0 {
		return empty, ErrBadSnapshot
	}
	got := sha256.Sum256(body)
	if !bytes.Equal(got[:], want) {
		return empty, ErrBadSnapshot
	}

	var payload snapshotPayload
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return empty, ErrBadSnapshot
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return empty, ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return empty, ErrBadSnapshot
	}
	return payload, nil
}

func exceeds(value, limit int) bool {
	return limit >= 0 && value > limit
}

func validateRawValue(value string, maxLength int) error {
	if strings.IndexByte(value, 0) >= 0 {
		return ErrInvalidValue
	}
	if !utf8.ValidString(value) {
		return ErrInvalidValue
	}
	if exceeds(len(value), maxLength) {
		return ErrValueTooLong
	}
	return nil
}

func writeEscapedValue(b *strings.Builder, value string, maxLength int) error {
	if err := validateRawValue(value, maxLength); err != nil {
		return err
	}
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\\':
			b.WriteString(`\5c`)
		case '*':
			b.WriteString(`\2a`)
		case '(':
			b.WriteString(`\28`)
		case ')':
			b.WriteString(`\29`)
		default:
			b.WriteByte(value[i])
		}
	}
	return nil
}

func (g *LdapFilterEscapeGuard) checkPredicate(predicate FilterPredicate, depth int, attrCount *int) error {
	if exceeds(depth, g.cfg.MaxDepth) {
		return ErrDepthExceeded
	}

	switch predicate.Kind {
	case FilterAnd, FilterOr:
		if predicate.Attribute != "" || predicate.Value != "" || len(predicate.Children) == 0 {
			return ErrInvalidRequest
		}
		for _, child := range predicate.Children {
			if err := g.checkPredicate(child, depth+1, attrCount); err != nil {
				return err
			}
		}
		return nil

	case FilterNot:
		if predicate.Attribute != "" || predicate.Value != "" || len(predicate.Children) != 1 {
			return ErrInvalidRequest
		}
		return g.checkPredicate(predicate.Children[0], depth+1, attrCount)

	case FilterEqual:
		if len(predicate.Children) != 0 {
			return ErrInvalidRequest
		}
		if err := g.checkDescriptor(predicate.Attribute); err != nil {
			return err
		}
		*attrCount++
		if exceeds(*attrCount, g.cfg.MaxAttributes) {
			return ErrAttributeBudget
		}
		return validateRawValue(predicate.Value, g.cfg.MaxValueLength)

	case FilterPresent:
		if predicate.Value != "" || len(predicate.Children) != 0 {
			return ErrInvalidRequest
		}
		if err := g.checkDescriptor(predicate.Attribute); err != nil {
			return err
		}
		*attrCount++
		if exceeds(*attrCount, g.cfg.MaxAttributes) {
			return ErrAttributeBudget
		}
		return nil

	default:
		return ErrInvalidRequest
	}
}

func (g *LdapFilterEscapeGuard) checkPredicateDescriptors(predicate FilterPredicate) error {
	switch predicate.Kind {
	case FilterAnd, FilterOr, FilterNot:
		for _, child := range predicate.Children {
			if err := g.checkPredicateDescriptors(child); err != nil {
				return err
			}
		}
		return nil
	case FilterEqual, FilterPresent:
		return g.checkDescriptor(predicate.Attribute)
	default:
		return ErrInvalidFilter
	}
}

func (g *LdapFilterEscapeGuard) checkDescriptor(descriptor string) error {
	parts := strings.Split(descriptor, ";")
	if len(parts) == 0 || !g.attributes[parts[0]] {
		return ErrAttributeNotAllowed
	}

	seen := make(map[string]bool, len(parts)-1)
	for _, option := range parts[1:] {
		if option == "" {
			return ErrOptionNotAllowed
		}
		if seen[option] {
			continue
		}
		seen[option] = true
		if !g.options[option] {
			return ErrOptionNotAllowed
		}
	}
	return nil
}

func (g *LdapFilterEscapeGuard) writePredicate(b *strings.Builder, predicate FilterPredicate, depth int) error {
	if exceeds(depth, g.cfg.MaxDepth) {
		return ErrDepthExceeded
	}

	switch predicate.Kind {
	case FilterAnd, FilterOr:
		if len(predicate.Children) == 0 {
			return ErrInvalidRequest
		}
		b.WriteByte('(')
		if predicate.Kind == FilterAnd {
			b.WriteByte('&')
		} else {
			b.WriteByte('|')
		}
		for _, child := range predicate.Children {
			if err := g.writePredicate(b, child, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte(')')
		return nil

	case FilterNot:
		if len(predicate.Children) != 1 {
			return ErrInvalidRequest
		}
		b.WriteByte('(')
		b.WriteByte('!')
		if err := g.writePredicate(b, predicate.Children[0], depth+1); err != nil {
			return err
		}
		b.WriteByte(')')
		return nil

	case FilterEqual:
		b.WriteByte('(')
		b.WriteString(predicate.Attribute)
		b.WriteByte('=')
		if err := writeEscapedValue(b, predicate.Value, g.cfg.MaxValueLength); err != nil {
			return err
		}
		b.WriteByte(')')
		return nil

	case FilterPresent:
		b.WriteByte('(')
		b.WriteString(predicate.Attribute)
		b.WriteString("=*)")
		return nil

	default:
		return ErrInvalidRequest
	}
}

func (g *LdapFilterEscapeGuard) parseFilter(filter string, cfg FilterConfig) (FilterPredicate, error) {
	if exceeds(len(filter), cfg.MaxFilterLength) {
		return FilterPredicate{}, ErrFilterTooLong
	}
	p := filterParser{filter: filter, cfg: cfg}
	predicate, err := p.parseNode(1)
	if err != nil {
		return FilterPredicate{}, err
	}
	if p.pos != len(filter) {
		return FilterPredicate{}, ErrInvalidFilter
	}
	return predicate, nil
}

type filterParser struct {
	filter    string
	pos       int
	cfg       FilterConfig
	attrCount int
}

func (p *filterParser) parseNode(depth int) (FilterPredicate, error) {
	if exceeds(depth, p.cfg.MaxDepth) {
		return FilterPredicate{}, ErrDepthExceeded
	}
	if p.pos >= len(p.filter) || p.filter[p.pos] != '(' {
		return FilterPredicate{}, ErrInvalidFilter
	}
	p.pos++
	if p.pos >= len(p.filter) {
		return FilterPredicate{}, ErrInvalidFilter
	}

	switch p.filter[p.pos] {
	case '&', '|':
		kind := FilterAnd
		if p.filter[p.pos] == '|' {
			kind = FilterOr
		}
		p.pos++
		children := make([]FilterPredicate, 0, 2)
		for {
			if p.pos >= len(p.filter) {
				return FilterPredicate{}, ErrInvalidFilter
			}
			if p.filter[p.pos] == ')' {
				p.pos++
				break
			}
			if p.filter[p.pos] != '(' {
				return FilterPredicate{}, ErrInvalidFilter
			}
			child, err := p.parseNode(depth + 1)
			if err != nil {
				return FilterPredicate{}, err
			}
			children = append(children, child)
		}
		if len(children) == 0 {
			return FilterPredicate{}, ErrInvalidFilter
		}
		return FilterPredicate{Kind: kind, Children: children}, nil

	case '!':
		p.pos++
		if p.pos >= len(p.filter) || p.filter[p.pos] != '(' {
			return FilterPredicate{}, ErrInvalidFilter
		}
		child, err := p.parseNode(depth + 1)
		if err != nil {
			return FilterPredicate{}, err
		}
		if p.pos >= len(p.filter) || p.filter[p.pos] != ')' {
			return FilterPredicate{}, ErrInvalidFilter
		}
		p.pos++
		return FilterPredicate{Kind: FilterNot, Children: []FilterPredicate{child}}, nil

	default:
		return p.parseItem()
	}
}

func (p *filterParser) parseItem() (FilterPredicate, error) {
	start := p.pos
	for p.pos < len(p.filter) {
		switch p.filter[p.pos] {
		case '=':
			goto descriptorDone
		case '(', ')', '*', '\\':
			return FilterPredicate{}, ErrInvalidFilter
		default:
			p.pos++
		}
	}
	return FilterPredicate{}, ErrInvalidFilter

descriptorDone:
	descriptor := p.filter[start:p.pos]
	p.pos++

	var value strings.Builder
	unescapedStar := false
	for {
		if p.pos >= len(p.filter) {
			return FilterPredicate{}, ErrInvalidFilter
		}
		switch p.filter[p.pos] {
		case '\\':
			if p.pos+2 >= len(p.filter) {
				return FilterPredicate{}, ErrInvalidFilter
			}
			high, ok := hexNibble(p.filter[p.pos+1])
			if !ok {
				return FilterPredicate{}, ErrInvalidFilter
			}
			low, ok := hexNibble(p.filter[p.pos+2])
			if !ok {
				return FilterPredicate{}, ErrInvalidFilter
			}
			value.WriteByte(high<<4 | low)
			p.pos += 3

		case ')':
			p.pos++
			raw := value.String()
			if unescapedStar {
				if raw != "*" {
					return FilterPredicate{}, ErrInvalidFilter
				}
				p.attrCount++
				if exceeds(p.attrCount, p.cfg.MaxAttributes) {
					return FilterPredicate{}, ErrAttributeBudget
				}
				return FilterPredicate{Kind: FilterPresent, Attribute: descriptor}, nil
			}
			if err := validateRawValue(raw, p.cfg.MaxValueLength); err != nil {
				return FilterPredicate{}, err
			}
			p.attrCount++
			if exceeds(p.attrCount, p.cfg.MaxAttributes) {
				return FilterPredicate{}, ErrAttributeBudget
			}
			return FilterPredicate{Kind: FilterEqual, Attribute: descriptor, Value: raw}, nil

		case '(':
			return FilterPredicate{}, ErrInvalidFilter

		case '*':
			unescapedStar = true
			value.WriteByte('*')
			p.pos++

		default:
			value.WriteByte(p.filter[p.pos])
			p.pos++
		}
	}
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func predicatesEqual(a, b FilterPredicate) bool {
	if a.Kind != b.Kind || len(a.Children) != len(b.Children) {
		return false
	}
	switch a.Kind {
	case FilterAnd, FilterOr, FilterNot:
		for i := range a.Children {
			if !predicatesEqual(a.Children[i], b.Children[i]) {
				return false
			}
		}
		return true
	case FilterEqual:
		return a.Attribute == b.Attribute && a.Value == b.Value
	case FilterPresent:
		return a.Attribute == b.Attribute
	default:
		return false
	}
}
