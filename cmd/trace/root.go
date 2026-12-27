package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// run dispatches CLI args. Global -C/--project may precede the command.
func run(args []string) int {
	root, rest, err := parseGlobal(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return exitUsage
	}
	if len(rest) == 0 {
		printHelp(os.Stdout)
		return exitOK
	}

	cmd := rest[0]
	cmdArgs := rest[1:]
	// --json is accepted by every command. Governance commands and
	// timeline define it themselves (human default -> JSON); all other
	// commands already emit JSON (or plain text) by default, so the
	// flag is a no-op there and stripped before dispatch.
	switch cmd {
	case "decide", "rules", "decisions", "propose", "supersede", "accept", "reject", "timeline", "config", "extract", "session", "whoami", "actors", "claim", "stale", "route":
	default:
		cmdArgs = stripJSONFlag(cmdArgs)
	}

	if key, ok := helpRequest(cmd, cmdArgs); ok {
		printCommandUsage(os.Stdout, key)
		return exitOK
	}
	switch cmd {
	case "help", "-h", "--help":
		if len(cmdArgs) > 0 {
			if _, ok := commandUsage[cmdArgs[0]]; ok {
				printCommandUsage(os.Stdout, strings.Join(cmdArgs, " "))
				return exitOK
			}
		}
		printHelp(os.Stdout)
		return exitOK
	case "version", "--version", "-version":
		fmt.Println(version)
		return exitOK
	case "init":
		return cmdInit(root, cmdArgs)
	case "index":
		return cmdIndex(root, cmdArgs, "index")
	case "reindex":
		return cmdIndex(root, cmdArgs, "reindex")
	case "add":
		return cmdAdd(root, cmdArgs)
	case "link":
		return cmdLink(root, cmdArgs)
	case "graph":
		return cmdGraph(root, cmdArgs)
	case "transition":
		return cmdTransition(root, cmdArgs)
	case "review":
		return cmdReview(root, cmdArgs)
	case "impact":
		return cmdImpact(root, cmdArgs)
	case "seed":
		return cmdSeed(root, cmdArgs)
	case "tasks":
		return cmdTasks(root, cmdArgs)
	case "why":
		return cmdWhy(root, cmdArgs)
	case "context":
		return cmdContext(root, cmdArgs)
	case "explore":
		// Removed (T32): explore only composed context+search+why+
		// neighborhood without governance value. Compose instead.
		fmt.Fprintf(os.Stderr, "trace explore was removed: use trace context <task-ref>, trace search <query>, and trace why <type> <ref>\n")
		return exitUsage
	case "gate":
		return cmdGate(root, cmdArgs)
	case "migrate":
		return cmdMigrate(root, cmdArgs)
	case "backup":
		return cmdBackup(root, cmdArgs)
	case "restore":
		return cmdRestore(root, cmdArgs)
	case "auth":
		return cmdAuth(root, cmdArgs)
	case "install":
		return cmdInstall(root, cmdArgs)
	case "merge-driver":
		return cmdMergeDriver(cmdArgs)
	case "search":
		return cmdSearch(root, cmdArgs)
	case "decide":
		return cmdDecide(root, cmdArgs)
	case "extract":
		return cmdExtract(root, cmdArgs)
	case "rules":
		return cmdRules(root, cmdArgs)
	case "decisions":
		return cmdDecisions(root, cmdArgs)
	case "propose":
		return cmdChange(root, cmdArgs, true)
	case "supersede":
		return cmdChange(root, cmdArgs, false)
	case "accept":
		return cmdAcceptReject(root, cmdArgs, true)
	case "reject":
		return cmdAcceptReject(root, cmdArgs, false)
	case "config":
		return cmdConfig(root, cmdArgs)
	case "record":
		return cmdRecord(root, cmdArgs)
	case "session":
		return cmdSession(root, cmdArgs)
	case "whoami":
		return cmdWhoami(root, cmdArgs)
	case "actors":
		return cmdActors(root, cmdArgs)
	case "claim":
		return cmdClaim(root, cmdArgs)
	case "stale":
		return cmdStale(root, cmdArgs)
	case "route":
		return cmdRoute(root, cmdArgs)
	case "timeline":
		return cmdTimeline(root, cmdArgs)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printHelp(os.Stderr)
		return exitUsage
	}
}

func parseGlobal(args []string) (root string, rest []string, err error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", nil, err
	}
	root = cwd
	i := 0
	for i < len(args) {
		a := args[i]
		switch {
		case a == "-C" || a == "--project":
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("flag %s requires a directory argument", a)
			}
			root = args[i+1]
			i += 2
		case strings.HasPrefix(a, "-C="):
			root = strings.TrimPrefix(a, "-C=")
			i++
		case strings.HasPrefix(a, "--project="):
			root = strings.TrimPrefix(a, "--project=")
			i++
		default:
			return root, args[i:], nil
		}
	}
	return root, nil, nil
}

func resolveRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	return abs, nil
}
