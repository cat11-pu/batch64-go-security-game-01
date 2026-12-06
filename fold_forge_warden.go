package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	snapshotFormat  = "fold-forge-warden"
	snapshotVersion = 1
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

// snapshotData is the self-describing payload written by Snapshot and read
// back by Restore.
type snapshotData struct {
	Format  string     `json:"format"`
	Version int        `json:"version"`
	Billets []Billet   `json:"billets"`
	Stats   ForgeStats `json:"stats"`
}

// FoldForgeWarden owns the billets and their fold, form and quench state.
type FoldForgeWarden struct {
	cfg     ForgeConfig
	mu      sync.Mutex
	billets map[string]Billet
	stats   ForgeStats
}

// NewFoldForgeWarden builds an empty forge with the given budgets.
func NewFoldForgeWarden(cfg ForgeConfig) *FoldForgeWarden {
	return &FoldForgeWarden{
		cfg:     cfg,
		billets: make(map[string]Billet),
	}
}

// Config returns the budgets the forge was built with.
func (w *FoldForgeWarden) Config() ForgeConfig {
	return w.cfg
}

// Forge creates a new billet with its starting layers and carbon content.
func (w *FoldForgeWarden) Forge(billetID string, layers, carbon int) (Billet, error) {
	if billetID == "" {
		return Billet{}, ErrInvalidInput
	}
	if layers < 1 || layers > w.cfg.MaxLayers {
		return Billet{}, ErrInvalidInput
	}
	if carbon < w.cfg.CarbonFloor {
		return Billet{}, ErrInvalidInput
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if _, exists := w.billets[billetID]; exists {
		return Billet{}, ErrBilletExists
	}

	billet := Billet{
		ID:     billetID,
		Layers: layers,
		Carbon: carbon,
		Folds:  0,
		State:  BilletFolding,
	}
	w.billets[billetID] = billet
	w.stats.Forged++
	return billet, nil
}

// Fold performs one fold: layers double and carbon content drops. The layer,
// carbon and fold-count updates are committed as a single write; if any
// budget is exceeded the billet is left untouched.
func (w *FoldForgeWarden) Fold(billetID string) (Billet, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	billet, ok := w.billets[billetID]
	if !ok {
		return Billet{}, ErrBilletNotFound
	}

	if billet.State == BilletScrapped || billet.Carbon < w.cfg.CarbonFloor {
		return Billet{}, ErrScrapped
	}
	if billet.State != BilletFolding {
		return Billet{}, ErrInvalidState
	}

	nextFolds := billet.Folds + 1
	if nextFolds > w.cfg.FoldLimit {
		return Billet{}, ErrFoldLimit
	}
	nextLayers := billet.Layers * 2
	if nextLayers > w.cfg.MaxLayers {
		return Billet{}, ErrLayerLimit
	}
	nextCarbon := billet.Carbon - w.cfg.CarbonPerFold

	billet.Layers = nextLayers
	billet.Carbon = nextCarbon
	billet.Folds = nextFolds
	w.stats.Folded++

	if nextCarbon < w.cfg.CarbonFloor {
		billet.State = BilletScrapped
		w.stats.Scrapped++
	}

	w.billets[billetID] = billet
	return billet, nil
}

// Form closes the folding stage and records the forming frame.
func (w *FoldForgeWarden) Form(billetID string, frame int) (Billet, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	billet, ok := w.billets[billetID]
	if !ok {
		return Billet{}, ErrBilletNotFound
	}

	if billet.State == BilletScrapped || billet.Carbon < w.cfg.CarbonFloor {
		return Billet{}, ErrScrapped
	}
	if billet.State != BilletFolding {
		return Billet{}, ErrInvalidState
	}
	if billet.Folds < 1 {
		return Billet{}, ErrNoFolds
	}

	billet.State = BilletFormed
	billet.FormedFrame = frame
	w.billets[billetID] = billet
	return billet, nil
}

// Quench settles the grade inside or outside the quench window. The grade is
// a deterministic function of the layers and carbon recorded at forming time;
// a quench past the window costs exactly one rank, never below rank one.
func (w *FoldForgeWarden) Quench(billetID string, frame int) (QuenchResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	billet, ok := w.billets[billetID]
	if !ok {
		return QuenchResult{}, ErrBilletNotFound
	}
	if billet.State == BilletQuenched {
		return QuenchResult{}, ErrAlreadyQuenched
	}
	if billet.State != BilletFormed {
		return QuenchResult{}, ErrNotFormed
	}

	inWindow := frame-billet.FormedFrame <= w.cfg.QuenchWindowFrames
	windowGrade := rankFor(billet.Layers, billet.Carbon, w.cfg.BaseGrade)
	grade := windowGrade
	if !inWindow {
		grade = windowGrade - 1
	}
	if grade < 1 {
		grade = 1
	}

	billet.State = BilletQuenched
	billet.Grade = grade
	w.billets[billetID] = billet
	w.stats.Quenched++

	return QuenchResult{
		BilletID: billet.ID,
		Grade:    grade,
		Layers:   billet.Layers,
		Carbon:   billet.Carbon,
		InWindow: inWindow,
	}, nil
}

// Cancel abandons work in progress and returns the proportional remainder.
// Carbon already consumed by completed folds is never restored.
func (w *FoldForgeWarden) Cancel(billetID string) (Refund, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	billet, ok := w.billets[billetID]
	if !ok {
		return Refund{}, ErrBilletNotFound
	}
	if billet.State != BilletFolding {
		return Refund{}, ErrInvalidState
	}

	billet.State = BilletCancelled
	w.billets[billetID] = billet
	w.stats.Cancelled++

	return Refund{
		BilletID: billet.ID,
		Layers:   billet.Layers,
		Folds:    billet.Folds,
		State:    BilletCancelled,
	}, nil
}

// BilletStatus returns one billet and whether it is known to the forge.
func (w *FoldForgeWarden) BilletStatus(billetID string) (Billet, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	billet, ok := w.billets[billetID]
	return billet, ok
}

// Stats reports the forge counters.
func (w *FoldForgeWarden) Stats() ForgeStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}

// Snapshot exports every billet together with the session counters.
func (w *FoldForgeWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	billets := make([]Billet, 0, len(w.billets))
	for _, billet := range w.billets {
		billets = append(billets, billet)
	}
	sort.Slice(billets, func(i, j int) bool {
		return billets[i].ID < billets[j].ID
	})

	return json.Marshal(snapshotData{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Billets: billets,
		Stats:   w.stats,
	})
}

// Restore replaces the whole forge from a snapshot. Any empty or
// unrecognisable payload is rejected with ErrBadSnapshot and leaves the
// current forge unchanged.
func (w *FoldForgeWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]Billet, len(snapshot.Billets))
	for _, billet := range snapshot.Billets {
		if billet.ID == "" || !validBilletState(billet.State) {
			return ErrBadSnapshot
		}
		if _, exists := restored[billet.ID]; exists {
			return ErrBadSnapshot
		}
		restored[billet.ID] = billet
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.billets = restored
	w.stats = snapshot.Stats
	return nil
}

// rankFor maps the forming-time layers and carbon content to a deterministic
// rank. Both dimensions are monotone: more layers or more carbon never lowers
// the rank, and identical inputs always produce the same rank.
func rankFor(layers, carbon, baseGrade int) int {
	return baseGrade + layers/8 + carbon/10
}

func validBilletState(state BilletState) bool {
	switch state {
	case BilletFolding, BilletFormed, BilletQuenched, BilletScrapped, BilletCancelled:
		return true
	default:
		return false
	}
}
