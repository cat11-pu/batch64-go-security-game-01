package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while building groups and selecting next hops.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrGroupExists     = errors.New("group already exists")
	ErrGroupNotFound   = errors.New("group not found")
	ErrLimitExceeded   = errors.New("limit exceeded")
	ErrNoViableNextHop = errors.New("no viable next hop")
	ErrBadSnapshot     = errors.New("malformed group snapshot")
)

// NextHop is one member of an equal cost multipath group.
type NextHop struct {
	Addr   string
	Weight int
}

// GuardConfig carries group and next hop limits.
type GuardConfig struct {
	MaxNextHops int
	MaxWeight   int
	MaxGroups   int
	SeedLen     int
}

// GroupView is the externally visible state of one group generation.
type GroupView struct {
	GroupID    string
	Generation int
	NextHops   []NextHop
}

// Key is the normalized conversation key used for next hop selection.
type Key struct {
	Src     string
	Dst     string
	SrcPort int
	DstPort int
	Proto   string
}

// Selection reports the next hop chosen for one key.
type Selection struct {
	GroupID    string
	Generation int
	NextHop    NextHop
}

// GuardStats reports group, membership and selection counters.
type GuardStats struct {
	Groups       int
	NextHops     int
	Replacements int
	Selects      int
	Rejected     int
}

// EcmpHashSeedGuard owns equal cost multipath groups, their generation history
// and the secret seeds bound to each generation.
type EcmpHashSeedGuard struct {
	cfg GuardConfig
}

// NewEcmpHashSeedGuard builds an empty guard with the given limits.
func NewEcmpHashSeedGuard(cfg GuardConfig) *EcmpHashSeedGuard {
	return &EcmpHashSeedGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *EcmpHashSeedGuard) Config() GuardConfig {
	return g.cfg
}

// CreateGroup installs a first generation group.
func (g *EcmpHashSeedGuard) CreateGroup(groupID string, hops []NextHop) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// ReplaceGroup replaces the whole next hop set and advances the generation.
func (g *EcmpHashSeedGuard) ReplaceGroup(groupID string, hops []NextHop) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// View returns the current generation of one group without its seed.
func (g *EcmpHashSeedGuard) View(groupID string) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// Select maps one normalized key to a single next hop of the current
// generation.
func (g *EcmpHashSeedGuard) Select(groupID string, key Key) (Selection, error) {
	return Selection{}, errNotImplemented
}

// RemoveGroup drops one group and its generation history.
func (g *EcmpHashSeedGuard) RemoveGroup(groupID string) error {
	return errNotImplemented
}

// Groups returns the current view of every group.
func (g *EcmpHashSeedGuard) Groups() []GroupView {
	return nil
}

// Generation returns the current generation of one group.
func (g *EcmpHashSeedGuard) Generation(groupID string) (int, bool) {
	return 0, false
}

// Stats reports group, membership and selection counters.
func (g *EcmpHashSeedGuard) Stats() GuardStats {
	return GuardStats{}
}

// Snapshot exports the group state without exposing seeds.
func (g *EcmpHashSeedGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the group state from a snapshot.
func (g *EcmpHashSeedGuard) Restore(data []byte) error {
	return errNotImplemented
}
