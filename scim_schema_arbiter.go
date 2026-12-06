package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// ScimSchemaArbiter owns the compiled schema, stored resources, unique value
// reservations and the resource id sequence.
type ScimSchemaArbiter struct {
	now time.Time
	mu  sync.Mutex
}

// NewScimSchemaArbiter builds an arbiter with an empty schema.
func NewScimSchemaArbiter() *ScimSchemaArbiter {
	return &ScimSchemaArbiter{}
}

// SetNow moves the module clock used for resource update records.
func (a *ScimSchemaArbiter) SetNow(now time.Time) {
	a.now = now
}

// DefineAttribute adds one attribute specification to the schema.
func (a *ScimSchemaArbiter) DefineAttribute(spec AttributeSpec) error {
	return errNotImplemented
}

// Create stores a new resource after validating every supplied attribute.
func (a *ScimSchemaArbiter) Create(attributes map[string]string) (Resource, error) {
	return Resource{}, errNotImplemented
}

// Replace replaces the whole attribute set of one resource.
func (a *ScimSchemaArbiter) Replace(id string, attributes map[string]string) (Resource, error) {
	return Resource{}, errNotImplemented
}

// Patch applies patch operations to one resource in order.
func (a *ScimSchemaArbiter) Patch(id string, operations []PatchOp) (Resource, error) {
	return Resource{}, errNotImplemented
}

// Get returns one resource trimmed according to return policies.
func (a *ScimSchemaArbiter) Get(id string) (Resource, bool) {
	return Resource{}, false
}

// Delete removes one resource and releases or retains its unique values.
func (a *ScimSchemaArbiter) Delete(id string) error {
	return errNotImplemented
}

// Stats reports schema attributes, resources, reservations and deletions.
func (a *ScimSchemaArbiter) Stats() ScimStats {
	return ScimStats{}
}

// Snapshot exports the schema, resources, reservations and the id sequence.
func (a *ScimSchemaArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ScimSchemaArbiter) Restore(data []byte) error {
	return errNotImplemented
}
