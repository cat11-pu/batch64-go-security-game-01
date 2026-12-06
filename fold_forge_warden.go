package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating a billet, folding it, forming it, quenching
// it and cancelling work in progress.
var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrBilletExists    = errors.New("billet already exists")
	ErrBilletNotFound  = errors.New("billet not found")
	ErrInvalidState    = errors.New("invalid billet state")
	ErrFoldLimit       = errors.New("fold limit reached")
	ErrLayerLimit      = errors.New("layer limit reached")
	ErrScrapped        = errors.New("billet scrapped")
	ErrNoFolds         = errors.New("billet has no folds")
	ErrNotFormed       = errors.New("billet not formed")
	ErrAlreadyQuenched = errors.New("billet already quenched")
	ErrBadSnapshot     = errors.New("malformed forge snapshot")
)

// BilletState is the phase of one piece of work.
type BilletState string

const (
	BilletFolding   BilletState = "folding"
	BilletFormed    BilletState = "formed"
	BilletQuenched  BilletState = "quenched"
	BilletScrapped  BilletState = "scrapped"
	BilletCancelled BilletState = "cancelled"
)

// ForgeConfig carries the fold, carbon, layer and quench budgets.
type ForgeConfig struct {
	FoldLimit          int
	MaxLayers          int
	CarbonPerFold      int
	CarbonFloor        int
	QuenchWindowFrames int
	BaseGrade          int
}

// Billet is one work piece under the hammer.
type Billet struct {
	ID          string
	Layers      int
	Carbon      int
	Folds       int
	State       BilletState
	Grade       int
	FormedFrame int
}

// Refund is what remains after cancelling work in progress.
type Refund struct {
	BilletID string
	Layers   int
	Folds    int
	State    BilletState
}

// QuenchResult reports one quench settlement.
type QuenchResult struct {
	BilletID string
	Grade    int
	Layers   int
	Carbon   int
	InWindow bool
}

// ForgeStats aggregates the counters of one forge session.
type ForgeStats struct {
	Forged    int
	Folded    int
	Quenched  int
	Scrapped  int
	Cancelled int
}

// FoldForgeWarden owns the billets and their fold, form and quench state.
type FoldForgeWarden struct {
	cfg ForgeConfig
}

// NewFoldForgeWarden builds an empty forge with the given budgets.
func NewFoldForgeWarden(cfg ForgeConfig) *FoldForgeWarden {
	return &FoldForgeWarden{cfg: cfg}
}

// Config returns the budgets the forge was built with.
func (w *FoldForgeWarden) Config() ForgeConfig {
	return w.cfg
}

// Forge creates a new billet with its starting layers and carbon content.
func (w *FoldForgeWarden) Forge(billetID string, layers, carbon int) (Billet, error) {
	return Billet{}, errNotImplemented
}

// Fold performs one fold: layers double and carbon content drops.
func (w *FoldForgeWarden) Fold(billetID string) (Billet, error) {
	return Billet{}, errNotImplemented
}

// Form closes the folding stage and records the forming frame.
func (w *FoldForgeWarden) Form(billetID string, frame int) (Billet, error) {
	return Billet{}, errNotImplemented
}

// Quench settles the grade inside or outside the quench window.
func (w *FoldForgeWarden) Quench(billetID string, frame int) (QuenchResult, error) {
	return QuenchResult{}, errNotImplemented
}

// Cancel abandons work in progress and returns the proportional remainder.
func (w *FoldForgeWarden) Cancel(billetID string) (Refund, error) {
	return Refund{}, errNotImplemented
}

// BilletStatus returns one billet.
func (w *FoldForgeWarden) BilletStatus(billetID string) (Billet, bool) {
	return Billet{}, false
}

// Stats reports the forge counters.
func (w *FoldForgeWarden) Stats() ForgeStats {
	return ForgeStats{}
}

// Snapshot exports every billet.
func (w *FoldForgeWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole forge from a snapshot.
func (w *FoldForgeWarden) Restore(data []byte) error {
	return errNotImplemented
}
