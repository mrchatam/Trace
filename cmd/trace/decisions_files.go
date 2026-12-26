package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
)

// Decision files (T34): one markdown file per decision for
// reviewable git diffs. trace/graph.json stays canonical (decision
// files carry no tasks/links/events); see internal/domain
// decision_files.go for format + merge semantics.
//
//	trace decisions export-files <dir> [--json]
//	trace decisions import-files <dir> [--dry-run] [--by <actor>] [--json]
//
// A relative <dir> resolves under the -C project root, like seed
// import paths.

func cmdDecisionsExportFiles(root string, args []string) int {
	fs := flag.NewFlagSet("decisions export-files", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(flagsFirst(args, map[string]bool{})); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions export-files <dir> [--json]\n")
		return exitUsage
	}
	dir, err := resolveSeedPath(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
		return exitFail
	}
	st, svc, code := openGovernanceRead(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	files, err := svc.ExportDecisionFiles()
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
		var val *domain.ErrValidation
		if errors.As(err, &val) {
			return exitUsage
		}
		return exitFail
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
		return exitFail
	}
	names := make([]string, 0, len(files))
	current := map[string]bool{}
	for _, f := range files {
		current[f.Name] = true
		names = append(names, f.Name)
		// Write via temp + rename so a crash never leaves a torn
		// decision file in a committed directory.
		tmp, err := os.CreateTemp(dir, ".trace-decision-*.tmp")
		if err != nil {
			fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
			return exitFail
		}
		if _, err := tmp.WriteString(f.Content); err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
			return exitFail
		}
		if err := tmp.Close(); err != nil {
			os.Remove(tmp.Name())
			fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
			return exitFail
		}
		if err := os.Rename(tmp.Name(), filepath.Join(dir, f.Name)); err != nil {
			os.Remove(tmp.Name())
			fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
			return exitFail
		}
	}
	// Remove stale exports (renamed/removed decisions) so importing
	// the directory cannot resurrect them. Only files that parse as
	// decision files and whose name carries their own short id are
	// touched; anything else in the directory is left alone.
	removed := []string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
		return exitFail
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || current[name] || !strings.HasSuffix(name, ".md") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		parsed, err := domain.ParseDecisionFile(name, string(raw))
		if err != nil || parsed.ShortID == "" ||
			!strings.HasPrefix(name, parsed.ShortID+"-") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			fmt.Fprintf(os.Stderr, "decisions export-files: remove stale %s: %v\n", name, err)
			return exitFail
		}
		removed = append(removed, name)
	}
	sort.Strings(removed)
	if *asJSON {
		out := map[string]any{
			"ok": true, "dir": dir, "count": len(files),
			"files": names, "removed": removed,
		}
		if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "decisions export-files: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	fmt.Printf("exported %d decision file(s) to %s\n", len(files), dir)
	for _, name := range removed {
		fmt.Printf("removed stale %s\n", name)
	}
	return exitOK
}

func cmdDecisionsImportFiles(root string, args []string) int {
	fs := flag.NewFlagSet("decisions import-files", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dryRun := fs.Bool("dry-run", false, "validate and report created/skipped/conflicts, write nothing")
	by := fs.String("by", "", "importing actor for governance validation (default: config actor)")
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(flagsFirst(args, map[string]bool{"by": true})); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions import-files <dir> [--dry-run] [--by <actor>] [--json]\n")
		return exitUsage
	}
	dir, err := resolveSeedPath(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions import-files: %v\n", err)
		return exitFail
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions import-files: %v\n", err)
		return exitFail
	}
	names := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		fmt.Fprintf(os.Stderr, "decisions import-files: no .md decision files in %s\n", dir)
		return exitUsage
	}
	files := make([]domain.DecisionFile, 0, len(names))
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			fmt.Fprintf(os.Stderr, "decisions import-files: %v\n", err)
			return exitFail
		}
		parsed, err := domain.ParseDecisionFile(name, string(raw))
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return exitUsage
		}
		files = append(files, parsed)
	}
	cfg, code := loadCaptureConfig(root, "decisions")
	if code != exitOK {
		return code
	}
	actor := *by
	if actor == "" {
		actor = cfg.Actor
	}
	st, svc, code := openGovernance(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	summary, err := svc.ImportDecisionFiles(context.Background(), files, domain.DecisionFileImportOptions{
		Actor:  actor,
		DryRun: *dryRun,
		Sign: func(action domain.UserAction) string {
			return signUserAction(root, action)
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v (nothing written)\n", err)
		var val *domain.ErrValidation
		if errors.As(err, &val) {
			return exitUsage
		}
		return exitFail
	}
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(summary); err != nil {
			fmt.Fprintf(os.Stderr, "decisions import-files: %v\n", err)
			return exitFail
		}
	} else {
		verb := "imported"
		if *dryRun {
			verb = "dry run:"
		}
		fmt.Printf("%s %d created, %d skipped (identical), %d conflict(s)\n",
			verb, len(summary.Created), len(summary.Skipped), len(summary.Conflicts))
		for _, label := range summary.Created {
			fmt.Printf("  created %s\n", label)
		}
	}
	if summary.HasConflicts() {
		for _, c := range summary.Conflicts {
			fmt.Fprintf(os.Stderr, "decision file conflict: %s (%s) fields differ: %s; stored row unchanged — change decisions via propose/supersede, not by editing the file\n",
				c.File, c.ShortID, strings.Join(c.Fields, ","))
		}
		return exitFail
	}
	return exitOK
}
