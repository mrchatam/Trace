package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/indexwalk"
	"github.com/mrchatam/Trace/internal/store"
)

const authUsage = "usage: trace auth keygen [--key <path>] [--force] | status | set <token> | clear\n"

func cmdAuth(root string, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "%s", authUsage)
		return exitUsage
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "auth: %v\n", err)
		return exitFail
	}
	switch args[0] {
	case "keygen":
		return cmdAuthKeygen(abs, args[1:])
	case "set":
		if len(args) != 2 {
			fmt.Fprintf(os.Stderr, "usage: trace auth set <token>\n")
			return exitUsage
		}
		if err := store.SetAccessToken(abs, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "auth set: %v\n", err)
			return exitFail
		}
		fmt.Println("enabled")
		return exitOK
	case "clear":
		if len(args) != 1 {
			fmt.Fprintf(os.Stderr, "usage: trace auth clear\n")
			return exitUsage
		}
		if err := store.ClearAccessToken(abs); err != nil {
			fmt.Fprintf(os.Stderr, "auth clear: %v\n", err)
			return exitFail
		}
		fmt.Println("disabled")
		return exitOK
	case "status":
		if len(args) != 1 {
			fmt.Fprintf(os.Stderr, "usage: trace auth status\n")
			return exitUsage
		}
		enabled, err := store.AccessTokenEnabled(abs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "auth status: %v\n", err)
			return exitFail
		}
		if enabled {
			fmt.Println("access token: enabled")
		} else {
			fmt.Println("access token: disabled")
		}
		cfg, _, err := config.Load(abs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "auth status: %v\n", err)
			return exitFail
		}
		if cfg.UserPublicKey == "" {
			fmt.Println("user identity: claim mode (no user_public_key; --by user is unverified). Enable: trace auth keygen")
		} else {
			fmt.Printf("user identity: enforced (user_public_key %s…)\n", cfg.UserPublicKey[:16])
			if _, path, err := domain.FindUserKey(cfg.UserKeyPath); err == nil && path != "" {
				fmt.Printf("user private key: found at %s (this process can sign as user)\n", path)
			} else {
				fmt.Println("user private key: not found (this process cannot sign as user; agent actions only)")
			}
		}
		return exitOK
	default:
		fmt.Fprintf(os.Stderr, "unknown auth subcommand: %s\n", args[0])
		fmt.Fprintf(os.Stderr, "%s", authUsage)
		return exitUsage
	}
}

// cmdAuthKeygen creates the user keypair: private key to a 0600 file
// outside the repo (default ~/.config/trace/user.key), public key
// into .trace/config.json user_public_key. From then on,
// user-authority actions require a signature; unsigned --by user is
// rejected. Commit the config (public key) so clones enforce the
// same identity; never commit the private key. The output names the
// two traps in that commit: a .gitignore that swallows all of
// .trace/ (config included) and local-only config fields that must
// not ride along with the public key.
func cmdAuthKeygen(abs string, args []string) int {
	fs := flag.NewFlagSet("auth keygen", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	keyPath := fs.String("key", "", "private key path (default ~/.config/trace/user.key)")
	force := fs.Bool("force", false, "overwrite an existing private key (rotates identity; old signatures stop verifying)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace auth keygen [--key <path>] [--force]\n")
		return exitUsage
	}
	path := *keyPath
	if path == "" {
		def, err := domain.DefaultUserKeyPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "auth keygen: %v\n", err)
			return exitFail
		}
		path = def
	}
	cfg, _, err := config.Load(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "auth keygen: %v\n", err)
		return exitFail
	}
	if cfg.UserPublicKey != "" && !*force {
		fmt.Fprintf(os.Stderr, "auth keygen: user_public_key already configured; --force rotates the identity (existing private key holders lose user authority)\n")
		return exitFail
	}
	pub, priv, err := domain.GenerateUserKey()
	if err != nil {
		fmt.Fprintf(os.Stderr, "auth keygen: %v\n", err)
		return exitFail
	}
	if err := domain.WriteUserKeyFile(path, priv, *force); err != nil {
		fmt.Fprintf(os.Stderr, "auth keygen: %v (use --force to overwrite)\n", err)
		return exitFail
	}
	cfg.UserPublicKey = pub
	if *keyPath != "" {
		cfg.UserKeyPath = *keyPath
	}
	if err := config.Save(abs, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "auth keygen: %v\n", err)
		return exitFail
	}
	fmt.Printf("user identity enforced for this project\n")
	fmt.Printf("  private key: %s (0600, keep out of the repo; TRACE_USER_KEY overrides)\n", path)
	fmt.Printf("  public key:  %s (in .trace/config.json user_public_key)\n", pub)
	fmt.Println("  commit .trace/config.json so clones enforce it; keep the rest of .trace/ local")
	if indexwalk.GitIgnored(abs, ".trace/config.json") && !configTrackedByGit(abs) {
		fmt.Println("  warning: git currently ignores .trace/config.json, so it will not show up to commit.")
		fmt.Println("  If .gitignore has a `.trace/` line, replace it with:")
		fmt.Println("    .trace/*")
		fmt.Println("    !.trace/config.json")
	}
	if local := localOnlyConfigFields(cfg); len(local) > 0 {
		fmt.Printf("  before committing, remove local-only fields from .trace/config.json: %s\n", strings.Join(local, ", "))
	}
	fmt.Println("  user-authority actions now require a signature; agents propose instead of forging --by user")
	return exitOK
}

// localOnlyConfigFields names config fields that describe this
// checkout/agent/session rather than the project. They must not be
// committed alongside user_public_key: a committed actor/session
// would misattribute every clone's work, and user_key_path points
// at one machine's private key location.
func localOnlyConfigFields(cfg config.Config) []string {
	var out []string
	if cfg.Actor != "" {
		out = append(out, "actor")
	}
	if cfg.DefaultModel != "" {
		out = append(out, "default_model")
	}
	if cfg.UserKeyPath != "" {
		out = append(out, "user_key_path")
	}
	if cfg.SessionID != "" {
		out = append(out, "session_id")
	}
	if cfg.ParentSessionID != "" {
		out = append(out, "parent_session_id")
	}
	if cfg.SpawnedBy != "" {
		out = append(out, "spawned_by")
	}
	return out
}

// configTrackedByGit reports whether .trace/config.json is already
// in the git index. A tracked file commits fine even when an ignore
// pattern also matches it, so the gitignore warning would be noise.
func configTrackedByGit(abs string) bool {
	cmd := exec.Command("git", "-C", abs, "ls-files", "--error-unmatch", "--", ".trace/config.json")
	return cmd.Run() == nil
}
