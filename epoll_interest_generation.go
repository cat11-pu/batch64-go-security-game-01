package task

import (
	"errors"
	"strconv"
	"sync"
)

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

const defaultMaxTokenBytes = 64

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

// description is one open file description. Descriptor numbers merely point
// at it; its identity is what watches and tokens are bound to.
type description struct {
	identity    uint64
	path        string
	refCount    int
	activeToken string
}

type watchState struct {
	token      string
	fd         int
	identity   uint64
	mask       uint32
	deliveries int
}

// EpollInterestGeneration tracks open file descriptions, the descriptor
// numbers bound to them and the watch tokens handed out per description.
type EpollInterestGeneration struct {
	cfg InterestConfig

	mu           sync.Mutex
	depth        int
	nextIdentity uint64
	nextSequence uint64

	invalidated int

	fds          map[int]*description
	descriptions map[uint64]*description
	watches      map[string]*watchState
}

// Nest operations are serialised globally so acquiring the two instance
// locks in a deterministic order can never deadlock.
var nestMu sync.Mutex

// NewEpollInterestGeneration builds an empty watcher with the given limits.
func NewEpollInterestGeneration(cfg InterestConfig) *EpollInterestGeneration {
	return &EpollInterestGeneration{
		cfg:          cfg,
		nextIdentity: 1,
		nextSequence: 1,
		fds:          make(map[int]*description),
		descriptions: make(map[uint64]*description),
		watches:      make(map[string]*watchState),
	}
}

// Config returns the limits the watcher was built with.
func (e *EpollInterestGeneration) Config() InterestConfig {
	return e.cfg
}

func (e *EpollInterestGeneration) maxTokenBytes() int {
	if e.cfg.MaxTokenBytes > 0 {
		return e.cfg.MaxTokenBytes
	}
	return defaultMaxTokenBytes
}

func (e *EpollInterestGeneration) allocateFD() int {
	for fd := 1; ; fd++ {
		if _, used := e.fds[fd]; !used {
			return fd
		}
	}
}

// Open binds a new descriptor number to a fresh description identity.
func (e *EpollInterestGeneration) Open(path string) (int, error) {
	if path == "" {
		return 0, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	identity := e.nextIdentity
	e.nextIdentity++
	desc := &description{
		identity: identity,
		path:     path,
		refCount: 1,
	}
	fd := e.allocateFD()
	e.fds[fd] = desc
	e.descriptions[identity] = desc
	return fd, nil
}

// Dup binds another descriptor number to the description behind fd.
func (e *EpollInterestGeneration) Dup(fd int) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	desc, ok := e.fds[fd]
	if !ok {
		return 0, ErrDescriptorNotFound
	}
	dup := e.allocateFD()
	e.fds[dup] = desc
	desc.refCount++
	return dup, nil
}

// Close releases one descriptor number binding. Only the final reference
// invalidates the watch; the removal and invalidation happen under one lock.
func (e *EpollInterestGeneration) Close(fd int) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	desc, ok := e.fds[fd]
	if !ok {
		return ErrDescriptorNotFound
	}
	delete(e.fds, fd)
	desc.refCount--
	if desc.refCount > 0 {
		return nil
	}

	if desc.activeToken != "" {
		if _, ok := e.watches[desc.activeToken]; ok {
			delete(e.watches, desc.activeToken)
			e.invalidated++
		}
		desc.activeToken = ""
	}
	delete(e.descriptions, desc.identity)
	return nil
}

// Register starts watching the description behind fd with the given mask.
func (e *EpollInterestGeneration) Register(fd int, mask uint32) (Watch, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	desc, ok := e.fds[fd]
	if !ok {
		return Watch{}, ErrDescriptorNotFound
	}
	if mask == 0 {
		return Watch{}, ErrInvalidRequest
	}
	if desc.activeToken != "" {
		return Watch{}, ErrAlreadyWatched
	}
	if e.cfg.MaxWatches > 0 && len(e.watches) >= e.cfg.MaxWatches {
		return Watch{}, ErrWatchBudget
	}

	sequence := e.nextSequence
	token := "g" + strconv.FormatUint(desc.identity, 10) + ":" +
		strconv.FormatUint(sequence, 10)
	if len(token) > e.maxTokenBytes() {
		return Watch{}, ErrTokenTooWide
	}
	e.nextSequence++

	watch := &watchState{
		token:    token,
		fd:       fd,
		identity: desc.identity,
		mask:     mask,
	}
	e.watches[token] = watch
	desc.activeToken = token
	return e.watchCopy(watch), nil
}

func (e *EpollInterestGeneration) watchCopy(watch *watchState) Watch {
	return Watch{
		Token:      watch.token,
		FD:         watch.fd,
		Identity:   watch.identity,
		Mask:       watch.mask,
		Deliveries: watch.deliveries,
		Active:     true,
	}
}

// Modify updates the mask of an active watch.
func (e *EpollInterestGeneration) Modify(token string, mask uint32) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	watch, ok := e.watches[token]
	if !ok {
		return ErrWatchNotFound
	}
	if mask == 0 {
		return ErrInvalidRequest
	}
	watch.mask = mask
	return nil
}

// Remove explicitly invalidates an active watch. The descriptor stays open
// and can be registered again under a fresh token.
func (e *EpollInterestGeneration) Remove(token string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	watch, ok := e.watches[token]
	if !ok {
		return ErrWatchNotFound
	}
	delete(e.watches, token)
	e.invalidated++
	if desc, ok := e.descriptions[watch.identity]; ok &&
		desc.activeToken == token {
		desc.activeToken = ""
	}
	return nil
}

// Lookup returns the active watch carrying token.
func (e *EpollInterestGeneration) Lookup(token string) (Watch, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	watch, ok := e.watches[token]
	if !ok {
		return Watch{}, false
	}
	return e.watchCopy(watch), true
}

// Deliver feeds one event set through the descriptor number fd.
func (e *EpollInterestGeneration) Deliver(fd int, events uint32) (Delivery, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	desc, ok := e.fds[fd]
	if !ok {
		return Delivery{}, ErrDescriptorNotFound
	}
	if events == 0 {
		return Delivery{}, ErrInvalidRequest
	}
	if desc.activeToken == "" {
		return Delivery{Identity: desc.identity}, nil
	}
	watch, ok := e.watches[desc.activeToken]
	if !ok {
		return Delivery{Identity: desc.identity}, nil
	}
	watch.deliveries++
	return Delivery{
		Token:     watch.token,
		Identity:  desc.identity,
		Mask:      events,
		Delivered: true,
	}, nil
}

// DescriptorStatus returns a copy of one descriptor number binding.
func (e *EpollInterestGeneration) DescriptorStatus(fd int) (DescriptorStatus, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	desc, ok := e.fds[fd]
	if !ok {
		return DescriptorStatus{}, false
	}
	return DescriptorStatus{
		FD:       fd,
		Identity: desc.identity,
		RefCount: desc.refCount,
		Watched:  desc.activeToken != "",
	}, true
}

// Nest attaches child below the watch carrying parentToken.
func (e *EpollInterestGeneration) Nest(parentToken string, child *EpollInterestGeneration) error {
	if child == nil || child == e {
		return ErrInvalidRequest
	}

	nestMu.Lock()
	defer nestMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.watches[parentToken]; !ok {
		return ErrWatchNotFound
	}

	prospectiveDepth := e.depth + 1
	if (e.cfg.MaxDepth > 0 && prospectiveDepth > e.cfg.MaxDepth) ||
		(child.cfg.MaxDepth > 0 && prospectiveDepth > child.cfg.MaxDepth) {
		return ErrDepthExceeded
	}

	child.mu.Lock()
	child.depth = prospectiveDepth
	child.mu.Unlock()
	return nil
}

// Depth returns the nesting depth of this instance.
func (e *EpollInterestGeneration) Depth() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.depth
}

// Stats reports descriptor, watch and nesting occupancy.
func (e *EpollInterestGeneration) Stats() InterestStats {
	e.mu.Lock()
	defer e.mu.Unlock()

	return InterestStats{
		OpenDescriptors: len(e.descriptions),
		OpenFDs:         len(e.fds),
		Watches:         len(e.watches),
		Invalidated:     e.invalidated,
		NestDepth:       e.depth,
	}
}
