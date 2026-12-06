package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// LockedMountInheritance owns namespaces, their mount trees and the locked
// flag sets that may never shrink.
type LockedMountInheritance struct {
	cfg MountConfig
	mu  sync.Mutex
}

// NewLockedMountInheritance builds an empty guard with the given bounds.
func NewLockedMountInheritance(cfg MountConfig) *LockedMountInheritance {
	return &LockedMountInheritance{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (m *LockedMountInheritance) Config() MountConfig {
	return m.cfg
}

// CreateNamespace registers a namespace. An empty parentID creates a root
// namespace; a non-empty parentID clones the whole parent mount tree.
func (m *LockedMountInheritance) CreateNamespace(nsID, parentID string) error {
	return errNotImplemented
}

// Mount adds a mount point below parentMountID, or as a root mount when
// parentMountID is empty.
func (m *LockedMountInheritance) Mount(nsID, mountID, parentMountID string) error {
	return errNotImplemented
}

// Lock adds lock flags to a mount and returns the sorted flag set.
func (m *LockedMountInheritance) Lock(nsID, mountID string, flags []string) ([]string, error) {
	return nil, errNotImplemented
}

// Unlock must reject every removal because lock flags never shrink.
func (m *LockedMountInheritance) Unlock(nsID, mountID string, flags []string) error {
	return errNotImplemented
}

// BindMount creates mountID from sourceMountID and inherits its lock flags.
// A recursive bind also copies the source subtree.
func (m *LockedMountInheritance) BindMount(nsID, mountID, sourceMountID, parentMountID string, recursive bool) error {
	return errNotImplemented
}

// MoveMount moves a mount below a new parent and returns the new depth.
func (m *LockedMountInheritance) MoveMount(nsID, mountID, newParentID string) (int, error) {
	return 0, errNotImplemented
}

// Unmount removes a mount and its subtree.
func (m *LockedMountInheritance) Unmount(nsID, mountID string) error {
	return errNotImplemented
}

// Locks returns the locked flag set of one mount.
func (m *LockedMountInheritance) Locks(nsID, mountID string) (MountLocks, bool) {
	return MountLocks{}, false
}

// Mounts returns every mount of one namespace.
func (m *LockedMountInheritance) Mounts(nsID string) []MountInfo {
	return nil
}

// Stats reports namespaces, mounts, locked mounts, flags and maximum depth.
func (m *LockedMountInheritance) Stats() MountStats {
	return MountStats{}
}

// Snapshot exports namespaces, mount trees and locked flag sets.
func (m *LockedMountInheritance) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state from a snapshot.
func (m *LockedMountInheritance) Restore(data []byte) error {
	return errNotImplemented
}
