package domain

import (
	"context"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

const (
	evidenceQueryDefaultLimit = 32
	evidenceQueryMaxLimit     = 64
)

// EvidenceQueryOpts bounds list queries (failed/worked/regressions).
type EvidenceQueryOpts struct {
	TaskID   string
	ChangeID string
	Limit    int
}

// ValidatingTest is a test artifact that validates a symbol or file.
type ValidatingTest struct {
	EdgeProvenance string `json:"edge_provenance"`
	TestFileID     string `json:"test_file_id"`
	TestFilePath   string `json:"test_file_path"`
	TestSymbolID   string `json:"test_symbol_id,omitempty"`
	TestSymbolName string `json:"test_symbol_name,omitempty"`
}

// FailedOutcomeRow is a stored kind=test row with fail or error status.

// WorkedApproachRow is an improvement or passing test outcome.

// RegressionQueryRow is a regression with optional associated change ids.

func clampEvidenceLimit(limit int) int {
	if limit <= 0 {
		return evidenceQueryDefaultLimit
	}
	if limit > evidenceQueryMaxLimit {
		return evidenceQueryMaxLimit
	}
	return limit
}

func (s *Service) validatingTestFromEdge(edge store.CodeEdge) (ValidatingTest, error) {
	fromFile, err := s.store.GetFileByID(edge.FromFileID)
	if err != nil {
		return ValidatingTest{}, err
	}
	row := ValidatingTest{
		EdgeProvenance: edge.Provenance,
		TestFileID:     fromFile.ID,
		TestFilePath:   fromFile.Path,
	}
	if edge.FromSymbolID != nil && strings.TrimSpace(*edge.FromSymbolID) != "" {
		sym, _, err := s.store.GetSymbolByID(*edge.FromSymbolID)
		if err != nil {
			return ValidatingTest{}, err
		}
		row.TestSymbolID = sym.ID
		row.TestSymbolName = sym.Name
	}
	return row, nil
}

// ListTestsValidatingSymbol returns tests with reverse validates edges to symbolID.
func (s *Service) ListTestsValidatingSymbol(ctx context.Context, symbolID string) ([]ValidatingTest, error) {
	_ = ctx
	symbolID = strings.TrimSpace(symbolID)
	if symbolID == "" {
		return nil, &ErrValidation{Msg: "symbol id is required"}
	}
	if _, _, err := s.store.GetSymbolByID(symbolID); err != nil {
		return nil, err
	}
	edges, err := s.store.ListValidatesForSymbol(symbolID)
	if err != nil {
		return nil, err
	}
	out := make([]ValidatingTest, 0, len(edges))
	for _, e := range edges {
		row, err := s.validatingTestFromEdge(e)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// ListTestsValidatingFile resolves path to a file and returns validating tests.
func (s *Service) ListTestsValidatingFile(ctx context.Context, path string) ([]ValidatingTest, error) {
	_ = ctx
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, &ErrValidation{Msg: "file path is required"}
	}
	f, err := s.store.GetFileByPath(path)
	if err != nil {
		return nil, err
	}
	edges, err := s.store.ListValidatesForFile(f.ID)
	if err != nil {
		return nil, err
	}
	out := make([]ValidatingTest, 0, len(edges))
	for _, e := range edges {
		row, err := s.validatingTestFromEdge(e)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}
