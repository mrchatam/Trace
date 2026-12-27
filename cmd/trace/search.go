package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mrchatam/Trace/internal/compiler"
	"github.com/mrchatam/Trace/internal/retrieval"
	"github.com/mrchatam/Trace/internal/store"
)

// searchResponse mirrors MCP trace_search (#149/#153): matcher,
// query_note and graph_sync_honesty ride along so an operator query
// or an unindexed/stale codegraph is never silently read as
// "nothing matches".
type searchResponse struct {
	OK               bool                       `json:"ok"`
	Hits             []retrieval.Hit            `json:"hits"`
	Count            int                        `json:"count"`
	Limit            int                        `json:"limit"`
	Matcher          string                     `json:"matcher"`
	Kind             string                     `json:"kind"`
	QueryNote        string                     `json:"query_note,omitempty"`
	GraphSyncHonesty *compiler.GraphSyncHonesty `json:"graph_sync_honesty,omitempty"`
}

// searchOperatorsNotice mirrors the MCP wording for an operator
// query AND-joined under matcher=and.
const searchOperatorsNotice = "query contains FTS operators (AND/OR/NOT/NEAR/*); under matcher=and they are AND-joined as search terms — pass --matcher ops to use them as FTS5 operators"

func cmdSearch(root string, args []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	limit := fs.Int("limit", 0, "max hits (default 32, cap 64)")
	kindFlag := fs.String("kind", "all", "decision|task|symbol|all (default all, decisions-first)")
	matcherFlag := fs.String("matcher", "and", "and|ops; default and (AND-joined terms); ops honors AND|OR|NOT|NEAR, \"phrase\", trailing *")
	if err := fs.Parse(flagsFirst(args, map[string]bool{"limit": true, "kind": true, "matcher": true})); err != nil {
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace search <query> [--limit N] [--kind decision|task|symbol|all] [--matcher and|ops]\n")
		return exitUsage
	}
	kind, err := retrieval.ParseSearchKind(*kindFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return exitUsage
	}
	matcher, err := store.ParseMatchMode(*matcherFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return exitUsage
	}
	query := strings.TrimSpace(fs.Arg(0))

	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return exitFail
	}
	defer st.Close()

	effectiveLimit := *limit
	if effectiveLimit <= 0 {
		effectiveLimit = 32
	}
	if effectiveLimit > 64 {
		effectiveLimit = 64
	}
	resp := searchResponse{
		OK: true, Hits: []retrieval.Hit{}, Count: 0,
		Limit: effectiveLimit, Matcher: matcher.String(), Kind: kind,
		GraphSyncHonesty: compiler.GraphSyncHonestyFor(st),
	}
	if query != "" {
		hits, compiled, err := retrieval.New(st).SearchWithQuery(context.Background(), query, retrieval.SearchOptions{
			Limit: effectiveLimit, Matcher: matcher, Kind: kind,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "search: %v\n", err)
			return exitFail
		}
		if hits == nil {
			hits = []retrieval.Hit{}
		}
		resp.Hits = hits
		resp.Count = len(hits)
		if compiled.Fallback != "" {
			resp.QueryNote = compiled.Fallback
		} else if compiled.SawOperator && matcher != store.MatchOps {
			resp.QueryNote = searchOperatorsNotice
		}
	}

	if err := json.NewEncoder(os.Stdout).Encode(resp); err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return exitFail
	}
	return exitOK
}
