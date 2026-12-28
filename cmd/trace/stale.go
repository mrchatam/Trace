package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
)

// cmdStale implements `trace stale [--json] [--assumption-age-days N]`:
// deterministic staleness scan (#130/#132) — accepted decisions whose
// observed files changed in git since they were made/reconfirmed,
// dependency versions in go.mod/package.json that no longer match the
// versions decision/assumption text mentions, and old active
// assumptions whose linked files moved. Ranked advisory findings with
// evidence and remedy (reconfirm vs supersede); writes nothing, no
// network, no LLM. MCP mirror: trace_decide action=stale.
func cmdStale(root string, args []string) int {
	fs := flag.NewFlagSet("stale", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	ageDays := fs.Int("assumption-age-days", 90, "assumption age threshold in days (with linked-file changes; 2x flags on age alone)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *ageDays <= 0 {
		fmt.Fprintf(os.Stderr, "usage: trace stale [--json] [--assumption-age-days N]\n")
		return exitUsage
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "stale: %v\n", err)
		return exitFail
	}
	st, svc, code := openGovernanceRead(root, "stale")
	if st == nil {
		return code
	}
	defer st.Close()
	rep, err := svc.Staleness(context.Background(), domain.StaleOptions{
		Root: abs, AssumptionMaxAgeDays: *ageDays,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "stale: %v\n", err)
		return exitFail
	}
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "stale": rep}); err != nil {
			fmt.Fprintf(os.Stderr, "stale: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if rep.Count == 0 {
		fmt.Printf("No staleness candidates (%d accepted decisions, %d assumptions, %d dependencies scanned). %s\n",
			rep.Scanned["accepted_decisions"], rep.Scanned["assumptions"], rep.Scanned["dependencies"], rep.Note)
		return exitOK
	}
	// Counts first, top findings capped (benchmark point 5);
	// --json carries the complete ranked list.
	fmt.Println(rep.Summary)
	const maxShown = 20
	for i, f := range rep.Findings {
		if i >= maxShown {
			fmt.Printf("…and %d more finding(s); full list: trace stale --json\n", len(rep.Findings)-maxShown)
			break
		}
		fmt.Printf("[%s %d] %s\n  evidence: %s\n  remedy: %s\n",
			f.Severity, f.Score, f.Summary, strings.Join(f.Evidence, "; "), f.Remedy)
	}
	fmt.Println(rep.Note)
	return exitOK
}
