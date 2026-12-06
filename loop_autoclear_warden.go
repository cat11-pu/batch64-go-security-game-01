package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors returned by the loop device warden.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrDeviceExists     = errors.New("loop device already exists")
	ErrDeviceLimit      = errors.New("loop device limit reached")
	ErrDeviceNotFound   = errors.New("loop device not found")
	ErrDeviceBusy       = errors.New("loop device busy")
	ErrDeviceUnbound    = errors.New("loop device not bound")
	ErrDeviceNotOpen    = errors.New("loop device not open")
	ErrBackingExists    = errors.New("backing file already registered")
	ErrBackingNotFound  = errors.New("backing file not registered")
	ErrBackingInUse     = errors.New("backing file already bound")
	ErrBackingTooLarge  = errors.New("backing file exceeds size limit")
	ErrSectorBudget     = errors.New("loop device sector budget exceeded")
	ErrIdentityMismatch = errors.New("backing file identity mismatch")
	ErrBadSnapshot      = errors.New("malformed loop snapshot")
)

// LoopConfig carries the limits used by one warden.
type LoopConfig struct {
	MaxDevices     int
	MaxSectors     int64
	MaxBackingSize int64
}

// BackingFile is one registered backing file identity.
type BackingFile struct {
	Path     string
	Identity uint64
	Size     int64
}

// DeviceStatus is the observable state of one loop device.
type DeviceStatus struct {
	Device          string
	Bound           bool
	BackingPath     string
	BackingIdentity uint64
	BackingSize     int64
	Sectors         int64
	Openers         int
	Autoclear       bool
	Cleared         bool
}

// BindResult reports one successful device binding.
type BindResult struct {
	Device          string
	BackingIdentity uint64
	Sectors         int64
	Autoclear       bool
}

// IOResult reports one completed sector transfer.
type IOResult struct {
	Device          string
	Sectors         int64
	Bytes           int64
	BackingIdentity uint64
}

// LoopStats summarises one warden instance.
type LoopStats struct {
	Devices            int
	Bound              int
	Opened             int
	Cleared            int
	RejectedBinds      int
	IdentityMismatches int
}

type loopDevice struct {
	device          string
	bound           bool
	backingPath     string
	backingIdentity uint64
	backingSize     int64
	sectors         int64
	openers         int
	autoclear       bool
	cleared         bool
}

// LoopAutoclearWarden owns loop devices, their exclusive backing file
// bindings and the automatic clearing of bindings on the last close.
type LoopAutoclearWarden struct {
	cfg LoopConfig
	mu  sync.Mutex

	devices            map[string]*loopDevice
	backings           map[string]BackingFile
	nextIdentity       uint64
	rejectedBinds      int
	identityMismatches int
}

// NewLoopAutoclearWarden builds an empty warden with the given limits.
func NewLoopAutoclearWarden(cfg LoopConfig) *LoopAutoclearWarden {
	return &LoopAutoclearWarden{
		cfg:          cfg,
		devices:      make(map[string]*loopDevice),
		backings:     make(map[string]BackingFile),
		nextIdentity: 1,
	}
}

func (w *LoopAutoclearWarden) initLocked() {
	if w.devices == nil {
		w.devices = make(map[string]*loopDevice)
	}
	if w.backings == nil {
		w.backings = make(map[string]BackingFile)
	}
	if w.nextIdentity == 0 {
		w.nextIdentity = 1
	}
}

func (w *LoopAutoclearWarden) nextIdentityLocked() uint64 {
	identity := w.nextIdentity
	w.nextIdentity++
	return identity
}

// Config returns the limits the warden was built with.
func (w *LoopAutoclearWarden) Config() LoopConfig {
	return w.cfg
}

// CreateDevice registers one loop device identifier.
func (w *LoopAutoclearWarden) CreateDevice(deviceID string) error {
	if strings.TrimSpace(deviceID) == "" {
		return ErrInvalidRequest
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	if _, ok := w.devices[deviceID]; ok {
		return ErrDeviceExists
	}
	if w.cfg.MaxDevices > 0 && len(w.devices) >= w.cfg.MaxDevices {
		return ErrDeviceLimit
	}
	w.devices[deviceID] = &loopDevice{device: deviceID}
	return nil
}

// RegisterBacking records one backing file identity and size.
func (w *LoopAutoclearWarden) RegisterBacking(path string, sizeBytes int64) (BackingFile, error) {
	if strings.TrimSpace(path) == "" || sizeBytes < 512 {
		return BackingFile{}, ErrInvalidRequest
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	if w.cfg.MaxBackingSize > 0 && sizeBytes > w.cfg.MaxBackingSize {
		return BackingFile{}, ErrBackingTooLarge
	}
	if _, ok := w.backings[path]; ok {
		return BackingFile{}, ErrBackingExists
	}
	file := BackingFile{
		Path:     path,
		Identity: w.nextIdentityLocked(),
		Size:     sizeBytes,
	}
	w.backings[path] = file
	return file, nil
}

// ResizeBacking changes the recorded size of one backing file.
func (w *LoopAutoclearWarden) ResizeBacking(path string, sizeBytes int64) error {
	if sizeBytes <= 0 {
		return ErrInvalidRequest
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	file, ok := w.backings[path]
	if !ok {
		return ErrBackingNotFound
	}
	if w.cfg.MaxBackingSize > 0 && sizeBytes > w.cfg.MaxBackingSize {
		return ErrBackingTooLarge
	}
	file.Size = sizeBytes
	w.backings[path] = file
	return nil
}

// ReplaceBacking assigns a fresh identity to one backing path.
func (w *LoopAutoclearWarden) ReplaceBacking(path string) (BackingFile, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	file, ok := w.backings[path]
	if !ok {
		return BackingFile{}, ErrBackingNotFound
	}
	file.Identity = w.nextIdentityLocked()
	w.backings[path] = file
	return file, nil
}

// Bind attaches one backing file to an idle device with an exclusive lock.
func (w *LoopAutoclearWarden) Bind(deviceID, path string, autoclear bool) (BindResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	device, ok := w.devices[deviceID]
	if !ok {
		return BindResult{}, ErrDeviceNotFound
	}
	if device.bound {
		return BindResult{}, ErrDeviceBusy
	}
	file, ok := w.backings[path]
	if !ok {
		return BindResult{}, ErrBackingNotFound
	}
	for _, other := range w.devices {
		if other.bound && other.backingPath == path {
			w.rejectedBinds++
			return BindResult{}, ErrBackingInUse
		}
	}
	sectors := file.Size / 512
	if w.cfg.MaxSectors > 0 && sectors > w.cfg.MaxSectors {
		return BindResult{}, ErrSectorBudget
	}
	device.bound = true
	device.backingPath = file.Path
	device.backingIdentity = file.Identity
	device.backingSize = file.Size
	device.sectors = sectors
	device.openers = 0
	device.autoclear = autoclear
	device.cleared = false
	return BindResult{
		Device:          deviceID,
		BackingIdentity: file.Identity,
		Sectors:         sectors,
		Autoclear:       autoclear,
	}, nil
}

// Open adds one ordinary opener to a bound device.
func (w *LoopAutoclearWarden) Open(deviceID string) error {
	return w.addOpener(deviceID)
}

// OpenForScan adds one partition scan opener to a bound device.
func (w *LoopAutoclearWarden) OpenForScan(deviceID string) error {
	return w.addOpener(deviceID)
}

func (w *LoopAutoclearWarden) addOpener(deviceID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	device, ok := w.devices[deviceID]
	if !ok {
		return ErrDeviceNotFound
	}
	if !device.bound {
		return ErrDeviceUnbound
	}
	device.openers++
	return nil
}

// Close drops one opener and autoclears the binding when it was the last.
func (w *LoopAutoclearWarden) Close(deviceID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	device, ok := w.devices[deviceID]
	if !ok {
		return ErrDeviceNotFound
	}
	if device.openers <= 0 {
		return ErrDeviceNotOpen
	}
	device.openers--
	if device.openers == 0 && device.bound && device.autoclear {
		w.clearBindingLocked(device)
		device.cleared = true
	}
	return nil
}

func (w *LoopAutoclearWarden) clearBindingLocked(device *loopDevice) {
	device.bound = false
	device.backingPath = ""
	device.backingIdentity = 0
	device.backingSize = 0
	device.sectors = 0
	device.openers = 0
}

// Read transfers sectors from the backing file.
func (w *LoopAutoclearWarden) Read(deviceID string, sectors int64) (IOResult, error) {
	return w.transfer(deviceID, sectors)
}

// Write transfers sectors to the backing file.
func (w *LoopAutoclearWarden) Write(deviceID string, sectors int64) (IOResult, error) {
	return w.transfer(deviceID, sectors)
}

func (w *LoopAutoclearWarden) transfer(deviceID string, sectors int64) (IOResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	device, ok := w.devices[deviceID]
	if !ok {
		return IOResult{}, ErrDeviceNotFound
	}
	if !device.bound {
		return IOResult{}, ErrDeviceUnbound
	}
	if device.openers <= 0 {
		return IOResult{}, ErrDeviceNotOpen
	}
	if sectors <= 0 || sectors > device.sectors {
		return IOResult{}, ErrInvalidRequest
	}
	file, ok := w.backings[device.backingPath]
	if !ok || file.Identity != device.backingIdentity || file.Size != device.backingSize {
		w.identityMismatches++
		return IOResult{}, ErrIdentityMismatch
	}
	return IOResult{
		Device:          deviceID,
		Sectors:         sectors,
		Bytes:           sectors * 512,
		BackingIdentity: device.backingIdentity,
	}, nil
}

// Unbind detaches the backing file when no opener remains.
func (w *LoopAutoclearWarden) Unbind(deviceID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	device, ok := w.devices[deviceID]
	if !ok {
		return ErrDeviceNotFound
	}
	if !device.bound {
		return ErrDeviceUnbound
	}
	if device.openers > 0 {
		return ErrDeviceBusy
	}
	w.clearBindingLocked(device)
	return nil
}

// DeviceStatus returns a copy of one device state.
func (w *LoopAutoclearWarden) DeviceStatus(deviceID string) (DeviceStatus, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	device, ok := w.devices[deviceID]
	if !ok {
		return DeviceStatus{}, false
	}
	return DeviceStatus{
		Device:          device.device,
		Bound:           device.bound,
		BackingPath:     device.backingPath,
		BackingIdentity: device.backingIdentity,
		BackingSize:     device.backingSize,
		Sectors:         device.sectors,
		Openers:         device.openers,
		Autoclear:       device.autoclear,
		Cleared:         device.cleared,
	}, true
}

// Stats reports device, binding and mismatch counters.
func (w *LoopAutoclearWarden) Stats() LoopStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	stats := LoopStats{
		Devices:            len(w.devices),
		RejectedBinds:      w.rejectedBinds,
		IdentityMismatches: w.identityMismatches,
	}
	for _, device := range w.devices {
		if device.bound {
			stats.Bound++
		}
		if device.openers > 0 {
			stats.Opened++
		}
		if device.cleared {
			stats.Cleared++
		}
	}
	return stats
}

const (
	snapshotMagic   = "gsb/loop-autoclear-warden"
	snapshotVersion = 1
)

type snapshotBacking struct {
	Path     string `json:"path"`
	Identity uint64 `json:"identity"`
	Size     int64  `json:"size"`
}

type snapshotDevice struct {
	Device          string `json:"device"`
	Bound           bool   `json:"bound"`
	BackingPath     string `json:"backing_path"`
	BackingIdentity uint64 `json:"backing_identity"`
	BackingSize     int64  `json:"backing_size"`
	Sectors         int64  `json:"sectors"`
	Autoclear       bool   `json:"autoclear"`
	Cleared         bool   `json:"cleared"`
}

type snapshotState struct {
	Magic              string            `json:"magic"`
	Version            int               `json:"version"`
	NextIdentity       uint64            `json:"next_identity"`
	Backings           []snapshotBacking `json:"backings"`
	Devices            []snapshotDevice  `json:"devices"`
	RejectedBinds      int               `json:"rejected_binds"`
	IdentityMismatches int               `json:"identity_mismatches"`
}

// Snapshot exports device and backing records without open handle state.
func (w *LoopAutoclearWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	state := snapshotState{
		Magic:              snapshotMagic,
		Version:            snapshotVersion,
		NextIdentity:       w.nextIdentity,
		RejectedBinds:      w.rejectedBinds,
		IdentityMismatches: w.identityMismatches,
	}
	state.Backings = make([]snapshotBacking, 0, len(w.backings))
	for _, file := range w.backings {
		state.Backings = append(state.Backings, snapshotBacking{
			Path:     file.Path,
			Identity: file.Identity,
			Size:     file.Size,
		})
	}
	sort.Slice(state.Backings, func(i, j int) bool {
		return state.Backings[i].Path < state.Backings[j].Path
	})
	state.Devices = make([]snapshotDevice, 0, len(w.devices))
	for _, device := range w.devices {
		state.Devices = append(state.Devices, snapshotDevice{
			Device:          device.device,
			Bound:           device.bound,
			BackingPath:     device.backingPath,
			BackingIdentity: device.backingIdentity,
			BackingSize:     device.backingSize,
			Sectors:         device.sectors,
			Autoclear:       device.autoclear,
			Cleared:         device.cleared,
		})
	}
	sort.Slice(state.Devices, func(i, j int) bool {
		return state.Devices[i].Device < state.Devices[j].Device
	})
	return json.Marshal(state)
}

// Restore replaces the whole warden state from a snapshot.
func (w *LoopAutoclearWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Magic != snapshotMagic || state.Version != snapshotVersion || state.NextIdentity == 0 {
		return ErrBadSnapshot
	}
	if state.RejectedBinds < 0 || state.IdentityMismatches < 0 {
		return ErrBadSnapshot
	}

	backings := make(map[string]BackingFile, len(state.Backings))
	identities := make(map[uint64]bool, len(state.Backings))
	for _, item := range state.Backings {
		if strings.TrimSpace(item.Path) == "" || item.Size <= 0 || item.Identity == 0 {
			return ErrBadSnapshot
		}
		if _, ok := backings[item.Path]; ok || identities[item.Identity] {
			return ErrBadSnapshot
		}
		backings[item.Path] = BackingFile{
			Path:     item.Path,
			Identity: item.Identity,
			Size:     item.Size,
		}
		identities[item.Identity] = true
	}

	devices := make(map[string]*loopDevice, len(state.Devices))
	for _, item := range state.Devices {
		if strings.TrimSpace(item.Device) == "" {
			return ErrBadSnapshot
		}
		if _, ok := devices[item.Device]; ok {
			return ErrBadSnapshot
		}
		device := &loopDevice{
			device:    item.Device,
			autoclear: item.Autoclear,
			cleared:   item.Cleared,
		}
		if item.Bound {
			if item.BackingPath == "" || item.BackingIdentity == 0 || item.BackingSize <= 0 {
				return ErrBadSnapshot
			}
			if _, ok := backings[item.BackingPath]; !ok {
				return ErrBadSnapshot
			}
			if item.Sectors != item.BackingSize/512 || item.Cleared {
				return ErrBadSnapshot
			}
			device.bound = true
			device.backingPath = item.BackingPath
			device.backingIdentity = item.BackingIdentity
			device.backingSize = item.BackingSize
			device.sectors = item.Sectors
		} else if item.BackingPath != "" || item.BackingIdentity != 0 || item.BackingSize != 0 || item.Sectors != 0 {
			return ErrBadSnapshot
		}
		devices[item.Device] = device
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	next := state.NextIdentity
	if w.nextIdentity > next {
		next = w.nextIdentity
	}
	for _, file := range backings {
		if file.Identity >= next {
			next = file.Identity + 1
		}
	}
	for _, device := range devices {
		if device.backingIdentity >= next {
			next = device.backingIdentity + 1
		}
	}
	w.devices = devices
	w.backings = backings
	w.nextIdentity = next
	w.rejectedBinds = state.RejectedBinds
	w.identityMismatches = state.IdentityMismatches
	return nil
}
