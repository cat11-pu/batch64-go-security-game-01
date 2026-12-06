package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Attribute mutability values accepted by DefineAttribute.
const (
	MutabilityReadOnly  = "readOnly"
	MutabilityReadWrite = "readWrite"
	MutabilityImmutable = "immutable"
)

// Attribute uniqueness values accepted by DefineAttribute.
const (
	UniquenessNone   = "none"
	UniquenessServer = "server"
	UniquenessGlobal = "global"
)

// Attribute return policies accepted by DefineAttribute.
const (
	ReturnedAlways  = "always"
	ReturnedDefault = "default"
	ReturnedNever   = "never"
)

const (
	snapshotMagic         = "gsb/batch64-go-safety-auth-04/scim-schema-arbiter"
	snapshotFormatVersion = 1
	resourceIDPrefix      = "res-"
)

// Errors reported while defining the resource schema and while writing or
// reading resources.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrAttributeExists    = errors.New("attribute already defined")
	ErrUnknownAttribute   = errors.New("attribute not defined in schema")
	ErrMutationForbidden  = errors.New("attribute is read-only")
	ErrImmutableAttribute = errors.New("immutable attribute cannot change")
	ErrUniquenessConflict = errors.New("unique attribute value already reserved")
	ErrResourceNotFound   = errors.New("resource not found")
	ErrBadSnapshot        = errors.New("malformed schema snapshot")
)

// AttributeSpec is one compiled schema attribute.
type AttributeSpec struct {
	Path       string
	Mutability string
	Uniqueness string
	Returned   string
	CaseExact  bool
}

// PatchOp is one patch operation on a resource attribute.
type PatchOp struct {
	Path  string
	Value string
}

// Resource is one stored resource.
type Resource struct {
	ID        string
	Version   int
	UpdatedAt time.Time
	Attrs     map[string]string
}

// ScimStats reports schema and resource occupancy.
type ScimStats struct {
	Attributes     int
	Resources      int
	ReservedValues int
	Deleted        int
}

type reservationRecord struct {
	Path      string `json:"path"`
	Key       string `json:"key"`
	Value     string `json:"value"`
	Scope     string `json:"scope"`
	CaseExact bool   `json:"caseExact"`
	OwnerID   string `json:"ownerID"`
	Active    bool   `json:"active"`
}

type snapshotData struct {
	Magic         string              `json:"magic"`
	FormatVersion int                 `json:"formatVersion"`
	Now           time.Time           `json:"now"`
	IDSequence    uint64              `json:"idSequence"`
	Deleted       int                 `json:"deleted"`
	Attributes    []AttributeSpec     `json:"attributes"`
	Resources     []Resource          `json:"resources"`
	Reservations  []reservationRecord `json:"reservations"`
}

// ScimSchemaArbiter owns the compiled schema, stored resources, unique value
// reservations and the resource id sequence.
type ScimSchemaArbiter struct {
	now          time.Time
	mu           sync.Mutex
	attributes   map[string]AttributeSpec
	resources    map[string]*Resource
	reservations map[string]*reservationRecord
	idSequence   uint64
	deletedCount int
}

// NewScimSchemaArbiter builds an arbiter with an empty schema.
func NewScimSchemaArbiter() *ScimSchemaArbiter {
	return &ScimSchemaArbiter{
		now:          time.Now(),
		attributes:   make(map[string]AttributeSpec),
		resources:    make(map[string]*Resource),
		reservations: make(map[string]*reservationRecord),
	}
}

// SetNow moves the module clock used for resource update records.
func (a *ScimSchemaArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// DefineAttribute adds one attribute specification to the schema.
func (a *ScimSchemaArbiter) DefineAttribute(spec AttributeSpec) error {
	if err := validateAttributeSpec(spec); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.attributes[spec.Path]; exists {
		return ErrAttributeExists
	}
	a.attributes[spec.Path] = spec
	return nil
}

// Create stores a new resource after validating every supplied attribute.
func (a *ScimSchemaArbiter) Create(attributes map[string]string) (Resource, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if err := a.validateWriteLocked(attributes, true); err != nil {
		return Resource{}, err
	}
	candidate := cloneStringMap(attributes)
	if err := a.checkUniquenessLocked(candidate, ""); err != nil {
		return Resource{}, err
	}

	a.idSequence++
	resourceID := fmt.Sprintf("%s%d", resourceIDPrefix, a.idSequence)
	resource := &Resource{
		ID:        resourceID,
		Version:   1,
		UpdatedAt: a.now,
		Attrs:     candidate,
	}
	a.resources[resourceID] = resource
	a.addReservationsLocked(resourceID, candidate)

	return a.visibleResourceLocked(resource), nil
}

// Replace replaces the whole attribute set of one resource.
func (a *ScimSchemaArbiter) Replace(id string, attributes map[string]string) (Resource, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	current, exists := a.resources[id]
	if !exists {
		return Resource{}, ErrResourceNotFound
	}
	if err := a.validateWriteLocked(attributes, false); err != nil {
		return Resource{}, err
	}

	candidate := cloneStringMap(attributes)
	if err := a.checkUniquenessLocked(candidate, id); err != nil {
		return Resource{}, err
	}

	previous := current.Attrs
	current.Attrs = candidate
	current.Version++
	current.UpdatedAt = a.now
	a.reconcileReservationsLocked(id, previous, candidate)

	return a.visibleResourceLocked(current), nil
}

// Patch applies patch operations to one resource in order.
func (a *ScimSchemaArbiter) Patch(id string, operations []PatchOp) (Resource, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	current, exists := a.resources[id]
	if !exists {
		return Resource{}, ErrResourceNotFound
	}

	candidate := cloneStringMap(current.Attrs)
	for _, operation := range operations {
		spec, defined := a.attributes[operation.Path]
		if !defined {
			return Resource{}, ErrUnknownAttribute
		}
		if spec.Mutability == MutabilityReadOnly {
			return Resource{}, ErrMutationForbidden
		}
		if spec.Mutability == MutabilityImmutable {
			return Resource{}, ErrImmutableAttribute
		}
		candidate[operation.Path] = operation.Value
	}

	if err := a.checkUniquenessLocked(candidate, id); err != nil {
		return Resource{}, err
	}

	previous := current.Attrs
	current.Attrs = candidate
	current.Version++
	current.UpdatedAt = a.now
	a.reconcileReservationsLocked(id, previous, candidate)

	return a.visibleResourceLocked(current), nil
}

// Get returns one resource trimmed according to return policies.
func (a *ScimSchemaArbiter) Get(id string) (Resource, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	resource, exists := a.resources[id]
	if !exists {
		return Resource{}, false
	}
	return a.visibleResourceLocked(resource), true
}

// Delete removes one resource and releases or retains its unique values.
func (a *ScimSchemaArbiter) Delete(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	resource, exists := a.resources[id]
	if !exists {
		return ErrResourceNotFound
	}

	a.reconcileReservationsLocked(id, resource.Attrs, nil)
	delete(a.resources, id)
	a.deletedCount++
	return nil
}

// Stats reports schema attributes, resources, reservations and deletions.
func (a *ScimSchemaArbiter) Stats() ScimStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	return ScimStats{
		Attributes:     len(a.attributes),
		Resources:      len(a.resources),
		ReservedValues: len(a.reservations),
		Deleted:        a.deletedCount,
	}
}

// Snapshot exports the schema, resources, reservations and the id sequence.
func (a *ScimSchemaArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	snapshot := a.snapshotLocked()
	a.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal scim snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ScimSchemaArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %s", ErrBadSnapshot, err.Error())
	}
	restored, err := arbiterFromSnapshot(&snapshot)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.now = restored.now
	a.attributes = restored.attributes
	a.resources = restored.resources
	a.reservations = restored.reservations
	a.idSequence = restored.idSequence
	a.deletedCount = restored.deletedCount
	return nil
}

func validateAttributeSpec(spec AttributeSpec) error {
	if strings.TrimSpace(spec.Path) == "" {
		return ErrInvalidRequest
	}

	switch spec.Mutability {
	case MutabilityReadOnly, MutabilityReadWrite, MutabilityImmutable:
	default:
		return ErrInvalidRequest
	}

	switch spec.Uniqueness {
	case UniquenessNone, UniquenessServer, UniquenessGlobal:
	default:
		return ErrInvalidRequest
	}

	switch spec.Returned {
	case ReturnedAlways, ReturnedDefault, ReturnedNever:
	default:
		return ErrInvalidRequest
	}

	return nil
}

func (a *ScimSchemaArbiter) validateWriteLocked(attributes map[string]string, creation bool) error {
	for _, path := range sortedMapKeys(attributes) {
		spec, defined := a.attributes[path]
		if !defined {
			return ErrUnknownAttribute
		}
		if spec.Mutability == MutabilityReadOnly {
			return ErrMutationForbidden
		}
		if spec.Mutability == MutabilityImmutable && !creation {
			return ErrImmutableAttribute
		}
	}
	return nil
}

func (a *ScimSchemaArbiter) checkUniquenessLocked(candidate map[string]string, ownerID string) error {
	for _, path := range sortedMapKeys(candidate) {
		spec, defined := a.attributes[path]
		if !defined || spec.Uniqueness == UniquenessNone {
			continue
		}

		key := uniquenessKey(spec, candidate[path])
		existing, reserved := a.reservations[key]
		if !reserved {
			continue
		}
		if ownerID != "" && existing.OwnerID == ownerID {
			continue
		}
		return ErrUniquenessConflict
	}
	return nil
}

func (a *ScimSchemaArbiter) addReservationsLocked(ownerID string, attributes map[string]string) {
	for _, path := range sortedMapKeys(attributes) {
		spec := a.attributes[path]
		if spec.Uniqueness == UniquenessNone {
			continue
		}
		key := uniquenessKey(spec, attributes[path])
		a.reservations[key] = newReservationRecord(spec, key, attributes[path], ownerID, true)
	}
}

func (a *ScimSchemaArbiter) reconcileReservationsLocked(ownerID string, previous, candidate map[string]string) {
	for _, path := range sortedMapKeys(a.attributes) {
		spec := a.attributes[path]
		if spec.Uniqueness == UniquenessNone {
			continue
		}

		previousValue, hadPrevious := previous[path]
		candidateValue, hasCandidate := candidate[path]
		previousKey := ""
		candidateKey := ""
		if hadPrevious {
			previousKey = uniquenessKey(spec, previousValue)
		}
		if hasCandidate {
			candidateKey = uniquenessKey(spec, candidateValue)
		}

		if hadPrevious && (!hasCandidate || previousKey != candidateKey) {
			existing := a.reservations[previousKey]
			if existing != nil && existing.OwnerID == ownerID {
				if spec.Uniqueness == UniquenessGlobal {
					existing.Active = false
				} else {
					delete(a.reservations, previousKey)
				}
			}
		}

		if hasCandidate {
			key := candidateKey
			if existing, exists := a.reservations[key]; exists {
				existing.Path = path
				existing.Key = key
				existing.Value = candidateValue
				existing.Scope = spec.Uniqueness
				existing.CaseExact = spec.CaseExact
				existing.OwnerID = ownerID
				existing.Active = true
			} else {
				a.reservations[key] = newReservationRecord(spec, key, candidateValue, ownerID, true)
			}
		}
	}
}

func (a *ScimSchemaArbiter) visibleResourceLocked(resource *Resource) Resource {
	attributes := make(map[string]string, len(resource.Attrs))
	for path, value := range resource.Attrs {
		spec, defined := a.attributes[path]
		if defined && spec.Returned == ReturnedNever {
			continue
		}
		attributes[path] = value
	}

	return Resource{
		ID:        resource.ID,
		Version:   resource.Version,
		UpdatedAt: resource.UpdatedAt,
		Attrs:     attributes,
	}
}

func (a *ScimSchemaArbiter) snapshotLocked() snapshotData {
	attributes := make([]AttributeSpec, 0, len(a.attributes))
	for _, path := range sortedMapKeys(a.attributes) {
		attributes = append(attributes, a.attributes[path])
	}

	resources := make([]Resource, 0, len(a.resources))
	for _, id := range sortedMapKeys(a.resources) {
		resource := a.resources[id]
		resources = append(resources, Resource{
			ID:        resource.ID,
			Version:   resource.Version,
			UpdatedAt: resource.UpdatedAt,
			Attrs:     cloneStringMap(resource.Attrs),
		})
	}

	reservations := make([]reservationRecord, 0, len(a.reservations))
	for _, key := range sortedMapKeys(a.reservations) {
		reservation := *a.reservations[key]
		reservations = append(reservations, reservation)
	}

	return snapshotData{
		Magic:         snapshotMagic,
		FormatVersion: snapshotFormatVersion,
		Now:           a.now,
		IDSequence:    a.idSequence,
		Deleted:       a.deletedCount,
		Attributes:    attributes,
		Resources:     resources,
		Reservations:  reservations,
	}
}

func arbiterFromSnapshot(snapshot *snapshotData) (*ScimSchemaArbiter, error) {
	if snapshot.Magic != snapshotMagic || snapshot.FormatVersion != snapshotFormatVersion {
		return nil, ErrBadSnapshot
	}

	restored := NewScimSchemaArbiter()
	restored.now = snapshot.Now
	restored.idSequence = snapshot.IDSequence
	restored.deletedCount = snapshot.Deleted

	for _, spec := range snapshot.Attributes {
		if err := validateAttributeSpec(spec); err != nil {
			return nil, ErrBadSnapshot
		}
		if _, exists := restored.attributes[spec.Path]; exists {
			return nil, ErrBadSnapshot
		}
		restored.attributes[spec.Path] = spec
	}

	for _, storedResource := range snapshot.Resources {
		if storedResource.ID == "" || storedResource.Version < 1 {
			return nil, ErrBadSnapshot
		}
		if _, exists := restored.resources[storedResource.ID]; exists {
			return nil, ErrBadSnapshot
		}

		attributes := cloneStringMap(storedResource.Attrs)
		for path := range attributes {
			if _, defined := restored.attributes[path]; !defined {
				return nil, ErrBadSnapshot
			}
		}

		resource := storedResource
		resource.Attrs = attributes
		restored.resources[resource.ID] = &resource
	}

	for _, storedReservation := range snapshot.Reservations {
		if storedReservation.Key == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := restored.reservations[storedReservation.Key]; exists {
			return nil, ErrBadSnapshot
		}

		spec, defined := restored.attributes[storedReservation.Path]
		if !defined || spec.Uniqueness == UniquenessNone {
			return nil, ErrBadSnapshot
		}
		if storedReservation.Scope != spec.Uniqueness || storedReservation.CaseExact != spec.CaseExact {
			return nil, ErrBadSnapshot
		}
		if uniquenessKey(spec, storedReservation.Value) != storedReservation.Key {
			return nil, ErrBadSnapshot
		}
		if storedReservation.Active {
			owner, exists := restored.resources[storedReservation.OwnerID]
			if !exists {
				return nil, ErrBadSnapshot
			}
			value, present := owner.Attrs[storedReservation.Path]
			if !present || uniquenessKey(spec, value) != storedReservation.Key {
				return nil, ErrBadSnapshot
			}
		}

		reservation := storedReservation
		restored.reservations[reservation.Key] = &reservation
	}

	for resourceID, resource := range restored.resources {
		for path, value := range resource.Attrs {
			spec, defined := restored.attributes[path]
			if !defined || spec.Uniqueness == UniquenessNone {
				continue
			}
			key := uniquenessKey(spec, value)
			reservation, exists := restored.reservations[key]
			if !exists || !reservation.Active || reservation.OwnerID != resourceID {
				return nil, ErrBadSnapshot
			}
		}
	}

	return restored, nil
}

func newReservationRecord(spec AttributeSpec, key, value, ownerID string, active bool) *reservationRecord {
	return &reservationRecord{
		Path:      spec.Path,
		Key:       key,
		Value:     value,
		Scope:     spec.Uniqueness,
		CaseExact: spec.CaseExact,
		OwnerID:   ownerID,
		Active:    active,
	}
}

func uniquenessKey(spec AttributeSpec, value string) string {
	foldedValue := value
	if !spec.CaseExact {
		foldedValue = strings.ToLower(foldedValue)
	}
	return spec.Path + "\x00" + foldedValue
}

func cloneStringMap(input map[string]string) map[string]string {
	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func sortedMapKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
