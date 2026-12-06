package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Errors reported while building and locking the mount tree of one or more
// user namespaces.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrNamespaceExists   = errors.New("namespace already exists")
	ErrNamespaceNotFound = errors.New("namespace not found")
	ErrCycle             = errors.New("namespace or mount cycle")
	ErrMountExists       = errors.New("mount already exists")
	ErrMountNotFound     = errors.New("mount not found")
	ErrLockedMount       = errors.New("mount carries lock flags")
	ErrLockIrremovable   = errors.New("lock flags cannot be removed")
	ErrNotLocked         = errors.New("mount has no lock flags")
	ErrDepthBudget       = errors.New("mount depth budget exhausted")
	ErrLockBudget        = errors.New("lock flag budget exhausted")
	ErrBindBudget        = errors.New("bind layer budget exhausted")
	ErrBadSnapshot       = errors.New("malformed mount snapshot")
)

// MountConfig carries the bounds enforced on the mount tree. A non-positive
// field is rejected when the guard is used.
type MountConfig struct {
	MaxDepth         int
	MaxLocksPerMount int
	MaxBindLayers    int
}

// MountLocks is the locked flag set of one mount point.
type MountLocks struct {
	Namespace string
	Mount     string
	Flags     []string
}

// MountInfo describes one mount point inside a namespace.
type MountInfo struct {
	Namespace string
	Mount     string
	Parent    string
	Depth     int
	Flags     []string
}

// MountStats reports the current occupancy of all namespaces.
type MountStats struct {
	Namespaces   int
	Mounts       int
	LockedMounts int
	LockFlags    int
	MaxDepth     int
}

type mountNode struct {
	id        string
	parent    string
	depth     int
	flags     map[string]struct{}
	bindLayer int
}

type namespaceState struct {
	id     string
	parent string
	mounts map[string]*mountNode
}

// LockedMountInheritance owns namespaces, their mount trees and the locked
// flag sets that may never shrink.
type LockedMountInheritance struct {
	cfg        MountConfig
	mu         sync.Mutex
	namespaces map[string]*namespaceState
}

const snapshotFormat = "gsb.locked-mount-inheritance.v1"

type snapshotFile struct {
	Format     string              `json:"format"`
	Namespaces []snapshotNamespace `json:"namespaces"`
}

type snapshotNamespace struct {
	ID     string          `json:"id"`
	Parent string          `json:"parent"`
	Mounts []snapshotMount `json:"mounts"`
}

type snapshotMount struct {
	ID        string   `json:"id"`
	Parent    string   `json:"parent"`
	Depth     int      `json:"depth"`
	Flags     []string `json:"flags"`
	BindLayer int      `json:"bind_layer"`
}

// NewLockedMountInheritance builds an empty guard with the given bounds.
func NewLockedMountInheritance(cfg MountConfig) *LockedMountInheritance {
	return &LockedMountInheritance{
		cfg:        cfg,
		namespaces: make(map[string]*namespaceState),
	}
}

// Config returns the bounds the guard was built with.
func (m *LockedMountInheritance) Config() MountConfig {
	return m.cfg
}

func (m *LockedMountInheritance) configValid() bool {
	return m.cfg.MaxDepth > 0 &&
		m.cfg.MaxLocksPerMount > 0 &&
		m.cfg.MaxBindLayers > 0
}

func validLockFlags(flags []string) ([]string, error) {
	if len(flags) == 0 {
		return nil, ErrInvalidRequest
	}

	set := make(map[string]struct{}, len(flags))
	for _, flag := range flags {
		if flag == "" || strings.IndexFunc(flag, unicode.IsSpace) >= 0 {
			return nil, ErrInvalidRequest
		}
		set[flag] = struct{}{}
	}

	normalized := make([]string, 0, len(set))
	for flag := range set {
		normalized = append(normalized, flag)
	}
	sort.Strings(normalized)
	return normalized, nil
}

func sortedFlags(flags map[string]struct{}) []string {
	if len(flags) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(flags))
	for flag := range flags {
		out = append(out, flag)
	}
	sort.Strings(out)
	return out
}

func cloneFlags(flags map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(flags))
	for flag := range flags {
		out[flag] = struct{}{}
	}
	return out
}

func (m *LockedMountInheritance) namespaceChainHasCycle(ns *namespaceState, all map[string]*namespaceState) bool {
	seen := make(map[string]struct{})
	current := ns
	for current != nil {
		if _, exists := seen[current.id]; exists {
			return true
		}
		seen[current.id] = struct{}{}
		if current.parent == "" {
			return false
		}
		current = all[current.parent]
	}
	return false
}

func cloneNamespace(parent *namespaceState, nsID string) *namespaceState {
	cloned := &namespaceState{
		id:     nsID,
		parent: parent.id,
		mounts: make(map[string]*mountNode, len(parent.mounts)),
	}
	for id, mount := range parent.mounts {
		cloned.mounts[id] = &mountNode{
			id:        mount.id,
			parent:    mount.parent,
			depth:     mount.depth,
			flags:     cloneFlags(mount.flags),
			bindLayer: mount.bindLayer,
		}
	}
	return cloned
}

func subtree(root *mountNode, mounts map[string]*mountNode) []*mountNode {
	out := make([]*mountNode, 0)
	stack := []*mountNode{root}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		out = append(out, node)
		children := make([]string, 0)
		for id, candidate := range mounts {
			if candidate.parent == node.id {
				children = append(children, id)
			}
		}
		sort.Strings(children)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, mounts[children[i]])
		}
	}
	return out
}

func subtreeHasLocks(root *mountNode, mounts map[string]*mountNode) bool {
	for _, node := range subtree(root, mounts) {
		if len(node.flags) > 0 {
			return true
		}
	}
	return false
}

// CreateNamespace registers a namespace. An empty parentID creates a root
// namespace; a non-empty parentID clones the whole parent mount tree.
func (m *LockedMountInheritance) CreateNamespace(nsID, parentID string) error {
	if !m.configValid() {
		return ErrInvalidRequest
	}
	if nsID == "" {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.namespaces[nsID]; exists {
		return ErrNamespaceExists
	}
	if parentID == nsID {
		return ErrCycle
	}

	if parentID == "" {
		m.namespaces[nsID] = &namespaceState{
			id:     nsID,
			mounts: make(map[string]*mountNode),
		}
		return nil
	}

	parent, exists := m.namespaces[parentID]
	if !exists {
		return ErrNamespaceNotFound
	}
	if m.namespaceChainHasCycle(parent, m.namespaces) {
		return ErrCycle
	}

	// Build the complete clone before publishing it. A concurrent reader can
	// therefore observe either no namespace or the fully cloned tree.
	m.namespaces[nsID] = cloneNamespace(parent, nsID)
	return nil
}

// Mount adds a mount point below parentMountID, or as a root mount when
// parentMountID is empty.
func (m *LockedMountInheritance) Mount(nsID, mountID, parentMountID string) error {
	if !m.configValid() {
		return ErrInvalidRequest
	}
	if mountID == "" {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return ErrNamespaceNotFound
	}
	if _, exists := ns.mounts[mountID]; exists {
		return ErrMountExists
	}

	depth := 1
	if parentMountID != "" {
		parent, exists := ns.mounts[parentMountID]
		if !exists {
			return ErrMountNotFound
		}
		depth = parent.depth + 1
	}
	if depth > m.cfg.MaxDepth {
		return ErrDepthBudget
	}

	ns.mounts[mountID] = &mountNode{
		id:     mountID,
		parent: parentMountID,
		depth:  depth,
		flags:  make(map[string]struct{}),
	}
	return nil
}

// Lock adds lock flags to a mount and returns the sorted flag set.
func (m *LockedMountInheritance) Lock(nsID, mountID string, flags []string) ([]string, error) {
	if !m.configValid() {
		return nil, ErrInvalidRequest
	}
	normalized, err := validLockFlags(flags)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return nil, ErrNamespaceNotFound
	}
	mount, exists := ns.mounts[mountID]
	if !exists {
		return nil, ErrMountNotFound
	}

	combined := cloneFlags(mount.flags)
	for _, flag := range normalized {
		combined[flag] = struct{}{}
	}
	if len(combined) > m.cfg.MaxLocksPerMount {
		return nil, ErrLockBudget
	}
	mount.flags = combined
	return sortedFlags(mount.flags), nil
}

// Unlock must reject every removal because lock flags never shrink.
func (m *LockedMountInheritance) Unlock(nsID, mountID string, flags []string) error {
	if !m.configValid() {
		return ErrInvalidRequest
	}
	if _, err := validLockFlags(flags); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return ErrNamespaceNotFound
	}
	mount, exists := ns.mounts[mountID]
	if !exists {
		return ErrMountNotFound
	}
	if len(mount.flags) == 0 {
		return ErrNotLocked
	}
	return ErrLockIrremovable
}

type bindCopy struct {
	source *mountNode
	id     string
	parent string
	depth  int
}

func collectBindCopies(source *mountNode, mounts map[string]*mountNode, newID, parentID string,
	baseDepth, maxDepth, maxBind int, recursive bool) ([]bindCopy, error) {

	copies := make([]bindCopy, 0)
	type pending struct {
		source *mountNode
		id     string
		parent string
		depth  int
	}
	queue := []pending{{source: source, id: newID, parent: parentID, depth: baseDepth}}
	seen := make(map[string]struct{})

	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]

		if _, exists := seen[item.id]; exists {
			return nil, ErrMountExists
		}
		seen[item.id] = struct{}{}
		if item.depth > maxDepth {
			return nil, ErrDepthBudget
		}
		if item.source.bindLayer+1 > maxBind {
			return nil, ErrBindBudget
		}
		copies = append(copies, bindCopy{
			source: item.source,
			id:     item.id,
			parent: item.parent,
			depth:  item.depth,
		})

		if !recursive {
			continue
		}
		children := make([]string, 0)
		for id, candidate := range mounts {
			if candidate.parent == item.source.id {
				children = append(children, id)
			}
		}
		sort.Strings(children)
		for _, childID := range children {
			child := mounts[childID]
			queue = append(queue, pending{
				source: child,
				id:     item.id + "/" + child.id,
				parent: item.id,
				depth:  item.depth + 1,
			})
		}
	}
	return copies, nil
}

// BindMount creates mountID from sourceMountID and inherits its lock flags.
// A recursive bind also copies the source subtree.
func (m *LockedMountInheritance) BindMount(nsID, mountID, sourceMountID, parentMountID string, recursive bool) error {
	if !m.configValid() {
		return ErrInvalidRequest
	}
	if mountID == "" || sourceMountID == "" {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return ErrNamespaceNotFound
	}
	if _, exists := ns.mounts[mountID]; exists {
		return ErrMountExists
	}
	source, exists := ns.mounts[sourceMountID]
	if !exists {
		return ErrMountNotFound
	}

	baseDepth := 1
	if parentMountID != "" {
		parent, exists := ns.mounts[parentMountID]
		if !exists {
			return ErrMountNotFound
		}
		baseDepth = parent.depth + 1
	}

	copies, err := collectBindCopies(
		source,
		ns.mounts,
		mountID,
		parentMountID,
		baseDepth,
		m.cfg.MaxDepth,
		m.cfg.MaxBindLayers,
		recursive,
	)
	if err != nil {
		return err
	}

	newMounts := make(map[string]*mountNode, len(copies))
	for _, copy := range copies {
		if _, exists := ns.mounts[copy.id]; exists {
			return ErrMountExists
		}
		if _, exists := newMounts[copy.id]; exists {
			return ErrMountExists
		}
		newMounts[copy.id] = &mountNode{
			id:        copy.id,
			parent:    copy.parent,
			depth:     copy.depth,
			flags:     cloneFlags(copy.source.flags),
			bindLayer: copy.source.bindLayer + 1,
		}
	}
	for id, mount := range newMounts {
		ns.mounts[id] = mount
	}
	return nil
}

// MoveMount moves a mount below a new parent and returns the new depth.
func (m *LockedMountInheritance) MoveMount(nsID, mountID, newParentID string) (int, error) {
	if !m.configValid() {
		return 0, ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return 0, ErrNamespaceNotFound
	}
	root, exists := ns.mounts[mountID]
	if !exists {
		return 0, ErrMountNotFound
	}

	newDepth := 1
	if newParentID != "" {
		if _, exists := ns.mounts[newParentID]; !exists {
			return 0, ErrMountNotFound
		}
		for current := newParentID; current != ""; {
			if current == mountID {
				return 0, ErrCycle
			}
			current = ns.mounts[current].parent
		}
		newDepth = ns.mounts[newParentID].depth + 1
	}
	if subtreeHasLocks(root, ns.mounts) {
		return 0, ErrLockedMount
	}

	nodes := subtree(root, ns.mounts)
	oldRootDepth := root.depth
	relativeMax := 0
	for _, node := range nodes {
		if relative := node.depth - oldRootDepth; relative > relativeMax {
			relativeMax = relative
		}
	}
	if newDepth+relativeMax > m.cfg.MaxDepth {
		return 0, ErrDepthBudget
	}

	root.parent = newParentID
	root.depth = newDepth
	for _, node := range nodes {
		if node == root {
			continue
		}
		node.depth = newDepth + node.depth - oldRootDepth
	}
	return newDepth, nil
}

// Unmount removes a mount and its subtree.
func (m *LockedMountInheritance) Unmount(nsID, mountID string) error {
	if !m.configValid() {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return ErrNamespaceNotFound
	}
	root, exists := ns.mounts[mountID]
	if !exists {
		return ErrMountNotFound
	}
	if subtreeHasLocks(root, ns.mounts) {
		return ErrLockedMount
	}
	for _, node := range subtree(root, ns.mounts) {
		delete(ns.mounts, node.id)
	}
	return nil
}

// Locks returns the locked flag set of one mount.
func (m *LockedMountInheritance) Locks(nsID, mountID string) (MountLocks, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return MountLocks{}, false
	}
	mount, exists := ns.mounts[mountID]
	if !exists {
		return MountLocks{}, false
	}
	return MountLocks{
		Namespace: nsID,
		Mount:     mountID,
		Flags:     sortedFlags(mount.flags),
	}, true
}

// Mounts returns every mount of one namespace.
func (m *LockedMountInheritance) Mounts(nsID string) []MountInfo {
	m.mu.Lock()
	defer m.mu.Unlock()

	ns, exists := m.namespaces[nsID]
	if !exists {
		return nil
	}
	ids := make([]string, 0, len(ns.mounts))
	for id := range ns.mounts {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	out := make([]MountInfo, 0, len(ids))
	for _, id := range ids {
		mount := ns.mounts[id]
		out = append(out, MountInfo{
			Namespace: nsID,
			Mount:     id,
			Parent:    mount.parent,
			Depth:     mount.depth,
			Flags:     sortedFlags(mount.flags),
		})
	}
	return out
}

// Stats reports namespaces, mounts, locked mounts, flags and maximum depth.
func (m *LockedMountInheritance) Stats() MountStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := MountStats{Namespaces: len(m.namespaces)}
	for _, ns := range m.namespaces {
		for _, mount := range ns.mounts {
			stats.Mounts++
			stats.LockFlags += len(mount.flags)
			if len(mount.flags) > 0 {
				stats.LockedMounts++
			}
			if mount.depth > stats.MaxDepth {
				stats.MaxDepth = mount.depth
			}
		}
	}
	return stats
}

// Snapshot exports namespaces, mount trees and locked flag sets.
func (m *LockedMountInheritance) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := snapshotFile{
		Format:     snapshotFormat,
		Namespaces: make([]snapshotNamespace, 0, len(m.namespaces)),
	}
	for _, ns := range m.namespaces {
		ids := make([]string, 0, len(ns.mounts))
		for id := range ns.mounts {
			ids = append(ids, id)
		}
		sort.Strings(ids)

		mounts := make([]snapshotMount, 0, len(ids))
		for _, id := range ids {
			mount := ns.mounts[id]
			mounts = append(mounts, snapshotMount{
				ID:        mount.id,
				Parent:    mount.parent,
				Depth:     mount.depth,
				Flags:     sortedFlags(mount.flags),
				BindLayer: mount.bindLayer,
			})
		}
		snapshot.Namespaces = append(snapshot.Namespaces, snapshotNamespace{
			ID:     ns.id,
			Parent: ns.parent,
			Mounts: mounts,
		})
	}
	sort.Slice(snapshot.Namespaces, func(i, j int) bool {
		return snapshot.Namespaces[i].ID < snapshot.Namespaces[j].ID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func validateNamespaceGraph(namespaces map[string]*namespaceState) error {
	for _, ns := range namespaces {
		seen := make(map[string]struct{})
		for current := ns; current != nil; {
			if _, exists := seen[current.id]; exists {
				return ErrCycle
			}
			seen[current.id] = struct{}{}
			if current.parent == "" {
				break
			}
			parent, exists := namespaces[current.parent]
			if !exists {
				return ErrBadSnapshot
			}
			current = parent
		}
	}
	return nil
}

func validateMountGraph(ns *namespaceState) error {
	for _, mount := range ns.mounts {
		seen := make(map[string]struct{})
		for current := mount; current != nil; {
			if _, exists := seen[current.id]; exists {
				return ErrCycle
			}
			seen[current.id] = struct{}{}
			if current.parent == "" {
				break
			}
			parent, exists := ns.mounts[current.parent]
			if !exists {
				return ErrBadSnapshot
			}
			current = parent
		}
	}
	return nil
}

func decodeSnapshot(data []byte, cfg MountConfig) (map[string]*namespaceState, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot snapshotFile
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat {
		return nil, ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadSnapshot
	}

	namespaces := make(map[string]*namespaceState, len(snapshot.Namespaces))
	for _, savedNS := range snapshot.Namespaces {
		if savedNS.ID == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := namespaces[savedNS.ID]; exists {
			return nil, ErrBadSnapshot
		}
		namespaces[savedNS.ID] = &namespaceState{
			id:     savedNS.ID,
			parent: savedNS.Parent,
			mounts: make(map[string]*mountNode, len(savedNS.Mounts)),
		}
	}

	for _, savedNS := range snapshot.Namespaces {
		ns := namespaces[savedNS.ID]
		for _, savedMount := range savedNS.Mounts {
			if savedMount.ID == "" {
				return nil, ErrBadSnapshot
			}
			if _, exists := ns.mounts[savedMount.ID]; exists {
				return nil, ErrBadSnapshot
			}
			normalized, err := normalizeSnapshotFlags(savedMount.Flags)
			if err != nil {
				return nil, ErrBadSnapshot
			}
			if len(normalized) > cfg.MaxLocksPerMount {
				return nil, ErrLockBudget
			}
			if savedMount.BindLayer < 0 || savedMount.BindLayer > cfg.MaxBindLayers {
				return nil, ErrBindBudget
			}
			ns.mounts[savedMount.ID] = &mountNode{
				id:        savedMount.ID,
				parent:    savedMount.Parent,
				flags:     normalized,
				bindLayer: savedMount.BindLayer,
			}
		}
	}

	if err := validateNamespaceGraph(namespaces); err != nil {
		return nil, err
	}
	for _, ns := range namespaces {
		if err := validateMountGraph(ns); err != nil {
			return nil, err
		}
		for _, mount := range ns.mounts {
			depth, err := mountDepth(mount, ns.mounts)
			if err != nil {
				return nil, err
			}
			if depth > cfg.MaxDepth {
				return nil, ErrDepthBudget
			}
			mount.depth = depth
		}
	}
	return namespaces, nil
}

func normalizeSnapshotFlags(flags []string) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(flags))
	for _, flag := range flags {
		if flag == "" || strings.IndexFunc(flag, unicode.IsSpace) >= 0 {
			return nil, ErrBadSnapshot
		}
		out[flag] = struct{}{}
	}
	return out, nil
}

func mountDepth(mount *mountNode, mounts map[string]*mountNode) (int, error) {
	depth := 1
	for current := mount; current.parent != ""; {
		parent, exists := mounts[current.parent]
		if !exists {
			return 0, ErrBadSnapshot
		}
		depth++
		current = parent
	}
	return depth, nil
}

// Restore replaces the whole state from a snapshot. Lock flags from the
// current state that still have a corresponding mount are retained, so a
// successful restore can never make the locked flag set shrink.
func (m *LockedMountInheritance) Restore(data []byte) error {
	if !m.configValid() {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	namespaces, err := decodeSnapshot(data, m.cfg)
	if err != nil {
		return err
	}

	for nsID, currentNS := range m.namespaces {
		restoredNS, exists := namespaces[nsID]
		if !exists {
			for _, mount := range currentNS.mounts {
				if len(mount.flags) > 0 {
					return ErrLockIrremovable
				}
			}
			continue
		}
		for mountID, currentMount := range currentNS.mounts {
			if len(currentMount.flags) == 0 {
				continue
			}
			restoredMount, exists := restoredNS.mounts[mountID]
			if !exists {
				return ErrLockIrremovable
			}
			combined := cloneFlags(restoredMount.flags)
			for flag := range currentMount.flags {
				combined[flag] = struct{}{}
			}
			if len(combined) > m.cfg.MaxLocksPerMount {
				return ErrLockBudget
			}
			restoredMount.flags = combined
		}
	}

	m.namespaces = namespaces
	return nil
}
