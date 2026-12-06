package task

import (
	"encoding/json"
	"errors"
	"sort"
)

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

// containerNode is the mutable tree node owned by the router.
type containerNode struct {
	id            string
	parent        *containerNode
	locked        bool
	depth         int
	ownWeight     int
	subtreeWeight int
	items         map[string]Item
	children      map[string]*containerNode
}

// NestedContainerRouter owns the container tree, item loading and path takes.
type NestedContainerRouter struct {
	cfg   ContainerConfig
	root  *containerNode
	nodes map[string]*containerNode
}

// NewNestedContainerRouter builds an empty router with the given budgets.
func NewNestedContainerRouter(cfg ContainerConfig) *NestedContainerRouter {
	return &NestedContainerRouter{
		cfg:   cfg,
		nodes: make(map[string]*containerNode),
	}
}

// Config returns the budgets the router was built with.
func (r *NestedContainerRouter) Config() ContainerConfig {
	return r.cfg
}

func parentIDOf(node *containerNode) string {
	if node == nil || node.parent == nil {
		return ""
	}
	return node.parent.id
}

// AddContainer creates the root container or a child container.
func (r *NestedContainerRouter) AddContainer(parentID, containerID string) error {
	if containerID == "" {
		return ErrInvalidInput
	}

	if parentID == "" {
		if r.root != nil {
			return ErrRootExists
		}
		root := &containerNode{
			id:       containerID,
			depth:    0,
			items:    make(map[string]Item),
			children: make(map[string]*containerNode),
		}
		r.root = root
		r.nodes[containerID] = root
		return nil
	}

	parent, ok := r.nodes[parentID]
	if !ok {
		return ErrContainerNotFound
	}
	if _, exists := r.nodes[containerID]; exists {
		return ErrContainerExists
	}
	depth := parent.depth + 1
	if depth > r.cfg.MaxDepth {
		return ErrDepthBudget
	}

	node := &containerNode{
		id:       containerID,
		parent:   parent,
		depth:    depth,
		items:    make(map[string]Item),
		children: make(map[string]*containerNode),
	}
	parent.children[containerID] = node
	r.nodes[containerID] = node
	return nil
}

// AddItem loads one weighted item directly into a container.
func (r *NestedContainerRouter) AddItem(containerID string, item Item) error {
	target, ok := r.nodes[containerID]
	if !ok {
		return ErrContainerNotFound
	}
	if item.ID == "" {
		return ErrInvalidInput
	}
	if item.Weight <= 0 {
		return ErrInvalidWeight
	}
	if target.locked {
		return ErrLocked
	}
	if _, exists := target.items[item.ID]; exists {
		return ErrItemExists
	}

	weight := item.Weight
	if target.ownWeight+weight > r.cfg.MaxDirectWeight {
		return ErrWeightBudget
	}
	for current := target; current != nil; current = current.parent {
		if current.subtreeWeight+weight > r.cfg.MaxSubtreeWeight {
			return ErrWeightBudget
		}
	}

	target.items[item.ID] = item
	target.ownWeight += weight
	for current := target; current != nil; current = current.parent {
		current.subtreeWeight += weight
	}
	return nil
}

// resolvePath walks path from the unique root toward its last node, verifying
// every root-to-leaf parent-child link. With checkLocks enabled it stops at
// the first locked level and returns ErrLocked without inspecting deeper
// levels.
func (r *NestedContainerRouter) resolvePath(path []string, checkLocks bool) ([]*containerNode, error) {
	if len(path) == 0 {
		return nil, ErrInvalidInput
	}
	if r.root == nil || path[0] != r.root.id {
		return nil, ErrPathInvalid
	}

	chain := make([]*containerNode, 0, len(path))
	current := r.root
	chain = append(chain, current)
	if checkLocks && current.locked {
		return chain, ErrLocked
	}

	for index := 1; index < len(path); index++ {
		next, ok := current.children[path[index]]
		if !ok {
			return nil, ErrPathInvalid
		}
		current = next
		chain = append(chain, current)
		if checkLocks && current.locked {
			return chain, ErrLocked
		}
	}
	return chain, nil
}

// TakeItem removes one item addressed by a root-to-leaf container path.
func (r *NestedContainerRouter) TakeItem(path []string, itemID string) (TakeResult, error) {
	if itemID == "" {
		return TakeResult{}, ErrInvalidInput
	}

	chain, err := r.resolvePath(path, true)
	if err != nil {
		return TakeResult{}, err
	}

	leaf := chain[len(chain)-1]
	item, ok := leaf.items[itemID]
	if !ok {
		return TakeResult{}, ErrItemNotFound
	}

	weight := item.Weight
	delete(leaf.items, itemID)
	leaf.ownWeight -= weight
	for _, level := range chain {
		level.subtreeWeight -= weight
	}

	subtreeWeights := make(map[string]int, len(chain))
	for _, level := range chain {
		subtreeWeights[level.id] = level.subtreeWeight
	}

	return TakeResult{
		Item:           item,
		Path:           append([]string(nil), path...),
		SubtreeWeights: subtreeWeights,
	}, nil
}

// PathWeight returns the subtree weight of the last container on the path.
func (r *NestedContainerRouter) PathWeight(path []string) (int, error) {
	chain, err := r.resolvePath(path, false)
	if err != nil {
		return 0, err
	}
	return chain[len(chain)-1].subtreeWeight, nil
}

// isAncestorOf reports whether ancestor is the candidate itself or an ancestor
// of candidate, by walking the candidate's parent chain.
func isAncestorOf(ancestor, candidate *containerNode) bool {
	for current := candidate; current != nil; current = current.parent {
		if current == ancestor {
			return true
		}
	}
	return false
}

func chainHasLocked(node *containerNode) bool {
	for current := node; current != nil; current = current.parent {
		if current.locked {
			return true
		}
	}
	return false
}

// subtreeHeight returns the maximum edge distance from node to a descendant;
// a leaf container has height zero.
func subtreeHeight(node *containerNode) int {
	height := 0
	for _, child := range node.children {
		if childHeight := subtreeHeight(child) + 1; childHeight > height {
			height = childHeight
		}
	}
	return height
}

func shiftDepth(node *containerNode, delta int) {
	node.depth += delta
	for _, child := range node.children {
		shiftDepth(child, delta)
	}
}

// MoveContainer reparents one container and its whole subtree.
func (r *NestedContainerRouter) MoveContainer(containerID, targetParentID string) error {
	if containerID == "" || targetParentID == "" {
		return ErrInvalidInput
	}

	moved, ok := r.nodes[containerID]
	if !ok {
		return ErrContainerNotFound
	}
	if moved.parent == nil {
		return ErrInvalidMove
	}
	target, ok := r.nodes[targetParentID]
	if !ok {
		return ErrContainerNotFound
	}

	// Ancestor-cycle detection runs before any write: moving onto the node
	// itself or one of its descendants would create a cycle.
	if isAncestorOf(moved, target) {
		return ErrMoveCycle
	}

	// Both parties and every level on their ancestor chains must be unlocked.
	if chainHasLocked(moved) || chainHasLocked(target) {
		return ErrLocked
	}

	newMovedDepth := target.depth + 1
	if newMovedDepth+subtreeHeight(moved) > r.cfg.MaxDepth {
		return ErrDepthBudget
	}

	subtreeWeight := moved.subtreeWeight
	oldParent := moved.parent

	// Detach the whole moved subtree and remove its weight from the old chain.
	delete(oldParent.children, moved.id)
	for current := oldParent; current != nil; current = current.parent {
		current.subtreeWeight -= subtreeWeight
	}

	// Attach the subtree under the target and shift its depth budget.
	moved.parent = target
	target.children[moved.id] = moved
	shiftDepth(moved, newMovedDepth-moved.depth)

	// Add the subtree weight onto the new target chain.
	for current := target; current != nil; current = current.parent {
		current.subtreeWeight += subtreeWeight
	}
	return nil
}

// SetLocked locks or unlocks one container level.
func (r *NestedContainerRouter) SetLocked(containerID string, locked bool) error {
	node, ok := r.nodes[containerID]
	if !ok {
		return ErrContainerNotFound
	}
	node.locked = locked
	return nil
}

// Node returns one container level.
func (r *NestedContainerRouter) Node(containerID string) (ContainerNode, bool) {
	node, ok := r.nodes[containerID]
	if !ok {
		return ContainerNode{}, false
	}
	return ContainerNode{
		ID:            node.id,
		Parent:        parentIDOf(node),
		Locked:        node.locked,
		OwnWeight:     node.ownWeight,
		SubtreeWeight: node.subtreeWeight,
		ItemCount:     len(node.items),
		ChildCount:    len(node.children),
		Depth:         node.depth,
	}, true
}

// Stats reports containers, items, roots, depth and total weight.
func (r *NestedContainerRouter) Stats() ContainerStats {
	stats := ContainerStats{}
	for _, node := range r.nodes {
		stats.Containers++
		stats.Items += len(node.items)
		if node.parent == nil {
			stats.Roots++
		}
		if node.depth > stats.MaxDepth {
			stats.MaxDepth = node.depth
		}
	}
	if r.root != nil {
		stats.TotalWeight = r.root.subtreeWeight
	}
	return stats
}

const snapshotMagic = "gsb/batch64-go-game-dev-08:nested-container-router"

const snapshotVersion = 1

type snapshotItem struct {
	ID     string `json:"id"`
	Weight int    `json:"weight"`
}

type snapshotContainer struct {
	ID            string         `json:"id"`
	ParentID      string         `json:"parentId"`
	Locked        bool           `json:"locked"`
	Depth         int            `json:"depth"`
	OwnWeight     int            `json:"ownWeight"`
	SubtreeWeight int            `json:"subtreeWeight"`
	Items         []snapshotItem `json:"items"`
}

type snapshotEnvelope struct {
	Magic      string              `json:"magic"`
	Version    int                 `json:"version"`
	Containers []snapshotContainer `json:"containers"`
}

// Snapshot exports the whole container tree.
func (r *NestedContainerRouter) Snapshot() ([]byte, error) {
	containerIDs := make([]string, 0, len(r.nodes))
	for id := range r.nodes {
		containerIDs = append(containerIDs, id)
	}
	sort.Strings(containerIDs)

	envelope := snapshotEnvelope{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Containers: make([]snapshotContainer, 0, len(containerIDs)),
	}

	for _, containerID := range containerIDs {
		node := r.nodes[containerID]

		itemIDs := make([]string, 0, len(node.items))
		for itemID := range node.items {
			itemIDs = append(itemIDs, itemID)
		}
		sort.Strings(itemIDs)

		items := make([]snapshotItem, 0, len(itemIDs))
		for _, itemID := range itemIDs {
			item := node.items[itemID]
			items = append(items, snapshotItem{ID: item.ID, Weight: item.Weight})
		}

		envelope.Containers = append(envelope.Containers, snapshotContainer{
			ID:            node.id,
			ParentID:      parentIDOf(node),
			Locked:        node.locked,
			Depth:         node.depth,
			OwnWeight:     node.ownWeight,
			SubtreeWeight: node.subtreeWeight,
			Items:         items,
		})
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole container tree from a snapshot.
func (r *NestedContainerRouter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	if len(envelope.Containers) == 0 {
		r.root = nil
		r.nodes = make(map[string]*containerNode)
		return nil
	}

	nodes := make(map[string]*containerNode, len(envelope.Containers))
	var root *containerNode

	for _, saved := range envelope.Containers {
		if saved.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := nodes[saved.ID]; exists {
			return ErrBadSnapshot
		}

		node := &containerNode{
			id:       saved.ID,
			locked:   saved.Locked,
			depth:    saved.Depth,
			items:    make(map[string]Item, len(saved.Items)),
			children: make(map[string]*containerNode),
		}

		seenItems := make(map[string]struct{}, len(saved.Items))
		var ownWeight int
		for _, savedItem := range saved.Items {
			if savedItem.ID == "" || savedItem.Weight <= 0 {
				return ErrBadSnapshot
			}
			if _, duplicate := seenItems[savedItem.ID]; duplicate {
				return ErrBadSnapshot
			}
			seenItems[savedItem.ID] = struct{}{}
			node.items[savedItem.ID] = Item{ID: savedItem.ID, Weight: savedItem.Weight}
			ownWeight += savedItem.Weight
		}
		node.ownWeight = ownWeight

		nodes[saved.ID] = node
		if saved.ParentID == "" {
			if root != nil {
				return ErrBadSnapshot
			}
			root = node
		}
	}

	if root == nil {
		return ErrBadSnapshot
	}

	for _, saved := range envelope.Containers {
		if saved.ParentID == "" {
			continue
		}
		parent, ok := nodes[saved.ParentID]
		if !ok {
			return ErrBadSnapshot
		}
		node := nodes[saved.ID]
		node.parent = parent
		parent.children[node.id] = node
	}

	visited := make(map[string]bool, len(nodes))
	var walk func(node *containerNode, depth int) int
	walk = func(node *containerNode, depth int) int {
		visited[node.id] = true
		node.depth = depth
		subtreeWeight := node.ownWeight
		for _, child := range node.children {
			subtreeWeight += walk(child, depth+1)
		}
		node.subtreeWeight = subtreeWeight
		return subtreeWeight
	}
	walk(root, 0)

	if len(visited) != len(nodes) {
		return ErrBadSnapshot
	}

	r.root = root
	r.nodes = nodes
	return nil
}
