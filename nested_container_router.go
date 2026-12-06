package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while building the container tree, loading items, taking
// them by path, locking levels and moving containers.
var (
	ErrInvalidInput      = errors.New("invalid input")
	ErrRootExists        = errors.New("root container already exists")
	ErrContainerExists   = errors.New("container already exists")
	ErrContainerNotFound = errors.New("container not found")
	ErrDepthBudget       = errors.New("nesting depth budget exhausted")
	ErrInvalidWeight     = errors.New("invalid item weight")
	ErrWeightBudget      = errors.New("weight budget exhausted")
	ErrLocked            = errors.New("container level locked")
	ErrPathInvalid       = errors.New("container path invalid")
	ErrItemNotFound      = errors.New("item not found")
	ErrItemExists        = errors.New("item already in container")
	ErrMoveCycle         = errors.New("cannot move container into its own subtree")
	ErrInvalidMove       = errors.New("invalid container move")
	ErrBadSnapshot       = errors.New("malformed container snapshot")
)

// Item is one weighted object loaded directly into a container.
type Item struct {
	ID     string
	Weight int
}

// ContainerConfig carries the nesting depth and weight budgets.
type ContainerConfig struct {
	MaxDepth         int
	MaxDirectWeight  int
	MaxSubtreeWeight int
}

// ContainerNode is the observable snapshot of one container level.
type ContainerNode struct {
	ID            string
	Parent        string
	Locked        bool
	OwnWeight     int
	SubtreeWeight int
	ItemCount     int
	ChildCount    int
	Depth         int
}

// TakeResult reports one successful path take.
type TakeResult struct {
	Item           Item
	Path           []string
	SubtreeWeights map[string]int
}

// ContainerStats reports the current tree occupancy.
type ContainerStats struct {
	Containers  int
	Items       int
	Roots       int
	MaxDepth    int
	TotalWeight int
}

// NestedContainerRouter owns the container tree, item loading and path takes.
type NestedContainerRouter struct {
	cfg ContainerConfig
}

// NewNestedContainerRouter builds an empty router with the given budgets.
func NewNestedContainerRouter(cfg ContainerConfig) *NestedContainerRouter {
	return &NestedContainerRouter{cfg: cfg}
}

// Config returns the budgets the router was built with.
func (r *NestedContainerRouter) Config() ContainerConfig {
	return r.cfg
}

// AddContainer creates the root container or a child container.
func (r *NestedContainerRouter) AddContainer(parentID, containerID string) error {
	return errNotImplemented
}

// AddItem loads one weighted item directly into a container.
func (r *NestedContainerRouter) AddItem(containerID string, item Item) error {
	return errNotImplemented
}

// TakeItem removes one item addressed by a root-to-leaf container path.
func (r *NestedContainerRouter) TakeItem(path []string, itemID string) (TakeResult, error) {
	return TakeResult{}, errNotImplemented
}

// MoveContainer reparents one container and its whole subtree.
func (r *NestedContainerRouter) MoveContainer(containerID, targetParentID string) error {
	return errNotImplemented
}

// SetLocked locks or unlocks one container level.
func (r *NestedContainerRouter) SetLocked(containerID string, locked bool) error {
	return errNotImplemented
}

// Node returns one container level.
func (r *NestedContainerRouter) Node(containerID string) (ContainerNode, bool) {
	return ContainerNode{}, false
}

// PathWeight returns the subtree weight of the last container on the path.
func (r *NestedContainerRouter) PathWeight(path []string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports containers, items, roots, depth and total weight.
func (r *NestedContainerRouter) Stats() ContainerStats {
	return ContainerStats{}
}

// Snapshot exports the whole container tree.
func (r *NestedContainerRouter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole container tree from a snapshot.
func (r *NestedContainerRouter) Restore(data []byte) error {
	return errNotImplemented
}
