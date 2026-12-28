package install

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// resolveAbsBin resolves a binary name/path to an absolute path when
// possible (Phase 4: installed configs must not depend on the
// harness's cwd or ${workspaceFolder} substitution, which Claude
// Code does not perform in .mcp.json). An unresolvable bare name is
// returned unchanged — PATH lookup then remains the harness's job,
// and install output shows exactly what was written.
func resolveAbsBin(bin string) string {
	if bin == "" {
		return bin
	}
	if strings.ContainsRune(bin, filepath.Separator) {
		if abs, err := filepath.Abs(bin); err == nil {
			return abs
		}
		return bin
	}
	if path, err := exec.LookPath(bin); err == nil {
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
		return path
	}
	return bin
}

// mcpBin is the resolved trace-mcp binary for MCP server entries.
func mcpBin(opts InstallOpts) string {
	bin := opts.Bin
	if bin == "" {
		bin = "trace-mcp"
	}
	return resolveAbsBin(bin)
}

// traceBin is the resolved trace CLI binary for hook commands.
// Explicit TraceBin wins; otherwise derive the sibling of a
// trace-mcp path, else the bare name.
func traceBin(opts InstallOpts) string {
	if opts.TraceBin != "" {
		return resolveAbsBin(opts.TraceBin)
	}
	if opts.Bin != "" {
		dir, base := filepath.Split(opts.Bin)
		if base == "trace-mcp" || base == "trace-mcp.exe" {
			return resolveAbsBin(filepath.Join(dir, strings.Replace(base, "trace-mcp", "trace", 1)))
		}
	}
	return resolveAbsBin("trace")
}

// shellQuote single-quotes s when it contains shell-special chars.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, " \t'\"$`\\!#&;|<>*?~()[]{}") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// hookCommand is the installed hook command line: the trace binary
// pinned to the absolute project root, reading hook JSON on stdin.
// hookCommand builds the installed hook command. The harness is
// explicit so hook output uses exactly one field in that harness's
// shape (Claude additionalContext / Cursor agent_message) instead of
// duplicating the packet into both.
func hookCommand(opts InstallOpts, root, verb, harness string) string {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	return shellQuote(traceBin(opts)) + " -C " + shellQuote(absRoot) + " hook " + verb + " --harness " + harness
}

// isTraceHookCommand reports whether a hook command entry is ours
// (current `trace hook …` form or the legacy shell script), so
// install/uninstall replace/remove exactly our entries.
func isTraceHookCommand(cmd string) bool {
	return strings.Contains(cmd, "trace-loop-gate.sh") ||
		strings.Contains(cmd, " hook pre-edit") ||
		strings.Contains(cmd, " hook post-edit")
}
