package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
)

// cmdMergeDriver implements the git merge driver contract:
// trace merge-driver %O %A %B [%P]
// %O ancestor, %A ours (result written here), %B theirs, %P pathname.
// Exit 0 = clean semantic merge; nonzero = conflict, result in %A
// carries an embedded "_merge_conflicts" report.
func cmdMergeDriver(args []string) int {
	if len(args) < 3 || len(args) > 4 {
		fmt.Fprintf(os.Stderr, "usage: trace merge-driver <ancestor> <ours> <theirs> [pathname]\n")
		return exitUsage
	}
	read := func(p string) []byte {
		b, _ := os.ReadFile(p)
		return b
	}
	res, err := domain.MergeSeedDocuments(read(args[0]), read(args[1]), read(args[2]))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return exitFail
	}
	if err := os.WriteFile(args[1], res.Merged, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "merge-driver: write result: %v\n", err)
		return exitFail
	}
	for _, n := range res.Notes {
		fmt.Fprintf(os.Stderr, "merge-driver: %s\n", n)
	}
	if len(res.Conflicts) > 0 {
		path := "trace/graph.json"
		if len(args) == 4 {
			path = args[3]
		}
		fmt.Fprintf(os.Stderr, "merge-driver: %d conflict(s) in %s — resolve fields, delete \"_merge_conflicts\", git add:\n", len(res.Conflicts), path)
		for _, c := range res.Conflicts {
			loc := c.Collection + " " + c.ID
			if c.Field != "" {
				loc += "." + c.Field
			}
			fmt.Fprintf(os.Stderr, "  %s: %s\n", loc, c.Reason)
		}
		return 1
	}
	return exitOK
}

const mergeDriverAttrLine = "trace/graph.json merge=trace"

// cmdInstallMergeDriver wires the driver: .gitattributes (committed,
// shared) + git config merge.trace.driver (local, per clone).
// Without --write it only prints the plan.
func cmdInstallMergeDriver(projectRoot string, args []string) int {
	write := false
	bin := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--write":
			write = true
		case args[i] == "--bin" && i+1 < len(args):
			i++
			bin = args[i]
		case strings.HasPrefix(args[i], "--bin="):
			bin = strings.TrimPrefix(args[i], "--bin=")
		default:
			fmt.Fprintf(os.Stderr, "usage: trace install merge-driver [--write] [--bin path]\n")
			return exitUsage
		}
	}
	if bin == "" {
		if exe, err := os.Executable(); err == nil {
			bin = exe
		} else {
			bin = "trace"
		}
	}
	driver := shellQuote(bin) + " merge-driver %O %A %B %P"
	if !write {
		fmt.Printf("plan (re-run with --write):\n  .gitattributes += %q\n  git config merge.trace.name %q\n  git config merge.trace.driver %q\n",
			mergeDriverAttrLine, "Trace seed semantic merge", driver)
		return exitOK
	}
	attrPath := filepath.Join(projectRoot, ".gitattributes")
	existing, _ := os.ReadFile(attrPath)
	if !hasAttrLine(string(existing), mergeDriverAttrLine) {
		content := string(existing)
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += mergeDriverAttrLine + "\n"
		if err := os.WriteFile(attrPath, []byte(content), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "install merge-driver: %v\n", err)
			return exitFail
		}
		fmt.Printf("wrote %s\n", attrPath)
	} else {
		fmt.Printf("%s already has %q\n", attrPath, mergeDriverAttrLine)
	}
	for _, kv := range [][2]string{
		{"merge.trace.name", "Trace seed semantic merge"},
		{"merge.trace.driver", driver},
	} {
		cmd := exec.Command("git", "-C", projectRoot, "config", kv[0], kv[1])
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "install merge-driver: git config %s: %v: %s\n", kv[0], err, strings.TrimSpace(string(out)))
			return exitFail
		}
		fmt.Printf("git config %s = %s\n", kv[0], kv[1])
	}
	return exitOK
}

func hasAttrLine(content, line string) bool {
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}

func shellQuote(s string) string {
	if !strings.ContainsAny(s, " \t'\"$`\\") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
