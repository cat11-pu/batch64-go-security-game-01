package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
)

// Errors reported while resolving paths and admitting derived operations.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrPathNotFound     = errors.New("path not found")
	ErrPathTooDeep      = errors.New("path too deep")
	ErrTableFull        = errors.New("node table full")
	ErrPermissionDenied = errors.New("permission denied")
	ErrNotDirectory     = errors.New("not a directory")
	ErrNotRegular       = errors.New("not a regular file")
	ErrNotReadable      = errors.New("path-only handle is not readable")
	ErrHandleStale      = errors.New("handle identity changed")
	ErrHandleNotFound   = errors.New("handle not found")
	ErrNotOwner         = errors.New("actor is not the node owner")
	ErrNameExists       = errors.New("link name already exists")
	ErrOpBudget         = errors.New("derived operation budget exhausted")
	ErrBadSnapshot      = errors.New("malformed admission snapshot")
)

// Perm carries the permission bits of one node.
type Perm struct {
	Read    bool
	Write   bool
	Execute bool
}

// Node is one entry of the admission node table.
type Node struct {
	Path  string
	Inode uint64
	Dir   bool
	Perm  Perm
	Owner string
}

// Handle is one path-only handle. It stores a path resolution result and the
// inode identity observed when it was opened.
type Handle struct {
	ID         string
	Path       string
	Inode      uint64
	Dir        bool
	DerivedOps int
}

// AdmissionConfig carries node table and derivation limits.
type AdmissionConfig struct {
	MaxNodes      int
	MaxDerivedOps int
	MaxPathDepth  int
}

// AdmissionStats reports node table and admission counters.
type AdmissionStats struct {
	Nodes   int
	Handles int
	Allowed int
	Denied  int
	Stale   int
}

// ReadWriteHandle is the ordinary handle a path-only handle must never become.
type ReadWriteHandle struct {
	HandleID string
	Inode    uint64
}

const (
	snapshotMagic   = "gsb/batch64-go-safety-sys-01/opath-handle-admission"
	snapshotVersion = 1
)

// handleState is the internal mutable state behind one path-only Handle. It
// deliberately caches no permission conclusion: every derived operation
// re-resolves the path in the node table and rechecks the current permission
// bits under the admission lock.
type handleState struct {
	id         string
	path       string
	inode      uint64
	dir        bool
	derivedOps int
}

type snapshotPayload struct {
	Magic   string         `json:"magic"`
	Version int            `json:"version"`
	NextID  uint64         `json:"next_id"`
	Stats   AdmissionStats `json:"stats"`
	Nodes   []Node         `json:"nodes"`
	Handles []Handle       `json:"handles"`
}

// OpathHandleAdmission owns the node table, path-only handles and the
// per-operation permission recheck.
type OpathHandleAdmission struct {
	cfg AdmissionConfig

	mu      sync.Mutex
	nodes   map[string]Node
	handles map[string]*handleState
	nextID  uint64

	allowed int
	denied  int
	stale   int
}

// NewOpathHandleAdmission builds an empty admission table with the given limits.
func NewOpathHandleAdmission(cfg AdmissionConfig) *OpathHandleAdmission {
	return &OpathHandleAdmission{
		cfg:     cfg,
		nodes:   make(map[string]Node),
		handles: make(map[string]*handleState),
	}
}

// Config returns the limits the admission table was built with.
func (a *OpathHandleAdmission) Config() AdmissionConfig {
	return a.cfg
}

// canonicalPath validates and normalizes a caller-supplied virtual path.
// Paths must be absolute and must not contain "." or ".." segments, so a
// lookup can never escape the registered table through traversal.
func canonicalPath(raw string) (string, error) {
	if raw == "" {
		return "", ErrInvalidRequest
	}
	if !strings.HasPrefix(raw, "/") {
		return "", ErrInvalidRequest
	}
	for _, segment := range strings.Split(raw, "/") {
		if segment == "." || segment == ".." {
			return "", ErrInvalidRequest
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		cleaned = "/"
	}
	return cleaned, nil
}

// pathDepth counts the non-root path segments of a canonical absolute path.
func pathDepth(canonical string) int {
	if canonical == "/" {
		return 0
	}
	return strings.Count(canonical, "/")
}

// validSingleSegmentName reports whether name is one plain path component
// suitable for a child or hard-link name.
func validSingleSegmentName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.Contains(name, "/")
}

// PutNode registers or replaces one node.
func (a *OpathHandleAdmission) PutNode(node Node) error {
	canonical, err := canonicalPath(node.Path)
	if err != nil {
		return err
	}
	if node.Inode <= 0 {
		return ErrInvalidRequest
	}
	if node.Owner == "" {
		return ErrInvalidRequest
	}
	node.Path = canonical

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.nodes[canonical]; !exists && len(a.nodes) >= a.cfg.MaxNodes {
		return ErrTableFull
	}
	// Same path plus same inode refreshes the metadata/permission entry; the
	// identity (path + inode + directory flag) is unchanged. A different inode
	// at the same path is a replacement and existing handles go stale.
	a.nodes[canonical] = node
	return nil
}

// RemoveNode removes one node from the table.
func (a *OpathHandleAdmission) RemoveNode(path string) error {
	canonical, err := canonicalPath(path)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.nodes[canonical]; !ok {
		return ErrPathNotFound
	}
	delete(a.nodes, canonical)
	return nil
}

// Resolve returns the current node behind one path.
func (a *OpathHandleAdmission) Resolve(path string) (Node, error) {
	canonical, err := canonicalPath(path)
	if err != nil {
		return Node{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	node, ok := a.nodes[canonical]
	if !ok {
		return Node{}, ErrPathNotFound
	}
	return node, nil
}

// OpenPath opens one path-only handle without granting read or write.
func (a *OpathHandleAdmission) OpenPath(path string) (Handle, error) {
	canonical, err := canonicalPath(path)
	if err != nil {
		return Handle{}, err
	}
	if pathDepth(canonical) > a.cfg.MaxPathDepth {
		return Handle{}, ErrPathTooDeep
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	node, ok := a.nodes[canonical]
	if !ok {
		return Handle{}, ErrPathNotFound
	}
	if err := a.checkAncestorSearchLocked(canonical); err != nil {
		return Handle{}, err
	}

	a.nextID++
	id := fmt.Sprintf("opath-%d", a.nextID)
	handle := &handleState{
		id:    id,
		path:  canonical,
		inode: node.Inode,
		dir:   node.Dir,
	}
	a.handles[id] = handle

	return Handle{
		ID:         id,
		Path:       canonical,
		Inode:      node.Inode,
		Dir:        node.Dir,
		DerivedOps: 0,
	}, nil
}

// checkAncestorSearchLocked verifies that every strict ancestor directory of
// canonical carries the search (Execute) permission. The target itself is not
// inspected: opening a path-only handle never requires read on the target.
// Caller must hold a.mu.
func (a *OpathHandleAdmission) checkAncestorSearchLocked(canonical string) error {
	if root, ok := a.nodes["/"]; ok {
		if !root.Dir || !root.Perm.Execute {
			return ErrPermissionDenied
		}
	}
	for ancestor := path.Dir(canonical); ancestor != "/" && ancestor != "."; ancestor = path.Dir(ancestor) {
		entry, ok := a.nodes[ancestor]
		if !ok {
			return ErrPathNotFound
		}
		if !entry.Dir || !entry.Perm.Execute {
			return ErrPermissionDenied
		}
	}
	return nil
}

// chargeDerivedLocked enforces the per-handle derivation budget and advances
// the accurate derived-operation counter. The check and increment happen in
// the same critical section as the identity/permission admission. Caller must
// hold a.mu.
func (a *OpathHandleAdmission) chargeDerivedLocked(handle *handleState) error {
	if handle.derivedOps >= a.cfg.MaxDerivedOps {
		a.denied++
		return ErrOpBudget
	}
	handle.derivedOps++
	return nil
}

// recheckLocked re-resolves the handle path against the live table and verifies
// the captured identity (inode and directory marker). It never reuses the
// permission conclusion from open time. Caller must hold a.mu.
func (a *OpathHandleAdmission) recheckLocked(handle *handleState) (Node, error) {
	node, ok := a.nodes[handle.path]
	if !ok {
		return Node{}, ErrHandleStale
	}
	if node.Inode != handle.inode || node.Dir != handle.dir {
		return Node{}, ErrHandleStale
	}
	return node, nil
}

func (a *OpathHandleAdmission) recordStale() {
	a.stale++
}

func (a *OpathHandleAdmission) recordDenied() {
	a.denied++
}

func (a *OpathHandleAdmission) recordAllowed() {
	a.allowed++
}

// ChDir admits a change to the directory behind a path-only handle.
func (a *OpathHandleAdmission) ChDir(handleID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	handle := a.handles[handleID]
	if handle == nil {
		a.recordDenied()
		return ErrHandleNotFound
	}
	if err := a.chargeDerivedLocked(handle); err != nil {
		return err
	}

	node, err := a.recheckLocked(handle)
	if err != nil {
		a.recordStale()
		return err
	}
	if !node.Dir {
		a.recordDenied()
		return ErrNotDirectory
	}
	if !node.Perm.Execute {
		a.recordDenied()
		return ErrPermissionDenied
	}

	a.recordAllowed()
	return nil
}

// OpenChild admits opening one child of a path-only directory handle.
func (a *OpathHandleAdmission) OpenChild(handleID, name string, wantRead bool) (Handle, error) {
	if !validSingleSegmentName(name) {
		return Handle{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	handle := a.handles[handleID]
	if handle == nil {
		a.recordDenied()
		return Handle{}, ErrHandleNotFound
	}
	if err := a.chargeDerivedLocked(handle); err != nil {
		return Handle{}, err
	}

	directory, err := a.recheckLocked(handle)
	if err != nil {
		a.recordStale()
		return Handle{}, err
	}
	if !directory.Dir {
		a.recordDenied()
		return Handle{}, ErrNotDirectory
	}
	if !directory.Perm.Execute {
		a.recordDenied()
		return Handle{}, ErrPermissionDenied
	}

	childPath := path.Join(handle.path, name)
	if pathDepth(childPath) > a.cfg.MaxPathDepth {
		a.recordDenied()
		return Handle{}, ErrPathTooDeep
	}

	child, ok := a.nodes[childPath]
	if !ok {
		a.recordDenied()
		return Handle{}, ErrPathNotFound
	}
	if wantRead && !child.Perm.Read {
		a.recordDenied()
		return Handle{}, ErrPermissionDenied
	}

	a.nextID++
	id := fmt.Sprintf("opath-%d", a.nextID)
	childHandle := &handleState{
		id:    id,
		path:  childPath,
		inode: child.Inode,
		dir:   child.Dir,
	}
	a.handles[id] = childHandle

	a.recordAllowed()
	return Handle{
		ID:         id,
		Path:       childPath,
		Inode:      child.Inode,
		Dir:        child.Dir,
		DerivedOps: 0,
	}, nil
}

// Exec admits executing the file behind a path-only handle.
func (a *OpathHandleAdmission) Exec(handleID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	handle := a.handles[handleID]
	if handle == nil {
		a.recordDenied()
		return ErrHandleNotFound
	}
	if err := a.chargeDerivedLocked(handle); err != nil {
		return err
	}

	node, err := a.recheckLocked(handle)
	if err != nil {
		a.recordStale()
		return err
	}
	if node.Dir {
		a.recordDenied()
		return ErrNotRegular
	}
	if !node.Perm.Execute {
		a.recordDenied()
		return ErrPermissionDenied
	}

	a.recordAllowed()
	return nil
}

// Link admits creating one hard link from a path-only source handle into a
// path-only target directory handle. The source identity, target identity,
// ownership and target write permission are all rechecked in one atomic step.
func (a *OpathHandleAdmission) Link(actor, handleID, targetDirHandleID, linkName string) error {
	if !validSingleSegmentName(linkName) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	source := a.handles[handleID]
	if source == nil {
		a.recordDenied()
		return ErrHandleNotFound
	}
	target := a.handles[targetDirHandleID]
	if target == nil {
		a.recordDenied()
		return ErrHandleNotFound
	}
	if err := a.chargeDerivedLocked(source); err != nil {
		return err
	}

	sourceNode, err := a.recheckLocked(source)
	if err != nil {
		a.recordStale()
		return err
	}
	targetNode, err := a.recheckLocked(target)
	if err != nil {
		a.recordStale()
		return err
	}

	if actor != sourceNode.Owner {
		a.recordDenied()
		return ErrNotOwner
	}
	if sourceNode.Dir {
		a.recordDenied()
		return ErrNotRegular
	}
	if !targetNode.Dir {
		a.recordDenied()
		return ErrNotDirectory
	}
	if !targetNode.Perm.Write {
		a.recordDenied()
		return ErrPermissionDenied
	}

	linkPath := path.Join(target.path, linkName)
	if _, exists := a.nodes[linkPath]; exists {
		a.recordDenied()
		return ErrNameExists
	}
	if len(a.nodes) >= a.cfg.MaxNodes {
		a.recordDenied()
		return ErrTableFull
	}

	// A hard link is a second path entry referencing the same inode. The new
	// entry inherits the inode metadata (permissions and owner).
	a.nodes[linkPath] = Node{
		Path:  linkPath,
		Inode: sourceNode.Inode,
		Dir:   false,
		Perm:  sourceNode.Perm,
		Owner: sourceNode.Owner,
	}

	a.recordAllowed()
	return nil
}

// Read always rejects a read through a path-only handle.
func (a *OpathHandleAdmission) Read(handleID string) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.handles[handleID]; !ok {
		a.recordDenied()
		return nil, ErrHandleNotFound
	}
	a.recordDenied()
	return nil, ErrNotReadable
}

// BindReadWrite always rejects promoting a path-only handle to read/write.
func (a *OpathHandleAdmission) BindReadWrite(handleID string) (ReadWriteHandle, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.handles[handleID]; !ok {
		a.recordDenied()
		return ReadWriteHandle{}, ErrHandleNotFound
	}
	a.recordDenied()
	return ReadWriteHandle{}, ErrNotReadable
}

// Stats reports node table and admission counters.
func (a *OpathHandleAdmission) Stats() AdmissionStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	return AdmissionStats{
		Nodes:   len(a.nodes),
		Handles: len(a.handles),
		Allowed: a.allowed,
		Denied:  a.denied,
		Stale:   a.stale,
	}
}

// Snapshot exports the node table, handle identities, per-handle derivation
// counts and admission counters.
func (a *OpathHandleAdmission) Snapshot() ([]byte, error) {
	a.mu.Lock()
	payload := snapshotPayload{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		NextID:  a.nextID,
		Stats: AdmissionStats{
			Nodes:   len(a.nodes),
			Handles: len(a.handles),
			Allowed: a.allowed,
			Denied:  a.denied,
			Stale:   a.stale,
		},
		Nodes:   make([]Node, 0, len(a.nodes)),
		Handles: make([]Handle, 0, len(a.handles)),
	}
	for _, node := range a.nodes {
		payload.Nodes = append(payload.Nodes, node)
	}
	for _, handle := range a.handles {
		payload.Handles = append(payload.Handles, Handle{
			ID:         handle.id,
			Path:       handle.path,
			Inode:      handle.inode,
			Dir:        handle.dir,
			DerivedOps: handle.derivedOps,
		})
	}
	a.mu.Unlock()

	sort.Slice(payload.Nodes, func(i, j int) bool { return payload.Nodes[i].Path < payload.Nodes[j].Path })
	sort.Slice(payload.Handles, func(i, j int) bool { return payload.Handles[i].ID < payload.Handles[j].ID })

	data, err := json.MarshalIndent(&payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the node table and handle state from a snapshot. The payload
// is fully decoded and validated before any live state is touched, so a
// malformed snapshot returns ErrBadSnapshot and leaves the admission intact.
func (a *OpathHandleAdmission) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	nodes := make(map[string]Node, len(payload.Nodes))
	for _, node := range payload.Nodes {
		canonical, err := canonicalPath(node.Path)
		if err != nil || node.Inode <= 0 || node.Owner == "" {
			return ErrBadSnapshot
		}
		node.Path = canonical
		if _, dup := nodes[canonical]; dup {
			return ErrBadSnapshot
		}
		nodes[canonical] = node
	}

	handles := make(map[string]*handleState, len(payload.Handles))
	nextID := payload.NextID
	for _, handle := range payload.Handles {
		if handle.ID == "" {
			return ErrBadSnapshot
		}
		if _, dup := handles[handle.ID]; dup {
			return ErrBadSnapshot
		}
		canonical, err := canonicalPath(handle.Path)
		if err != nil || handle.Inode <= 0 {
			return ErrBadSnapshot
		}
		handles[handle.ID] = &handleState{
			id:         handle.ID,
			path:       canonical,
			inode:      handle.Inode,
			dir:        handle.Dir,
			derivedOps: handle.DerivedOps,
		}
	}

	a.mu.Lock()
	a.nodes = nodes
	a.handles = handles
	a.nextID = nextID
	a.allowed = payload.Stats.Allowed
	a.denied = payload.Stats.Denied
	a.stale = payload.Stats.Stale
	a.mu.Unlock()

	return nil
}
