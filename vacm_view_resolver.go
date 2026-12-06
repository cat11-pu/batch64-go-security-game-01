package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering views, access entries and resolving one
// object identifier request.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidOID     = errors.New("invalid object identifier")
	ErrInvalidView    = errors.New("invalid view")
	ErrViewExists     = errors.New("view already exists")
	ErrViewNotFound   = errors.New("view not found")
	ErrViewInUse      = errors.New("view still referenced")
	ErrViewBudget     = errors.New("view budget exhausted")
	ErrInvalidEntry   = errors.New("invalid access entry")
	ErrEntryExists    = errors.New("access entry already exists")
	ErrEntryNotFound  = errors.New("access entry not found")
	ErrEntryBudget    = errors.New("access entry budget exhausted")
	ErrBadSnapshot    = errors.New("malformed vacm snapshot")
)

// VacmConfig bounds views, subtrees and access entries. A non-positive value
// means no bound.
type VacmConfig struct {
	MaxViews           int
	MaxSubtreesPerView int
	MaxEntries         int
}

// ViewSubtree is one object identifier prefix with a wildcard mask and an
// include or exclude flag.
type ViewSubtree struct {
	OID      string
	Mask     string
	Included bool
}

// View is one named set of view subtrees.
type View struct {
	Name     string
	Subtrees []ViewSubtree
}

// AccessEntry selects one view for one context, security model and security
// level.
type AccessEntry struct {
	Context       string
	SecurityModel string
	SecurityLevel int
	ViewName      string
}

// AccessRequest is one resolved access check.
type AccessRequest struct {
	Context       string
	SecurityModel string
	SecurityLevel int
	OID           string
}

// Decision is the outcome of one access request.
type Decision struct {
	Allowed        bool
	ViewName       string
	MatchedSubtree int
	Reason         string
}

// VacmStats reports the configured views and the resolution counters.
type VacmStats struct {
	Views       int
	Subtrees    int
	Entries     int
	Resolutions int
	Allowed     int
	Denied      int
}

// VacmViewResolver owns views, access entries and resolution counters.
type VacmViewResolver struct {
	cfg VacmConfig
	mu  sync.Mutex
}

// NewVacmViewResolver builds an empty resolver with the given bounds.
func NewVacmViewResolver(cfg VacmConfig) *VacmViewResolver {
	return &VacmViewResolver{cfg: cfg}
}

// Config returns the bounds the resolver was built with.
func (v *VacmViewResolver) Config() VacmConfig {
	return v.cfg
}

// AddView registers one view and all of its subtrees.
func (v *VacmViewResolver) AddView(view View) error {
	return errNotImplemented
}

// RemoveView removes one view that is not referenced by an access entry.
func (v *VacmViewResolver) RemoveView(name string) error {
	return errNotImplemented
}

// View returns one registered view.
func (v *VacmViewResolver) View(name string) (View, bool) {
	return View{}, false
}

// AddAccessEntry registers one access entry.
func (v *VacmViewResolver) AddAccessEntry(entry AccessEntry) error {
	return errNotImplemented
}

// RemoveAccessEntry removes one access entry.
func (v *VacmViewResolver) RemoveAccessEntry(context, securityModel string, securityLevel int) error {
	return errNotImplemented
}

// AccessEntryFor returns the access entry used for one context, security model
// and security level.
func (v *VacmViewResolver) AccessEntryFor(context, securityModel string, securityLevel int) (AccessEntry, bool) {
	return AccessEntry{}, false
}

// Resolve walks the view subtrees and returns one access decision.
func (v *VacmViewResolver) Resolve(req AccessRequest) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Stats reports views, subtrees, entries and resolution counters.
func (v *VacmViewResolver) Stats() VacmStats {
	return VacmStats{}
}

// Snapshot exports views, access entries and resolution counters.
func (v *VacmViewResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole resolver configuration from a snapshot.
func (v *VacmViewResolver) Restore(data []byte) error {
	return errNotImplemented
}
