package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while creating and destroying user namespaces and while
// checking creation quotas.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrNamespaceExists     = errors.New("user namespace already exists")
	ErrNamespaceNotFound   = errors.New("user namespace not found")
	ErrUserQuotaExceeded   = errors.New("per creator namespace quota exhausted")
	ErrGlobalQuotaExceeded = errors.New("global namespace quota exhausted")
	ErrDepthExceeded       = errors.New("user namespace depth limit exceeded")
	ErrBadSnapshot         = errors.New("malformed user namespace snapshot")
)

// UsernsQuotaConfig carries the quota and depth bounds. A non-positive bound
// means no bound.
type UsernsQuotaConfig struct {
	MaxPerUser int
	MaxTotal   int
	MaxDepth   int
}

// NamespaceInfo describes one user namespace, its creator and the identity
// recorded inside it.
type NamespaceInfo struct {
	NamespaceID string
	ParentID    string
	CreatorUID  string
	Identity    string
	Depth       int
}

// QuotaUsage reports the quota charged to one creator.
type QuotaUsage struct {
	UID      string
	Active   int
	Limit    int
	MaxDepth int
}

// UsernsStats reports namespace, creator and global counters.
type UsernsStats struct {
	Namespaces int
	Users      int
	Active     int
	MaxDepth   int
}

// creatorCounters tracks the namespaces still active under one real creator
// identifier. Quota attribution is fixed at creation time and never moves.
type creatorCounters struct {
	active   int
	maxDepth int
}

// snapshotRecord is the persisted form of one user namespace.
type snapshotRecord struct {
	NamespaceID string `json:"namespace_id"`
	ParentID    string `json:"parent_id"`
	CreatorUID  string `json:"creator_uid"`
	Identity    string `json:"identity"`
	Depth       int    `json:"depth"`
}

// snapshotPayload is the on-wire form of a quota table.
type snapshotPayload struct {
	Namespaces []snapshotRecord `json:"namespaces"`
}

// UsernsCreationQuota accounts active user namespaces per real creator
// identifier and enforces nesting depth.
type UsernsCreationQuota struct {
	cfg UsernsQuotaConfig
	mu  sync.Mutex

	records  map[string]NamespaceInfo
	children map[string]map[string]struct{}
	counters map[string]*creatorCounters

	globalActive int
	maxDepth     int
}

// NewUsernsCreationQuota builds an empty quota table.
func NewUsernsCreationQuota(cfg UsernsQuotaConfig) *UsernsCreationQuota {
	return &UsernsCreationQuota{
		cfg:      cfg,
		records:  make(map[string]NamespaceInfo),
		children: make(map[string]map[string]struct{}),
		counters: make(map[string]*creatorCounters),
	}
}

// Config returns the bounds the table was built with.
func (c *UsernsCreationQuota) Config() UsernsQuotaConfig {
	return c.cfg
}

// Create registers one user namespace below parentID and charges one unit of
// quota to creatorUID. Depth computation and both quota deductions commit in a
// single critical section: on failure no partial state remains.
func (c *UsernsCreationQuota) Create(parentID, namespaceID, creatorUID string) (NamespaceInfo, error) {
	if isBlank(namespaceID) || isBlank(creatorUID) {
		return NamespaceInfo{}, ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.records[namespaceID]; exists {
		return NamespaceInfo{}, ErrNamespaceExists
	}

	depth := 1
	if parentID != "" {
		parent, ok := c.records[parentID]
		if !ok {
			return NamespaceInfo{}, ErrNamespaceNotFound
		}
		depth = parent.Depth + 1
	}

	if c.cfg.MaxDepth > 0 && depth > c.cfg.MaxDepth {
		return NamespaceInfo{}, ErrDepthExceeded
	}

	owner := c.counters[creatorUID]
	if owner == nil {
		owner = &creatorCounters{}
	}
	if c.cfg.MaxPerUser > 0 && owner.active >= c.cfg.MaxPerUser {
		return NamespaceInfo{}, ErrUserQuotaExceeded
	}
	if c.cfg.MaxTotal > 0 && c.globalActive >= c.cfg.MaxTotal {
		return NamespaceInfo{}, ErrGlobalQuotaExceeded
	}

	// Everything above only read state. The depth value and both counters
	// below are the single commit point.
	info := NamespaceInfo{
		NamespaceID: namespaceID,
		ParentID:    parentID,
		CreatorUID:  creatorUID,
		Identity:    creatorUID,
		Depth:       depth,
	}
	c.records[namespaceID] = info
	if parentID != "" {
		siblings := c.children[parentID]
		if siblings == nil {
			siblings = make(map[string]struct{})
			c.children[parentID] = siblings
		}
		siblings[namespaceID] = struct{}{}
	}
	owner.active++
	if depth > owner.maxDepth {
		owner.maxDepth = depth
	}
	c.counters[creatorUID] = owner
	c.globalActive++
	if depth > c.maxDepth {
		c.maxDepth = depth
	}
	return info, nil
}

// Destroy removes one namespace and releases the quota charged to its creator.
// Child namespaces survive and keep their own quota charged and their depth.
func (c *UsernsCreationQuota) Destroy(namespaceID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	info, ok := c.records[namespaceID]
	if !ok {
		return ErrNamespaceNotFound
	}
	delete(c.records, namespaceID)

	if info.ParentID != "" {
		if siblings := c.children[info.ParentID]; siblings != nil {
			delete(siblings, namespaceID)
			if len(siblings) == 0 {
				delete(c.children, info.ParentID)
			}
		}
	}
	delete(c.children, namespaceID)

	owner := c.counters[info.CreatorUID]
	owner.active--
	if owner.active == 0 {
		delete(c.counters, info.CreatorUID)
	} else if info.Depth >= owner.maxDepth {
		owner.maxDepth = 0
		for _, ns := range c.records {
			if ns.CreatorUID == info.CreatorUID && ns.Depth > owner.maxDepth {
				owner.maxDepth = ns.Depth
			}
		}
	}

	c.globalActive--
	if info.Depth >= c.maxDepth {
		c.maxDepth = 0
		for _, ns := range c.records {
			if ns.Depth > c.maxDepth {
				c.maxDepth = ns.Depth
			}
		}
	}
	return nil
}

// ChangeIdentity records a new identity inside one namespace without moving
// quota attribution.
func (c *UsernsCreationQuota) ChangeIdentity(namespaceID, identity string) error {
	if isBlank(identity) {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	info, ok := c.records[namespaceID]
	if !ok {
		return ErrNamespaceNotFound
	}
	info.Identity = identity
	c.records[namespaceID] = info
	return nil
}

// Usage returns the quota charged to one creator.
func (c *UsernsCreationQuota) Usage(uid string) (QuotaUsage, error) {
	if isBlank(uid) {
		return QuotaUsage{}, ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	usage := QuotaUsage{UID: uid, Limit: c.cfg.MaxPerUser}
	if owner := c.counters[uid]; owner != nil {
		usage.Active = owner.active
		usage.MaxDepth = owner.maxDepth
	}
	return usage, nil
}

// Namespace returns one user namespace.
func (c *UsernsCreationQuota) Namespace(namespaceID string) (NamespaceInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	info, ok := c.records[namespaceID]
	return info, ok
}

// Children returns the direct children of one namespace ordered by identifier.
func (c *UsernsCreationQuota) Children(namespaceID string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.records[namespaceID]; !ok {
		return nil, ErrNamespaceNotFound
	}
	ids := make([]string, 0, len(c.children[namespaceID]))
	for id := range c.children[namespaceID] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

// Stats reports namespace, creator and depth counters.
func (c *UsernsCreationQuota) Stats() UsernsStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	return UsernsStats{
		Namespaces: len(c.records),
		Users:      len(c.counters),
		Active:     c.globalActive,
		MaxDepth:   c.maxDepth,
	}
}

// Snapshot exports namespaces with their parent chain, creator, identity and
// depth.
func (c *UsernsCreationQuota) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{Namespaces: make([]snapshotRecord, 0, len(c.records))}
	for _, info := range c.records {
		payload.Namespaces = append(payload.Namespaces, snapshotRecord{
			NamespaceID: info.NamespaceID,
			ParentID:    info.ParentID,
			CreatorUID:  info.CreatorUID,
			Identity:    info.Identity,
			Depth:       info.Depth,
		})
	}
	sort.Slice(payload.Namespaces, func(i, j int) bool {
		return payload.Namespaces[i].NamespaceID < payload.Namespaces[j].NamespaceID
	})
	return json.Marshal(payload)
}

// Restore replaces table state from a snapshot and rebuilds per creator quota
// counts from the stored records. A malformed payload leaves the existing
// state untouched.
func (c *UsernsCreationQuota) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	records := make(map[string]NamespaceInfo, len(payload.Namespaces))
	children := make(map[string]map[string]struct{})
	counters := make(map[string]*creatorCounters)
	globalActive := 0
	maxDepth := 0

	for _, record := range payload.Namespaces {
		if isBlank(record.NamespaceID) || isBlank(record.CreatorUID) || record.Depth <= 0 {
			return ErrBadSnapshot
		}
		if _, dup := records[record.NamespaceID]; dup {
			return ErrBadSnapshot
		}
		if isBlank(record.Identity) {
			record.Identity = record.CreatorUID
		}
		info := NamespaceInfo{
			NamespaceID: record.NamespaceID,
			ParentID:    record.ParentID,
			CreatorUID:  record.CreatorUID,
			Identity:    record.Identity,
			Depth:       record.Depth,
		}
		records[record.NamespaceID] = info
		globalActive++
		if record.Depth > maxDepth {
			maxDepth = record.Depth
		}

		owner := counters[record.CreatorUID]
		if owner == nil {
			owner = &creatorCounters{}
			counters[record.CreatorUID] = owner
		}
		owner.active++
		if record.Depth > owner.maxDepth {
			owner.maxDepth = record.Depth
		}
	}

	// Second pass: verify the parent chain and that stored depths match the
	// chain. No state is installed until every record validates. A record
	// whose parent was destroyed earlier is kept as an orphan: its stored
	// parent id and creation-time depth are preserved.
	for _, info := range records {
		if info.ParentID == "" {
			if info.Depth != 1 {
				return ErrBadSnapshot
			}
			continue
		}
		if info.Depth < 2 {
			return ErrBadSnapshot
		}
		parent, ok := records[info.ParentID]
		if !ok {
			continue
		}
		if parent.Depth+1 != info.Depth {
			return ErrBadSnapshot
		}
		siblings := children[info.ParentID]
		if siblings == nil {
			siblings = make(map[string]struct{})
			children[info.ParentID] = siblings
		}
		siblings[info.NamespaceID] = struct{}{}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = records
	c.children = children
	c.counters = counters
	c.globalActive = globalActive
	c.maxDepth = maxDepth
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
