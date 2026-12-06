package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// UsernsCreationQuota accounts active user namespaces per real creator
// identifier and enforces nesting depth.
type UsernsCreationQuota struct {
	cfg UsernsQuotaConfig
	mu  sync.Mutex
}

// NewUsernsCreationQuota builds an empty quota table.
func NewUsernsCreationQuota(cfg UsernsQuotaConfig) *UsernsCreationQuota {
	return &UsernsCreationQuota{cfg: cfg}
}

// Config returns the bounds the table was built with.
func (c *UsernsCreationQuota) Config() UsernsQuotaConfig {
	return c.cfg
}

// Create registers one user namespace below parentID and charges one unit of
// quota to creatorUID.
func (c *UsernsCreationQuota) Create(parentID, namespaceID, creatorUID string) (NamespaceInfo, error) {
	return NamespaceInfo{}, errNotImplemented
}

// Destroy removes one namespace and releases the quota charged to its creator.
func (c *UsernsCreationQuota) Destroy(namespaceID string) error {
	return errNotImplemented
}

// ChangeIdentity records a new identity inside one namespace without moving
// quota attribution.
func (c *UsernsCreationQuota) ChangeIdentity(namespaceID, identity string) error {
	return errNotImplemented
}

// Usage returns the quota charged to one creator.
func (c *UsernsCreationQuota) Usage(uid string) (QuotaUsage, error) {
	return QuotaUsage{}, errNotImplemented
}

// Namespace returns one user namespace.
func (c *UsernsCreationQuota) Namespace(namespaceID string) (NamespaceInfo, bool) {
	return NamespaceInfo{}, false
}

// Children returns the direct children of one namespace ordered by identifier.
func (c *UsernsCreationQuota) Children(namespaceID string) ([]string, error) {
	return nil, errNotImplemented
}

// Stats reports namespace, creator and depth counters.
func (c *UsernsCreationQuota) Stats() UsernsStats {
	return UsernsStats{}
}

// Snapshot exports namespaces with their parent chain, creator, identity and
// depth.
func (c *UsernsCreationQuota) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces table state from a snapshot and rebuilds per creator quota
// counts from the stored records.
func (c *UsernsCreationQuota) Restore(data []byte) error {
	return errNotImplemented
}
