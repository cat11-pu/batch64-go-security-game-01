package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// OpathHandleAdmission owns the node table, path-only handles and the
// per-operation permission recheck.
type OpathHandleAdmission struct {
	cfg AdmissionConfig
}

// NewOpathHandleAdmission builds an empty admission table with the given limits.
func NewOpathHandleAdmission(cfg AdmissionConfig) *OpathHandleAdmission {
	return &OpathHandleAdmission{cfg: cfg}
}

// Config returns the limits the admission table was built with.
func (a *OpathHandleAdmission) Config() AdmissionConfig {
	return a.cfg
}

// PutNode registers or replaces one node.
func (a *OpathHandleAdmission) PutNode(node Node) error {
	return errNotImplemented
}

// RemoveNode removes one node from the table.
func (a *OpathHandleAdmission) RemoveNode(path string) error {
	return errNotImplemented
}

// Resolve returns the current node behind one path.
func (a *OpathHandleAdmission) Resolve(path string) (Node, error) {
	return Node{}, errNotImplemented
}

// OpenPath opens one path-only handle without granting read or write.
func (a *OpathHandleAdmission) OpenPath(path string) (Handle, error) {
	return Handle{}, errNotImplemented
}

// ChDir admits a change to the directory behind a path-only handle.
func (a *OpathHandleAdmission) ChDir(handleID string) error {
	return errNotImplemented
}

// OpenChild admits opening one child of a path-only directory handle.
func (a *OpathHandleAdmission) OpenChild(handleID, name string, wantRead bool) (Handle, error) {
	return Handle{}, errNotImplemented
}

// Exec admits executing the file behind a path-only handle.
func (a *OpathHandleAdmission) Exec(handleID string) error {
	return errNotImplemented
}

// Link admits creating one hard link from a path-only source handle into a
// path-only target directory handle.
func (a *OpathHandleAdmission) Link(actor, handleID, targetDirHandleID, linkName string) error {
	return errNotImplemented
}

// Read always rejects a read through a path-only handle.
func (a *OpathHandleAdmission) Read(handleID string) ([]byte, error) {
	return nil, errNotImplemented
}

// BindReadWrite always rejects promoting a path-only handle to read/write.
func (a *OpathHandleAdmission) BindReadWrite(handleID string) (ReadWriteHandle, error) {
	return ReadWriteHandle{}, errNotImplemented
}

// Stats reports node table and admission counters.
func (a *OpathHandleAdmission) Stats() AdmissionStats {
	return AdmissionStats{}
}

// Snapshot exports the node table and handle identities.
func (a *OpathHandleAdmission) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the node table and handle state from a snapshot.
func (a *OpathHandleAdmission) Restore(data []byte) error {
	return errNotImplemented
}
