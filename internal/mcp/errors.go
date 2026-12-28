package mcp

import (
	"errors"
	"fmt"

	"github.com/mrchatam/Trace/internal/store"
)

// wrapToolErr is the single MCP error-mapping point. It renders a
// missing row with the entity type actually queried and never leaks
// driver text; every other error passes through untouched.
func wrapToolErr(tool string, err error) error {
	if err == nil {
		return nil
	}
	var nf *store.NotFoundError
	if errors.As(err, &nf) {
		return fmt.Errorf("%s: no %s %q", tool, nf.Entity, nf.ID)
	}
	return fmt.Errorf("%s: %w", tool, err)
}
