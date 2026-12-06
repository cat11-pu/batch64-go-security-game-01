package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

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

// roleOrder is the fixed order the four roles are seeded and validated in.
var roleOrder = []string{RoleRoot, RoleTargets, RoleSnapshot, RoleTimestamp}

// snapshotKind marks an on-disk snapshot produced by this package.
const snapshotKind = "update-metadata-roles-snapshot-v1"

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
	u.mu.Lock()
	defer u.mu.Unlock()
	thresholds := make(map[string]int, len(u.cfg.Thresholds))
	for role, threshold := range u.cfg.Thresholds {
		thresholds[role] = threshold
	}
	return RolesConfig{Thresholds: thresholds, MaxVersionJump: u.cfg.MaxVersionJump}
}

// SetNow moves the module clock used for expiry checks.
func (u *UpdateMetadataRoles) SetNow(now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.now = now
}

// SeedInitial installs the four roles at their starting versions.
func (u *UpdateMetadataRoles) SeedInitial(root, targets, snapshot, timestamp RoleSpec) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	if u.initialized {
		return ErrAlreadyInitialized
	}

	submitted := []RoleSpec{root, targets, snapshot, timestamp}
	next := make(map[string]roleState, len(roleOrder))
	for index, want := range roleOrder {
		spec := submitted[index]
		if spec.Name != want {
			return ErrInvalidRequest
		}
		if _, exists := next[spec.Name]; exists {
			return ErrInvalidRequest
		}
		threshold, ok := u.cfg.Thresholds[spec.Name]
		if !ok || threshold < 1 {
			return ErrInvalidRequest
		}
		if spec.Version < 1 {
			return ErrInvalidRequest
		}
		if !spec.ExpiresAt.After(u.now) {
			return ErrInvalidRequest
		}
		signers, err := dedupeSigners(spec.Signers)
		if err != nil {
			return ErrInvalidRequest
		}
		if len(signers) < threshold {
			return ErrInvalidRequest
		}
		next[spec.Name] = roleState{
			version:   spec.Version,
			expiresAt: spec.ExpiresAt,
			signers:   signers,
		}
	}

	u.roles = next
	u.initialized = true
	u.accepted = 0
	u.rejected = 0
	return nil
}

// Role returns the local view of one role.
func (u *UpdateMetadataRoles) Role(name string) (RoleInfo, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	state, ok := u.roles[name]
	if !ok {
		return RoleInfo{}, false
	}
	return RoleInfo{
		Name:      name,
		Version:   state.version,
		ExpiresAt: state.expiresAt,
		Signers:   cloneSigners(state.signers),
		Threshold: u.cfg.Thresholds[name],
	}, true
}

// Versions returns the current version of every role.
func (u *UpdateMetadataRoles) Versions() map[string]int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.versionMapLocked()
}

func (u *UpdateMetadataRoles) versionMapLocked() map[string]int {
	versions := make(map[string]int, len(roleOrder))
	for role, state := range u.roles {
		versions[role] = state.version
	}
	return versions
}

// Refresh verifies and applies one submission covering all four roles. Every
// validation runs against a staged copy, so a rejection leaves the local
// versions, expiry instants and signer sets untouched.
func (u *UpdateMetadataRoles) Refresh(roles []RoleSpec) (RefreshResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	if !u.initialized {
		return RefreshResult{}, ErrNotInitialized
	}

	reject := func(err error) (RefreshResult, error) {
		u.rejected++
		return RefreshResult{}, err
	}

	byName := make(map[string]RoleSpec, len(roleOrder))
	for _, spec := range roles {
		if !isKnownRole(spec.Name) {
			return reject(ErrUnknownRole)
		}
		if _, duplicate := byName[spec.Name]; duplicate {
			return reject(ErrRoleDuplicate)
		}
		byName[spec.Name] = spec
	}
	for _, role := range roleOrder {
		if _, ok := byName[role]; !ok {
			return reject(ErrRoleMissing)
		}
	}

	rotatedRoot := false
	rootSpec := byName[RoleRoot]
	var rootNextSigners []string
	if len(rootSpec.NextSigners) > 0 {
		nextSigners, err := dedupeSigners(rootSpec.NextSigners)
		if err != nil {
			return reject(ErrInvalidRequest)
		}
		rootThreshold := u.cfg.Thresholds[RoleRoot]
		if len(nextSigners) < rootThreshold {
			return reject(ErrThresholdNotMet)
		}
		rootNextSigners = nextSigners
		rotatedRoot = true
	}

	uniqueSigners := make(map[string][]string, len(roleOrder))
	for _, role := range roleOrder {
		spec := byName[role]
		threshold := u.cfg.Thresholds[role]

		if !spec.ExpiresAt.After(u.now) {
			return reject(ErrExpired)
		}

		signers, err := dedupeSigners(spec.Signers)
		if err != nil {
			return reject(ErrUnknownSigner)
		}
		authorized := u.roles[role].signers
		if role == RoleRoot && rotatedRoot {
			authorized = append(cloneSigners(authorized), rootNextSigners...)
		}
		for _, signer := range signers {
			if !containsSigner(authorized, signer) {
				return reject(ErrUnknownSigner)
			}
		}
		if len(signers) < threshold {
			return reject(ErrThresholdNotMet)
		}
		uniqueSigners[role] = signers

		if role == RoleRoot && rotatedRoot {
			overlap := 0
			for _, signer := range signers {
				if containsSigner(rootNextSigners, signer) {
					overlap++
				}
			}
			if overlap < threshold {
				return reject(ErrThresholdNotMet)
			}
		}

		current := u.roles[role].version
		if spec.Version < current {
			return reject(ErrVersionRollback)
		}
		if u.cfg.MaxVersionJump > 0 && spec.Version-current > u.cfg.MaxVersionJump {
			return reject(ErrVersionJump)
		}
	}

	snapshotSpec := byName[RoleSnapshot]
	timestampSpec := byName[RoleTimestamp]
	if snapshotSpec.Version != timestampSpec.Version {
		return reject(ErrSnapshotTimestampMismatch)
	}

	next := make(map[string]roleState, len(roleOrder))
	for _, role := range roleOrder {
		state := u.roles[role]
		spec := byName[role]
		state.version = spec.Version
		state.expiresAt = spec.ExpiresAt
		if role == RoleRoot && rotatedRoot {
			state.signers = cloneSigners(rootSpec.NextSigners)
		}
		next[role] = state
	}
	u.roles = next
	u.accepted++

	return RefreshResult{
		Accepted:    true,
		Versions:    u.versionMapLocked(),
		RotatedRoot: rotatedRoot,
	}, nil
}

// SetTrustedSigners replaces the authorized signer set of one role.
func (u *UpdateMetadataRoles) SetTrustedSigners(role string, signers []string) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	if !u.initialized {
		return ErrNotInitialized
	}
	if !isKnownRole(role) {
		return ErrUnknownRole
	}
	clean, err := dedupeSigners(signers)
	if err != nil {
		return ErrInvalidRequest
	}
	if len(clean) < u.cfg.Thresholds[role] {
		return ErrThresholdNotMet
	}
	state := u.roles[role]
	state.signers = clean
	u.roles[role] = state
	return nil
}

// TrustedSigners returns a copy of the authorized signer set of one role.
func (u *UpdateMetadataRoles) TrustedSigners(role string) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	state, ok := u.roles[role]
	if !ok {
		return nil
	}
	return cloneSigners(state.signers)
}

// Stats reports accepted and rejected refreshes plus current versions.
func (u *UpdateMetadataRoles) Stats() RolesStats {
	u.mu.Lock()
	defer u.mu.Unlock()
	return RolesStats{
		Accepted: u.accepted,
		Rejected: u.rejected,
		Versions: u.versionMapLocked(),
	}
}

// persistedRole is one role inside the snapshot envelope.
type persistedRole struct {
	Version   int       `json:"version"`
	ExpiresAt time.Time `json:"expires_at"`
	Signers   []string  `json:"signers"`
}

// snapshotEnvelope is the on-disk representation of the whole registry.
type snapshotEnvelope struct {
	Kind     string                   `json:"kind"`
	Roles    map[string]persistedRole `json:"roles"`
	Accepted int                      `json:"accepted"`
	Rejected int                      `json:"rejected"`
}

// Snapshot exports role versions, expiry instants, signer sets and counters.
func (u *UpdateMetadataRoles) Snapshot() ([]byte, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	if !u.initialized {
		return nil, ErrNotInitialized
	}
	envelope := snapshotEnvelope{
		Kind:     snapshotKind,
		Roles:    make(map[string]persistedRole, len(u.roles)),
		Accepted: u.accepted,
		Rejected: u.rejected,
	}
	for role, state := range u.roles {
		envelope.Roles[role] = persistedRole{
			Version:   state.version,
			ExpiresAt: state.expiresAt,
			Signers:   cloneSigners(state.signers),
		}
	}
	data, err := json.Marshal(&envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole registry state from a snapshot. The receiver's
// own config (thresholds and jump bound) is kept; a bad payload leaves the
// existing state untouched.
func (u *UpdateMetadataRoles) Restore(data []byte) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || envelope.Kind != snapshotKind {
		return ErrBadSnapshot
	}
	if len(envelope.Roles) != len(roleOrder) {
		return ErrBadSnapshot
	}

	restored := make(map[string]roleState, len(roleOrder))
	for _, role := range roleOrder {
		persisted, ok := envelope.Roles[role]
		if !ok || persisted.Version < 1 || persisted.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
		signers, err := dedupeSigners(persisted.Signers)
		if err != nil {
			return ErrBadSnapshot
		}
		restored[role] = roleState{
			version:   persisted.Version,
			expiresAt: persisted.ExpiresAt,
			signers:   signers,
		}
	}

	u.roles = restored
	u.initialized = true
	u.accepted = envelope.Accepted
	u.rejected = envelope.Rejected
	return nil
}

func isKnownRole(role string) bool {
	for _, candidate := range roleOrder {
		if candidate == role {
			return true
		}
	}
	return false
}

// dedupeSigners returns the signer set with duplicates removed. Empty or
// whitespace-only signers are rejected.
func dedupeSigners(signers []string) ([]string, error) {
	seen := make(map[string]struct{}, len(signers))
	clean := make([]string, 0, len(signers))
	for _, signer := range signers {
		if strings.TrimSpace(signer) == "" {
			return nil, ErrInvalidRequest
		}
		if _, ok := seen[signer]; ok {
			continue
		}
		seen[signer] = struct{}{}
		clean = append(clean, signer)
	}
	if len(clean) == 0 {
		return nil, ErrInvalidRequest
	}
	return clean, nil
}

func containsSigner(signers []string, want string) bool {
	for _, signer := range signers {
		if signer == want {
			return true
		}
	}
	return false
}

func cloneSigners(signers []string) []string {
	clone := make([]string, len(signers))
	copy(clone, signers)
	return clone
}
