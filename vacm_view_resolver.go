package task

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while registering views, access entries and resolving one
// object identifier request.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidOID     = errors.New("invalid object identifier")
	ErrInvalidView    = errors.New("invalid view")
	ErrViewExists     = errors.New("view already exists")
	ErrViewNotFound   = errors.New("view not found")
	ErrViewInUse      = errors.New("view still referenced")
	ErrViewBudget     = errors.New("view budget exhausted")
	ErrInvalidEntry   = errors.New("invalid access entry")
	ErrEntryExists    = errors.New("access entry already exists")
	ErrEntryNotFound  = errors.New("access entry not found")
	ErrEntryBudget    = errors.New("access entry budget exhausted")
	ErrBadSnapshot    = errors.New("malformed vacm snapshot")
)

// VacmConfig bounds views, subtrees and access entries. A non-positive value
// means no bound.
type VacmConfig struct {
	MaxViews           int
	MaxSubtreesPerView int
	MaxEntries         int
}

// ViewSubtree is one object identifier prefix with a wildcard mask and an
// include or exclude flag.
type ViewSubtree struct {
	OID      string
	Mask     string
	Included bool
}

// View is one named set of view subtrees.
type View struct {
	Name     string
	Subtrees []ViewSubtree
}

// AccessEntry selects one view for one context, security model and security
// level.
type AccessEntry struct {
	Context       string
	SecurityModel string
	SecurityLevel int
	ViewName      string
}

// AccessRequest is one resolved access check.
type AccessRequest struct {
	Context       string
	SecurityModel string
	SecurityLevel int
	OID           string
}

// Decision is the outcome of one access request.
type Decision struct {
	Allowed        bool
	ViewName       string
	MatchedSubtree int
	Reason         string
}

// VacmStats reports the configured views and the resolution counters.
type VacmStats struct {
	Views       int
	Subtrees    int
	Entries     int
	Resolutions int
	Allowed     int
	Denied      int
}

type accessKey struct {
	context       string
	securityModel string
	securityLevel int
}

type compiledSubtree struct {
	oid      []uint32
	mask     []bool
	oidText  string
	maskText string
	included bool
}

type storedView struct {
	name     string
	subtrees []compiledSubtree
}

const (
	maxOIDSegments = 32
	maxOIDValue    = uint64(4294967295)

	snapshotMagic   = "gsb-vacm-view-resolver"
	snapshotVersion = 1
)

// VacmViewResolver owns views, access entries and resolution counters.
type VacmViewResolver struct {
	cfg VacmConfig
	mu  sync.Mutex

	views      map[string]*storedView
	viewOrder  []string
	entries    map[accessKey]AccessEntry
	entryOrder []accessKey

	resolutions int
	allowed     int
	denied      int
}

// NewVacmViewResolver builds an empty resolver with the given bounds.
func NewVacmViewResolver(cfg VacmConfig) *VacmViewResolver {
	return &VacmViewResolver{
		cfg:     cfg,
		views:   make(map[string]*storedView),
		entries: make(map[accessKey]AccessEntry),
	}
}

// Config returns the bounds the resolver was built with.
func (v *VacmViewResolver) Config() VacmConfig {
	return v.cfg
}

// AddView registers one view and all of its subtrees.
func (v *VacmViewResolver) AddView(view View) error {
	if strings.TrimSpace(view.Name) == "" {
		return ErrInvalidView
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if _, ok := v.views[view.Name]; ok {
		return ErrViewExists
	}
	if len(view.Subtrees) == 0 {
		return ErrInvalidView
	}
	if v.cfg.MaxViews > 0 && len(v.views) >= v.cfg.MaxViews {
		return ErrViewBudget
	}
	if v.cfg.MaxSubtreesPerView > 0 && len(view.Subtrees) > v.cfg.MaxSubtreesPerView {
		return ErrViewBudget
	}

	subtrees, err := compileSubtrees(view.Subtrees)
	if err != nil {
		return ErrInvalidView
	}

	v.views[view.Name] = &storedView{name: view.Name, subtrees: subtrees}
	v.viewOrder = append(v.viewOrder, view.Name)
	return nil
}

// RemoveView removes one view that is not referenced by an access entry.
func (v *VacmViewResolver) RemoveView(name string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if _, ok := v.views[name]; !ok {
		return ErrViewNotFound
	}
	for _, entry := range v.entries {
		if entry.ViewName == name {
			return ErrViewInUse
		}
	}

	delete(v.views, name)
	for i, orderedName := range v.viewOrder {
		if orderedName == name {
			v.viewOrder = append(v.viewOrder[:i], v.viewOrder[i+1:]...)
			break
		}
	}
	return nil
}

// View returns one registered view.
func (v *VacmViewResolver) View(name string) (View, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	stored, ok := v.views[name]
	if !ok {
		return View{}, false
	}
	return materializeView(stored), true
}

// AddAccessEntry registers one access entry.
func (v *VacmViewResolver) AddAccessEntry(entry AccessEntry) error {
	if strings.TrimSpace(entry.Context) == "" || strings.TrimSpace(entry.SecurityModel) == "" {
		return ErrInvalidEntry
	}
	if entry.SecurityLevel < 1 || entry.SecurityLevel > 3 {
		return ErrInvalidEntry
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if _, ok := v.views[entry.ViewName]; !ok {
		return ErrViewNotFound
	}
	key := keyForEntry(entry)
	if _, ok := v.entries[key]; ok {
		return ErrEntryExists
	}
	if v.cfg.MaxEntries > 0 && len(v.entries) >= v.cfg.MaxEntries {
		return ErrEntryBudget
	}

	v.entries[key] = entry
	v.entryOrder = append(v.entryOrder, key)
	return nil
}

// RemoveAccessEntry removes one access entry.
func (v *VacmViewResolver) RemoveAccessEntry(context, securityModel string, securityLevel int) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	key := accessKey{context: context, securityModel: securityModel, securityLevel: securityLevel}
	if _, ok := v.entries[key]; !ok {
		return ErrEntryNotFound
	}
	delete(v.entries, key)
	for i, orderedKey := range v.entryOrder {
		if orderedKey == key {
			v.entryOrder = append(v.entryOrder[:i], v.entryOrder[i+1:]...)
			break
		}
	}
	return nil
}

// AccessEntryFor returns the access entry used for one context, security model
// and security level.
func (v *VacmViewResolver) AccessEntryFor(context, securityModel string, securityLevel int) (AccessEntry, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.selectEntryLocked(context, securityModel, securityLevel)
	return entry, ok
}

// Resolve walks the view subtrees and returns one access decision.
func (v *VacmViewResolver) Resolve(req AccessRequest) (Decision, error) {
	if strings.TrimSpace(req.Context) == "" || strings.TrimSpace(req.SecurityModel) == "" {
		return Decision{}, ErrInvalidRequest
	}
	if req.SecurityLevel < 1 || req.SecurityLevel > 3 {
		return Decision{}, ErrInvalidRequest
	}

	oid, _, err := parseOID(req.OID)
	if err != nil {
		return Decision{}, ErrInvalidOID
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	v.resolutions++

	entry, ok := v.selectEntryLocked(req.Context, req.SecurityModel, req.SecurityLevel)
	if !ok {
		v.denied++
		return Decision{
			Allowed:        false,
			MatchedSubtree: -1,
			Reason:         "no-entry",
		}, nil
	}

	stored, ok := v.views[entry.ViewName]
	if !ok {
		v.denied++
		return Decision{
			Allowed:        false,
			ViewName:       entry.ViewName,
			MatchedSubtree: -1,
			Reason:         "no-view-match",
		}, nil
	}

	firstIncluded := -1
	firstExcluded := -1
	for i := range stored.subtrees {
		if !subtreeMatches(stored.subtrees[i], oid) {
			continue
		}
		if !stored.subtrees[i].included {
			if firstExcluded == -1 {
				firstExcluded = i
			}
			continue
		}
		if firstIncluded == -1 {
			firstIncluded = i
		}
	}

	if firstExcluded != -1 {
		v.denied++
		return Decision{
			Allowed:        false,
			ViewName:       entry.ViewName,
			MatchedSubtree: firstExcluded,
			Reason:         "excluded",
		}, nil
	}
	if firstIncluded == -1 {
		v.denied++
		return Decision{
			Allowed:        false,
			ViewName:       entry.ViewName,
			MatchedSubtree: -1,
			Reason:         "no-view-match",
		}, nil
	}

	v.allowed++
	return Decision{
		Allowed:        true,
		ViewName:       entry.ViewName,
		MatchedSubtree: firstIncluded,
		Reason:         "allowed",
	}, nil
}

// Stats reports views, subtrees, entries and resolution counters.
func (v *VacmViewResolver) Stats() VacmStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.statsLocked()
}

// Snapshot exports views, access entries and resolution counters.
func (v *VacmViewResolver) Snapshot() ([]byte, error) {
	v.mu.Lock()
	snapshot := vacmSnapshot{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Views:   make([]View, 0, len(v.views)),
		Entries: make([]AccessEntry, 0, len(v.entries)),
		Stats:   v.statsLocked(),
	}
	for _, name := range v.viewOrder {
		if stored, ok := v.views[name]; ok {
			snapshot.Views = append(snapshot.Views, materializeView(stored))
		}
	}
	for _, key := range v.entryOrder {
		if entry, ok := v.entries[key]; ok {
			snapshot.Entries = append(snapshot.Entries, entry)
		}
	}
	v.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole resolver configuration from a snapshot.
func (v *VacmViewResolver) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot vacmSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	views := make(map[string]*storedView, len(snapshot.Views))
	for _, view := range snapshot.Views {
		if strings.TrimSpace(view.Name) == "" || len(view.Subtrees) == 0 {
			return ErrBadSnapshot
		}
		if _, ok := views[view.Name]; ok {
			return ErrBadSnapshot
		}
		subtrees, err := compileSubtrees(view.Subtrees)
		if err != nil {
			return ErrBadSnapshot
		}
		views[view.Name] = &storedView{name: view.Name, subtrees: subtrees}
	}

	entries := make(map[accessKey]AccessEntry, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		if strings.TrimSpace(entry.Context) == "" || strings.TrimSpace(entry.SecurityModel) == "" {
			return ErrBadSnapshot
		}
		if entry.SecurityLevel < 1 || entry.SecurityLevel > 3 {
			return ErrBadSnapshot
		}
		if _, ok := views[entry.ViewName]; !ok {
			return ErrBadSnapshot
		}
		key := keyForEntry(entry)
		if _, ok := entries[key]; ok {
			return ErrBadSnapshot
		}
		entries[key] = entry
	}

	subtreeCount := 0
	for _, view := range views {
		subtreeCount += len(view.subtrees)
	}
	if snapshot.Stats.Views != len(views) ||
		snapshot.Stats.Subtrees != subtreeCount ||
		snapshot.Stats.Entries != len(entries) ||
		snapshot.Stats.Resolutions < 0 ||
		snapshot.Stats.Allowed < 0 ||
		snapshot.Stats.Denied < 0 ||
		snapshot.Stats.Resolutions != snapshot.Stats.Allowed+snapshot.Stats.Denied {
		return ErrBadSnapshot
	}

	viewOrder := make([]string, 0, len(snapshot.Views))
	for _, view := range snapshot.Views {
		viewOrder = append(viewOrder, view.Name)
	}
	entryOrder := make([]accessKey, 0, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		entryOrder = append(entryOrder, keyForEntry(entry))
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.views = views
	v.viewOrder = viewOrder
	v.entries = entries
	v.entryOrder = entryOrder
	v.resolutions = snapshot.Stats.Resolutions
	v.allowed = snapshot.Stats.Allowed
	v.denied = snapshot.Stats.Denied
	return nil
}

type vacmSnapshot struct {
	Magic   string        `json:"magic"`
	Version int           `json:"version"`
	Views   []View        `json:"views"`
	Entries []AccessEntry `json:"entries"`
	Stats   VacmStats     `json:"stats"`
}

func keyForEntry(entry AccessEntry) accessKey {
	return accessKey{
		context:       entry.Context,
		securityModel: entry.SecurityModel,
		securityLevel: entry.SecurityLevel,
	}
}

func (v *VacmViewResolver) selectEntryLocked(context, securityModel string, securityLevel int) (AccessEntry, bool) {
	if securityLevel <= 0 {
		return AccessEntry{}, false
	}
	start := securityLevel
	if start > 3 {
		start = 3
	}
	for level := start; level >= 1; level-- {
		key := accessKey{context: context, securityModel: securityModel, securityLevel: level}
		if entry, ok := v.entries[key]; ok {
			return entry, true
		}
	}
	return AccessEntry{}, false
}

func (v *VacmViewResolver) statsLocked() VacmStats {
	stats := VacmStats{
		Views:       len(v.views),
		Entries:     len(v.entries),
		Resolutions: v.resolutions,
		Allowed:     v.allowed,
		Denied:      v.denied,
	}
	for _, view := range v.views {
		stats.Subtrees += len(view.subtrees)
	}
	return stats
}

func compileSubtrees(subtrees []ViewSubtree) ([]compiledSubtree, error) {
	compiled := make([]compiledSubtree, 0, len(subtrees))
	for _, subtree := range subtrees {
		oid, oidText, err := parseOID(subtree.OID)
		if err != nil {
			return nil, err
		}
		mask, maskText, err := parseMask(subtree.Mask)
		if err != nil || len(mask) != len(oid) {
			return nil, ErrInvalidView
		}
		compiled = append(compiled, compiledSubtree{
			oid:      oid,
			mask:     mask,
			oidText:  oidText,
			maskText: maskText,
			included: subtree.Included,
		})
	}
	return compiled, nil
}

func materializeView(stored *storedView) View {
	view := View{
		Name:     stored.name,
		Subtrees: make([]ViewSubtree, len(stored.subtrees)),
	}
	for i, subtree := range stored.subtrees {
		view.Subtrees[i] = ViewSubtree{
			OID:      subtree.oidText,
			Mask:     subtree.maskText,
			Included: subtree.included,
		}
	}
	return view
}

func subtreeMatches(subtree compiledSubtree, oid []uint32) bool {
	if len(oid) < len(subtree.oid) {
		return false
	}
	for i, prefixSegment := range subtree.oid {
		if subtree.mask[i] && oid[i] != prefixSegment {
			return false
		}
	}
	return true
}

func parseOID(value string) ([]uint32, string, error) {
	if value == "" {
		return nil, "", ErrInvalidOID
	}
	if strings.HasPrefix(value, ".") {
		value = value[1:]
	}
	if value == "" {
		return nil, "", ErrInvalidOID
	}

	parts := strings.Split(value, ".")
	if len(parts) < 1 || len(parts) > maxOIDSegments {
		return nil, "", ErrInvalidOID
	}

	segments := make([]uint32, len(parts))
	canonicalParts := make([]string, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, "", ErrInvalidOID
		}
		for j := 0; j < len(part); j++ {
			if part[j] < '0' || part[j] > '9' {
				return nil, "", ErrInvalidOID
			}
		}
		parsed, err := strconv.ParseUint(part, 10, 32)
		if err != nil || parsed > maxOIDValue {
			return nil, "", ErrInvalidOID
		}
		segments[i] = uint32(parsed)
		canonicalParts[i] = strconv.FormatUint(parsed, 10)
	}
	return segments, strings.Join(canonicalParts, "."), nil
}

func parseMask(value string) ([]bool, string, error) {
	if value == "" {
		return nil, "", ErrInvalidView
	}
	if strings.HasPrefix(value, ".") {
		value = value[1:]
	}
	if value == "" {
		return nil, "", ErrInvalidView
	}

	parts := strings.Split(value, ".")
	if len(parts) < 1 || len(parts) > maxOIDSegments {
		return nil, "", ErrInvalidView
	}

	mask := make([]bool, len(parts))
	canonicalParts := make([]string, len(parts))
	for i, part := range parts {
		switch part {
		case "0":
			mask[i] = false
			canonicalParts[i] = "0"
		case "1":
			mask[i] = true
			canonicalParts[i] = "1"
		default:
			return nil, "", ErrInvalidView
		}
	}
	return mask, strings.Join(canonicalParts, "."), nil
}
