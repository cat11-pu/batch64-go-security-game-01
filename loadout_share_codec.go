package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	shareCodePrefix = "LSC"
	shareCodeParts  = 4
	digestHexLength = 16
	snapshotMagic   = "loadout-share-codec-snapshot"
	snapshotFormat  = 1
)

// Errors reported while exporting and importing loadout share codes.
var (
	ErrInvalidLoadout   = errors.New("invalid loadout")
	ErrCodeTooLong      = errors.New("share code too long")
	ErrMalformedCode    = errors.New("malformed share code")
	ErrDigestMismatch   = errors.New("share code digest mismatch")
	ErrVersionRejected  = errors.New("share code version rejected")
	ErrMigrationMissing = errors.New("migration step missing")
	ErrMigrationExists  = errors.New("migration already registered")
	ErrInvalidMigration = errors.New("invalid migration")
	ErrBadSnapshot      = errors.New("malformed codec snapshot")
)

// LoadoutItem is one item carried in one loadout slot.
type LoadoutItem struct {
	Slot  string
	Item  string
	Count int
}

// Loadout is one named set of slot items.
type Loadout struct {
	Name  string
	Items []LoadoutItem
}

// ShareCodecConfig carries the current version and the three hard limits.
type ShareCodecConfig struct {
	CurrentVersion int
	MaxCodeLength  int
	MaxSlots       int
	MaxMigrations  int
}

// LoadoutMigration is one registered single-step migration between adjacent
// code versions.
type LoadoutMigration struct {
	FromVersion int
	ToVersion   int
	SlotRenames map[string]string
	ItemRenames map[string]string
	DropSlots   []string
}

// ImportResult reports one successful import.
type ImportResult struct {
	Version     int
	FromVersion int
	Migrated    bool
	Steps       int
	Slots       int
	CodeLength  int
}

// ShareCodecStats reports export, import and migration counters.
type ShareCodecStats struct {
	Exports         int
	Imports         int
	Rejected        int
	CachedImports   int
	MigratedImports int
}

type payloadItem struct {
	Slot  string `json:"slot"`
	Item  string `json:"item"`
	Count int    `json:"count"`
}

type payloadLoadout struct {
	Name  string        `json:"name"`
	Items []payloadItem `json:"items"`
}

type itemKey struct {
	slot string
	item string
}

type parsedCode struct {
	versionSegment string
	version        int
	payload        string
	digest         string
}

type cachedImport struct {
	Result  ImportResult `json:"result"`
	Loadout Loadout      `json:"loadout"`
}

type codecSnapshot struct {
	Magic      string                   `json:"magic"`
	Format     int                      `json:"format"`
	Local      Loadout                  `json:"local"`
	Migrations map[int]LoadoutMigration `json:"migrations"`
	Cache      map[string]cachedImport  `json:"cache"`
	Stats      ShareCodecStats          `json:"stats"`
}

// LoadoutShareCodec owns the local loadout, the migration chain and the
// repeated-import result cache.
type LoadoutShareCodec struct {
	cfg        ShareCodecConfig
	mu         sync.Mutex
	local      Loadout
	migrations map[int]LoadoutMigration
	cache      map[string]cachedImport
	stats      ShareCodecStats
}

// NewLoadoutShareCodec builds an empty codec with the given config.
func NewLoadoutShareCodec(cfg ShareCodecConfig) *LoadoutShareCodec {
	return &LoadoutShareCodec{
		cfg:        cfg,
		migrations: make(map[int]LoadoutMigration),
		cache:      make(map[string]cachedImport),
	}
}

// Config returns the limits the codec was built with.
func (c *LoadoutShareCodec) Config() ShareCodecConfig {
	return c.cfg
}

// Validate checks a loadout against the slot limit, item counts and duplicate
// rules.
func (c *LoadoutShareCodec) Validate(loadout Loadout) error {
	if strings.TrimSpace(loadout.Name) == "" || len(loadout.Items) == 0 {
		return ErrInvalidLoadout
	}

	slots := make(map[string]struct{})
	items := make(map[itemKey]struct{}, len(loadout.Items))
	for _, item := range loadout.Items {
		if strings.TrimSpace(item.Slot) == "" || strings.TrimSpace(item.Item) == "" {
			return ErrInvalidLoadout
		}
		if item.Count < 1 || item.Count > 99 {
			return ErrInvalidLoadout
		}

		key := itemKey{slot: item.Slot, item: item.Item}
		if _, exists := items[key]; exists {
			return ErrInvalidLoadout
		}
		items[key] = struct{}{}
		slots[item.Slot] = struct{}{}
	}
	if len(slots) > c.cfg.MaxSlots {
		return ErrInvalidLoadout
	}
	return nil
}

// Export encodes a loadout at the current code version.
func (c *LoadoutShareCodec) Export(loadout Loadout) (string, error) {
	return c.ExportVersion(loadout, c.cfg.CurrentVersion)
}

// ExportVersion encodes a loadout at one historical code version.
func (c *LoadoutShareCodec) ExportVersion(loadout Loadout, version int) (string, error) {
	if version < 1 || version > c.cfg.CurrentVersion {
		return "", ErrVersionRejected
	}
	if err := c.Validate(loadout); err != nil {
		return "", err
	}

	encoded := canonicalLoadout(loadout)
	payload, err := encodePayload(encoded)
	if err != nil {
		return "", err
	}
	versionSegment := strconv.Itoa(version)
	code := shareCodePrefix + "." + versionSegment + "." + payload + "." + codeDigest(versionSegment, payload)
	if len(code) > c.cfg.MaxCodeLength {
		return "", ErrCodeTooLong
	}

	c.mu.Lock()
	c.stats.Exports++
	c.mu.Unlock()
	return code, nil
}

// Import validates, migrates and atomically applies one share code.
func (c *LoadoutShareCodec) Import(code string) (ImportResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	result, err := c.importLocked(code)
	if err != nil {
		c.stats.Rejected++
		return ImportResult{}, err
	}
	return result, nil
}

func (c *LoadoutShareCodec) importLocked(code string) (ImportResult, error) {
	if len(code) > c.cfg.MaxCodeLength {
		return ImportResult{}, ErrCodeTooLong
	}
	if c.cache != nil {
		if cached, ok := c.cache[code]; ok {
			c.local = cloneLoadout(cached.Loadout)
			c.stats.Imports++
			c.stats.CachedImports++
			return cached.Result, nil
		}
	}

	parsed, loadout, err := c.verifyCode(code)
	if err != nil {
		return ImportResult{}, err
	}

	migrated := parsed.version < c.cfg.CurrentVersion
	steps := 0
	for version := parsed.version; version < c.cfg.CurrentVersion; version++ {
		migration, ok := c.migrations[version]
		if !ok || migration.FromVersion != version || migration.ToVersion != version+1 {
			return ImportResult{}, ErrMigrationMissing
		}
		loadout = applyMigration(loadout, migration)
		steps++
	}

	loadout = canonicalLoadout(loadout)
	if err := c.Validate(loadout); err != nil {
		return ImportResult{}, ErrInvalidLoadout
	}

	result := ImportResult{
		Version:     c.cfg.CurrentVersion,
		FromVersion: parsed.version,
		Migrated:    migrated,
		Steps:       steps,
		Slots:       distinctSlots(loadout),
		CodeLength:  len(code),
	}

	c.local = cloneLoadout(loadout)
	if c.cache == nil {
		c.cache = make(map[string]cachedImport)
	}
	c.cache[code] = cachedImport{Result: result, Loadout: cloneLoadout(loadout)}
	c.stats.Imports++
	if migrated {
		c.stats.MigratedImports++
	}
	return result, nil
}

// CodeVersion returns the version written in a share code header.
func (c *LoadoutShareCodec) CodeVersion(code string) (int, error) {
	parsed, err := c.parseCode(code)
	if err != nil {
		return 0, err
	}
	return parsed.version, nil
}

// RegisterMigration appends one adjacent version migration step.
func (c *LoadoutShareCodec) RegisterMigration(migration LoadoutMigration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if migration.FromVersion < 1 || migration.ToVersion != migration.FromVersion+1 || migration.ToVersion > c.cfg.CurrentVersion {
		return ErrInvalidMigration
	}
	if c.migrations == nil {
		c.migrations = make(map[int]LoadoutMigration)
	}
	if _, exists := c.migrations[migration.FromVersion]; exists {
		return ErrMigrationExists
	}
	if len(c.migrations) >= c.cfg.MaxMigrations {
		return ErrInvalidMigration
	}
	c.migrations[migration.FromVersion] = cloneMigration(migration)
	return nil
}

// Migrations returns the registered migration steps ordered by source
// version.
func (c *LoadoutShareCodec) Migrations() []LoadoutMigration {
	c.mu.Lock()
	defer c.mu.Unlock()

	versions := make([]int, 0, len(c.migrations))
	for version := range c.migrations {
		versions = append(versions, version)
	}
	sort.Ints(versions)
	result := make([]LoadoutMigration, 0, len(versions))
	for _, version := range versions {
		result = append(result, cloneMigration(c.migrations[version]))
	}
	return result
}

// SetLocalLoadout replaces the local loadout.
func (c *LoadoutShareCodec) SetLocalLoadout(loadout Loadout) error {
	if err := c.Validate(loadout); err != nil {
		return err
	}
	c.mu.Lock()
	c.local = cloneLoadout(loadout)
	c.mu.Unlock()
	return nil
}

// LocalLoadout returns a copy of the local loadout.
func (c *LoadoutShareCodec) LocalLoadout() Loadout {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneLoadout(c.local)
}

// Stats reports export, import, rejection and cache counters.
func (c *LoadoutShareCodec) Stats() ShareCodecStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Snapshot exports the local loadout, migration chain, import cache and
// counters.
func (c *LoadoutShareCodec) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	migrations := make(map[int]LoadoutMigration, len(c.migrations))
	for version, migration := range c.migrations {
		migrations[version] = cloneMigration(migration)
	}
	cache := make(map[string]cachedImport, len(c.cache))
	for code, cached := range c.cache {
		cache[code] = cachedImport{Result: cached.Result, Loadout: cloneLoadout(cached.Loadout)}
	}

	data, err := json.Marshal(codecSnapshot{
		Magic:      snapshotMagic,
		Format:     snapshotFormat,
		Local:      cloneLoadout(c.local),
		Migrations: migrations,
		Cache:      cache,
		Stats:      c.stats,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole codec state from a snapshot.
func (c *LoadoutShareCodec) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot codecSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Format != snapshotFormat {
		return ErrBadSnapshot
	}
	if snapshot.Stats.Exports < 0 || snapshot.Stats.Imports < 0 || snapshot.Stats.Rejected < 0 ||
		snapshot.Stats.CachedImports < 0 || snapshot.Stats.MigratedImports < 0 {
		return ErrBadSnapshot
	}

	normalizedLocal := cloneLoadout(snapshot.Local)
	if !isEmptyLoadout(normalizedLocal) {
		if err := c.Validate(normalizedLocal); err != nil {
			return ErrBadSnapshot
		}
	}

	migrations := make(map[int]LoadoutMigration, len(snapshot.Migrations))
	if len(snapshot.Migrations) > c.cfg.MaxMigrations {
		return ErrBadSnapshot
	}
	for version, migration := range snapshot.Migrations {
		if version < 1 || migration.FromVersion != version || migration.ToVersion != version+1 || migration.ToVersion > c.cfg.CurrentVersion {
			return ErrBadSnapshot
		}
		if _, exists := migrations[version]; exists {
			return ErrBadSnapshot
		}
		migrations[version] = cloneMigration(migration)
	}

	cache := make(map[string]cachedImport, len(snapshot.Cache))
	for code, cached := range snapshot.Cache {
		if len(code) > c.cfg.MaxCodeLength || cached.Result.CodeLength != len(code) {
			return ErrBadSnapshot
		}
		parsed, source, err := c.verifyCode(code)
		if err != nil || parsed.version != cached.Result.FromVersion {
			return ErrBadSnapshot
		}
		migratedLoadout := source
		for version := parsed.version; version < c.cfg.CurrentVersion; version++ {
			migration, ok := migrations[version]
			if !ok {
				return ErrBadSnapshot
			}
			migratedLoadout = applyMigration(migratedLoadout, migration)
		}
		migratedLoadout = canonicalLoadout(migratedLoadout)
		if err := c.Validate(migratedLoadout); err != nil {
			return ErrBadSnapshot
		}
		if cached.Result.Version != c.cfg.CurrentVersion ||
			cached.Result.FromVersion != parsed.version ||
			cached.Result.Migrated != (parsed.version < c.cfg.CurrentVersion) ||
			cached.Result.Steps != c.cfg.CurrentVersion-parsed.version ||
			cached.Result.Slots != distinctSlots(migratedLoadout) ||
			!sameLoadout(cached.Loadout, migratedLoadout) {
			return ErrBadSnapshot
		}
		cache[code] = cachedImport{Result: cached.Result, Loadout: cloneLoadout(migratedLoadout)}
	}

	c.mu.Lock()
	c.local = normalizedLocal
	c.migrations = migrations
	c.cache = cache
	c.stats = snapshot.Stats
	c.mu.Unlock()
	return nil
}

func (c *LoadoutShareCodec) parseCode(code string) (parsedCode, error) {
	if len(code) > c.cfg.MaxCodeLength {
		return parsedCode{}, ErrCodeTooLong
	}
	parts := strings.Split(code, ".")
	if len(parts) != shareCodeParts {
		return parsedCode{}, ErrMalformedCode
	}
	for _, part := range parts {
		if part == "" {
			return parsedCode{}, ErrMalformedCode
		}
	}
	if parts[0] != shareCodePrefix {
		return parsedCode{}, ErrMalformedCode
	}
	version, err := parsePositiveVersion(parts[1])
	if err != nil {
		return parsedCode{}, ErrMalformedCode
	}
	return parsedCode{
		versionSegment: parts[1],
		version:        version,
		payload:        parts[2],
		digest:         parts[3],
	}, nil
}

func (c *LoadoutShareCodec) verifyCode(code string) (parsedCode, Loadout, error) {
	parsed, err := c.parseCode(code)
	if err != nil {
		return parsedCode{}, Loadout{}, err
	}
	if len(parsed.digest) != digestHexLength {
		return parsedCode{}, Loadout{}, ErrMalformedCode
	}
	if _, err := hex.DecodeString(parsed.digest); err != nil {
		return parsedCode{}, Loadout{}, ErrMalformedCode
	}
	loadout, err := decodePayload(parsed.payload)
	if err != nil {
		return parsedCode{}, Loadout{}, ErrMalformedCode
	}
	expectedDigest := codeDigest(parsed.versionSegment, parsed.payload)
	if subtle.ConstantTimeCompare([]byte(expectedDigest), []byte(strings.ToLower(parsed.digest))) != 1 {
		return parsedCode{}, Loadout{}, ErrDigestMismatch
	}
	if parsed.version > c.cfg.CurrentVersion {
		return parsedCode{}, Loadout{}, ErrVersionRejected
	}
	return parsed, loadout, nil
}

func parsePositiveVersion(segment string) (int, error) {
	if segment == "" || (len(segment) > 1 && segment[0] == '0') {
		return 0, ErrMalformedCode
	}
	for _, char := range segment {
		if char < '0' || char > '9' {
			return 0, ErrMalformedCode
		}
	}
	version, err := strconv.Atoi(segment)
	if err != nil || version < 1 {
		return 0, ErrMalformedCode
	}
	return version, nil
}

func encodePayload(loadout Loadout) (string, error) {
	payload := payloadLoadout{Name: loadout.Name, Items: make([]payloadItem, len(loadout.Items))}
	for i, item := range loadout.Items {
		payload.Items[i] = payloadItem{Slot: item.Slot, Item: item.Item, Count: item.Count}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func decodePayload(encoded string) (Loadout, error) {
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Loadout{}, err
	}
	var payload payloadLoadout
	if err := json.Unmarshal(data, &payload); err != nil {
		return Loadout{}, err
	}
	loadout := Loadout{Name: payload.Name, Items: make([]LoadoutItem, len(payload.Items))}
	for i, item := range payload.Items {
		loadout.Items[i] = LoadoutItem{Slot: item.Slot, Item: item.Item, Count: item.Count}
	}
	return loadout, nil
}

func codeDigest(versionSegment, payload string) string {
	sum := sha256.Sum256([]byte(versionSegment + "." + payload))
	return hex.EncodeToString(sum[:])[:digestHexLength]
}

func applyMigration(loadout Loadout, migration LoadoutMigration) Loadout {
	drops := make(map[string]struct{}, len(migration.DropSlots))
	for _, slot := range migration.DropSlots {
		drops[slot] = struct{}{}
	}

	items := make([]LoadoutItem, 0, len(loadout.Items))
	for _, item := range loadout.Items {
		if _, drop := drops[item.Slot]; drop {
			continue
		}
		slot := item.Slot
		if renamed, ok := migration.SlotRenames[item.Slot]; ok {
			slot = renamed
		}
		name := item.Item
		if renamed, ok := migration.ItemRenames[item.Item]; ok {
			name = renamed
		}
		items = append(items, LoadoutItem{Slot: slot, Item: name, Count: item.Count})
	}
	return Loadout{Name: loadout.Name, Items: items}
}

func canonicalLoadout(loadout Loadout) Loadout {
	items := append([]LoadoutItem(nil), loadout.Items...)
	sort.Slice(items, func(i, j int) bool {
		if items[i].Slot != items[j].Slot {
			return items[i].Slot < items[j].Slot
		}
		if items[i].Item != items[j].Item {
			return items[i].Item < items[j].Item
		}
		return items[i].Count < items[j].Count
	})
	return Loadout{Name: loadout.Name, Items: items}
}

func distinctSlots(loadout Loadout) int {
	slots := make(map[string]struct{}, len(loadout.Items))
	for _, item := range loadout.Items {
		slots[item.Slot] = struct{}{}
	}
	return len(slots)
}

func cloneLoadout(loadout Loadout) Loadout {
	return Loadout{Name: loadout.Name, Items: append([]LoadoutItem(nil), loadout.Items...)}
}

func cloneMigration(migration LoadoutMigration) LoadoutMigration {
	slotRenames := make(map[string]string, len(migration.SlotRenames))
	for from, to := range migration.SlotRenames {
		slotRenames[from] = to
	}
	itemRenames := make(map[string]string, len(migration.ItemRenames))
	for from, to := range migration.ItemRenames {
		itemRenames[from] = to
	}
	return LoadoutMigration{
		FromVersion: migration.FromVersion,
		ToVersion:   migration.ToVersion,
		SlotRenames: slotRenames,
		ItemRenames: itemRenames,
		DropSlots:   append([]string(nil), migration.DropSlots...),
	}
}

func isEmptyLoadout(loadout Loadout) bool {
	return loadout.Name == "" && len(loadout.Items) == 0
}

func sameLoadout(left, right Loadout) bool {
	if left.Name != right.Name || len(left.Items) != len(right.Items) {
		return false
	}
	left = canonicalLoadout(left)
	right = canonicalLoadout(right)
	for i := range left.Items {
		if left.Items[i] != right.Items[i] {
			return false
		}
	}
	return true
}
