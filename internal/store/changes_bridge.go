package store

// Temporary bridge (strip stage B): changes/effects domain+store are cut,
// but outcomes/regressions/impact-compare (cut in B3/B4) still reference
// these types. Queries return empty/not-found; delete this file with them.

const (
	ChangeStatusOpen       = "OPEN"
	ChangeStatusRecorded   = "RECORDED"
	ChangeStatusCompared   = "COMPARED"
	ChangeStatusSuperseded = "SUPERSEDED"
)

const (
	EffectComparisonNone               = ""
	EffectComparisonSupported          = "supported"
	EffectComparisonPartiallySupported = "partially_supported"
	EffectComparisonContradicted       = "contradicted"
)

type Change struct {
	ID             string
	TaskID         string
	GitCommit      string
	ParentChangeID string
	Actor          string
	Reason         string
	Status         string
	SourceType     string
	Confidence     float64
	CreatedAt      string
	UpdatedAt      string
	LastVerifiedAt *string
	RowID          int64
}

type ChangePath struct {
	ChangeID string
	Path     string
	Status   string
	SymbolID string
}

type Effect struct {
	ID         string
	ChangeID   string
	Dimension  string
	Expected   string
	Actual     string
	Comparison string
	Confidence float64
	SourceType string
	CreatedAt  string
	UpdatedAt  string
}

func (s *Store) GetChange(id string) (Change, error) { return s.getChange(id) }
func (s *Store) GetEffect(id string) (Effect, error) { return s.getEffect(id) }
func (s *Store) ListChangesByTaskID(taskID string) ([]Change, error) {
	return s.ListChangesByTaskIDReal(taskID)
}
func (s *Store) ListChangePaths(changeID string) ([]ChangePath, error) {
	return s.listChangePathsReal(changeID)
}
