package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by the descriptor generation watcher.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrDescriptorNotFound = errors.New("descriptor not found")
	ErrWatchNotFound      = errors.New("watch not found")
	ErrAlreadyWatched     = errors.New("description already watched")
	ErrWatchBudget        = errors.New("watch budget exhausted")
	ErrTokenTooWide       = errors.New("watch token exceeds configured width")
	ErrDepthExceeded      = errors.New("nesting depth exceeded")
)

// InterestConfig carries the limits used by one watcher instance.
type InterestConfig struct {
	MaxWatches    int
	MaxDepth      int
	MaxTokenBytes int
}

// DescriptorStatus is the observable state of one open descriptor number.
type DescriptorStatus struct {
	FD       int
	Identity uint64
	RefCount int
	Watched  bool
}

// Watch is one registered interest on an open file description.
type Watch struct {
	Token      string
	FD         int
	Identity   uint64
	Mask       uint32
	Deliveries int
	Active     bool
}

// Delivery reports whether one event reached an active watch.
type Delivery struct {
	Token     string
	Identity  uint64
	Mask      uint32
	Delivered bool
}

// InterestStats summarises one watcher instance.
type InterestStats struct {
	OpenDescriptors int
	OpenFDs         int
	Watches         int
	Invalidated     int
	NestDepth       int
}

// EpollInterestGeneration tracks open file descriptions, the descriptor
// numbers bound to them and the watch tokens handed out per description.
type EpollInterestGeneration struct {
	cfg   InterestConfig
	depth int
	mu    sync.Mutex
}

// NewEpollInterestGeneration builds an empty watcher with the given limits.
func NewEpollInterestGeneration(cfg InterestConfig) *EpollInterestGeneration {
	return &EpollInterestGeneration{cfg: cfg}
}

// Config returns the limits the watcher was built with.
func (e *EpollInterestGeneration) Config() InterestConfig {
	return e.cfg
}

// Open binds a new descriptor number to a fresh description identity.
func (e *EpollInterestGeneration) Open(path string) (int, error) {
	return 0, errNotImplemented
}

// Dup binds another descriptor number to the description behind fd.
func (e *EpollInterestGeneration) Dup(fd int) (int, error) {
	return 0, errNotImplemented
}

// Close releases one descriptor number binding.
func (e *EpollInterestGeneration) Close(fd int) error {
	return errNotImplemented
}

// Register starts watching the description behind fd with the given mask.
func (e *EpollInterestGeneration) Register(fd int, mask uint32) (Watch, error) {
	return Watch{}, errNotImplemented
}

// Modify updates the mask of an active watch.
func (e *EpollInterestGeneration) Modify(token string, mask uint32) error {
	return errNotImplemented
}

// Remove explicitly invalidates an active watch.
func (e *EpollInterestGeneration) Remove(token string) error {
	return errNotImplemented
}

// Lookup returns the active watch carrying token.
func (e *EpollInterestGeneration) Lookup(token string) (Watch, bool) {
	return Watch{}, false
}

// Deliver feeds one event set through the descriptor number fd.
func (e *EpollInterestGeneration) Deliver(fd int, events uint32) (Delivery, error) {
	return Delivery{}, errNotImplemented
}

// DescriptorStatus returns a copy of one descriptor number binding.
func (e *EpollInterestGeneration) DescriptorStatus(fd int) (DescriptorStatus, bool) {
	return DescriptorStatus{}, false
}

// Nest attaches child below the watch carrying parentToken.
func (e *EpollInterestGeneration) Nest(parentToken string, child *EpollInterestGeneration) error {
	return errNotImplemented
}

// Depth returns the nesting depth of this instance.
func (e *EpollInterestGeneration) Depth() int {
	return 0
}

// Stats reports descriptor, watch and nesting occupancy.
func (e *EpollInterestGeneration) Stats() InterestStats {
	return InterestStats{}
}
