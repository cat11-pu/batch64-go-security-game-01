package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// The four update metadata roles.
const (
	RoleRoot      = "root"
	RoleTargets   = "targets"
	RoleSnapshot  = "snapshot"
	RoleTimestamp = "timestamp"
)

// Errors reported while seeding and refreshing update metadata roles.
var (
	ErrInvalidRequest            = errors.New("invalid request")
	ErrAlreadyInitialized        = errors.New("update metadata already initialized")
	ErrNotInitialized            = errors.New("update metadata not initialized")
	ErrUnknownRole               = errors.New("unknown role")
	ErrRoleMissing               = errors.New("role missing from refresh")
	ErrRoleDuplicate             = errors.New("role appears more than once")
	ErrUnknownSigner             = errors.New("signer not authorized for the role")
	ErrThresholdNotMet           = errors.New("signature threshold not met")
	ErrVersionRollback           = errors.New("role version rollback")
	ErrVersionJump               = errors.New("role version jump exceeds the bound")
	ErrExpired                   = errors.New("role metadata expired")
	ErrSnapshotTimestampMismatch = errors.New("snapshot and timestamp versions must advance together")
	ErrBadSnapshot               = errors.New("malformed update metadata snapshot")
)

// RolesConfig carries the per-role signature thresholds and the bound on how
// far one role version may advance in a single refresh. A non-positive
// MaxVersionJump disables the jump bound.
type RolesConfig struct {
	Thresholds     map[string]int
	MaxVersionJump int
}

// RoleSpec is one submitted role. During seeding Signers is the authorized
// signer set; during refresh Signers lists the signatures carried by the
// submission. NextSigners is only meaningful on a root rotation.
type RoleSpec struct {
	Name        string
	Version     int
	ExpiresAt   time.Time
	Signers     []string
	NextSigners []string
}

// RoleInfo is the local view of one role.
type RoleInfo struct {
	Name      string
	Version   int
	ExpiresAt time.Time
	Signers   []string
	Threshold int
}

// RefreshResult reports the versions accepted by one refresh.
type RefreshResult struct {
	Accepted    bool
	Versions    map[string]int
	RotatedRoot bool
}

// RolesStats reports refresh counters and the current versions.
type RolesStats struct {
	Accepted int
	Rejected int
	Versions map[string]int
}

type roleState struct {
	version   int
	expiresAt time.Time
	signers   []string
}

// UpdateMetadataRoles owns the local role versions, expiry instants and
// authorized signer sets.
type UpdateMetadataRoles struct {
	cfg         RolesConfig
	now         time.Time
	initialized bool
	roles       map[string]roleState
	accepted    int
	rejected    int
	mu          sync.Mutex
}

// NewUpdateMetadataRoles builds an empty registry with the given thresholds.
func NewUpdateMetadataRoles(cfg RolesConfig) *UpdateMetadataRoles {
	return &UpdateMetadataRoles{cfg: cfg}
}

// Config returns the thresholds and jump bound the registry was built with.
func (u *UpdateMetadataRoles) Config() RolesConfig {
	return u.cfg
}

// SetNow moves the module clock used for expiry checks.
func (u *UpdateMetadataRoles) SetNow(now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.now = now
}

// SeedInitial installs the four roles at their starting versions.
func (u *UpdateMetadataRoles) SeedInitial(root, targets, snapshot, timestamp RoleSpec) error {
	return errNotImplemented
}

// Role returns the local view of one role.
func (u *UpdateMetadataRoles) Role(name string) (RoleInfo, bool) {
	return RoleInfo{}, false
}

// Versions returns the current version of every role.
func (u *UpdateMetadataRoles) Versions() map[string]int {
	return nil
}

// Refresh verifies and applies one submission covering all four roles.
func (u *UpdateMetadataRoles) Refresh(roles []RoleSpec) (RefreshResult, error) {
	return RefreshResult{}, errNotImplemented
}

// SetTrustedSigners replaces the authorized signer set of one role.
func (u *UpdateMetadataRoles) SetTrustedSigners(role string, signers []string) error {
	return errNotImplemented
}

// TrustedSigners returns the authorized signer set of one role.
func (u *UpdateMetadataRoles) TrustedSigners(role string) []string {
	return nil
}

// Stats reports accepted and rejected refreshes plus current versions.
func (u *UpdateMetadataRoles) Stats() RolesStats {
	return RolesStats{}
}

// Snapshot exports role versions, expiry instants, signer sets and counters.
func (u *UpdateMetadataRoles) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (u *UpdateMetadataRoles) Restore(data []byte) error {
	return errNotImplemented
}
