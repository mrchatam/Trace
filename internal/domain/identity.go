package domain

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/store"
)

// Actor identity (Loop 3, supersedes the D1 provisional claim model
// when configured).
//
// Zero-config behaviour is unchanged: actor is a claimed string and
// "user" claims the user. That is fine for a solo checkout and is
// documented as a claim, not identity.
//
// When a user public key is configured (.trace/config.json
// user_public_key, set by `trace auth keygen`), user-authority
// actions require an ed25519 signature by the matching private key:
// minting an accepted user-authority decision, superseding /
// retiring / re-layering / reconfirming a user-authority decision,
// accepting or rejecting a proposal that touches one, and seed
// imports that create or alter an accepted user-authority decision.
// An unsigned or badly signed
// "--by user" is rejected with the remedy; agent actions stay
// unsigned and simply cannot reach user authority (they propose).
// The private key never lives in the repo: default
// ~/.config/trace/user.key (0600), override with TRACE_USER_KEY or
// config user_key_path. The public key is safe to commit with the
// config so clones enforce the same identity.
//
// This is harness identity, not PKI: whoever holds the private key
// is the user. It stops an agent process (which does not hold the
// key) from forging user authority by typing --by user; it does not
// stop a human who hands the agent the key.

// UserAction is the canonical signed payload for one user-authority
// action, constructed by the domain layer from resolved state (never
// from raw caller refs) so the signature binds exactly what will be
// written. The CLI signs transparently when the human's private key
// is available (WithTransparentUserSigning); MCP never auto-signs —
// it represents an agent caller and only accepts an explicit
// caller-supplied proof.
type UserAction struct {
	Action    string // decide|supersede|accept|reject|withdraw|retire|relayer|reconfirm|relate|unrelate|retype|rescope|seed-import
	Actor     string
	Target    string // resolved decision UUID (new decision's id for decide)
	Title     string
	Rule      string
	Why       string
	Authority string   // resulting/touched change_authority
	Layer     int      // resulting/touched layer
	ParentID  string   // resolved parent UUID ("" = none)
	AppliesTo []string // resulting/touched scopes; sorted in Payload
	Extra     string   // e.g. relation kind + resolved other-end UUID
}

// Payload renders the canonical bytes that are signed/verified
// (format v2: binds resolved target UUID, authority, layer, parent
// and sorted applies_to, not just title/rule/why). Field order and
// labels are part of the format; changing them invalidates
// outstanding signatures (there are none at rest — signatures are
// presented per action, never stored, so v1 proofs are simply
// rejected and must be re-signed under v2).
func (a UserAction) Payload() []byte {
	scopes := append([]string{}, a.AppliesTo...)
	for i := range scopes {
		scopes[i] = strings.TrimSpace(scopes[i])
	}
	sort.Strings(scopes)
	scopesJSON, _ := json.Marshal(scopes)
	return []byte(strings.Join([]string{
		"trace-user-action/v2",
		"action=" + a.Action,
		"actor=" + strings.TrimSpace(a.Actor),
		"target=" + strings.TrimSpace(a.Target),
		"title=" + strings.TrimSpace(a.Title),
		"rule=" + strings.TrimSpace(a.Rule),
		"why=" + strings.TrimSpace(a.Why),
		"authority=" + strings.TrimSpace(a.Authority),
		fmt.Sprintf("layer=%d", a.Layer),
		"parent=" + strings.TrimSpace(a.ParentID),
		"applies_to=" + string(scopesJSON),
		"extra=" + strings.TrimSpace(a.Extra),
	}, "\n"))
}

// SignUserAction signs a with priv, returning base64 for transport.
func SignUserAction(priv ed25519.PrivateKey, a UserAction) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, a.Payload()))
}

type userProofKey struct{}

// WithUserProof carries a base64 signature for the user-authority
// action performed with this context (accept/reject/retire/relayer/
// supersede/decide). DecideInput.Proof / ChangeInput.Proof take
// precedence when set (batch capture signs per entry).
func WithUserProof(ctx context.Context, proof string) context.Context {
	if strings.TrimSpace(proof) == "" {
		return ctx
	}
	return context.WithValue(ctx, userProofKey{}, proof)
}

type transparentSigningKey struct{}

// WithTransparentUserSigning marks ctx as a direct human CLI
// invocation allowed to sign user-authority actions transparently
// with the private key findable via configuredPath / TRACE_USER_KEY /
// ~/.config/trace/user.key. Only cmd/trace sets this. MCP handlers
// must never set it: trace-mcp is an agent caller, and auto-signing
// there would let any agent mint user authority whenever the key
// happens to exist on the host.
func WithTransparentUserSigning(ctx context.Context, configuredKeyPath string) context.Context {
	return context.WithValue(ctx, transparentSigningKey{}, configuredKeyPath)
}

func proofFrom(ctx context.Context, field string) string {
	if strings.TrimSpace(field) != "" {
		return field
	}
	if ctx != nil {
		if v, ok := ctx.Value(userProofKey{}).(string); ok {
			return v
		}
	}
	return ""
}

// SetUserPublicKey enables signature enforcement for user-authority
// actions. Empty disables (claim mode). Invalid keys are an error,
// never silently ignored — silently dropping a configured key would
// re-open the forgery hole the user closed.
func (s *Service) SetUserPublicKey(b64 string) error {
	b64 = strings.TrimSpace(b64)
	if b64 == "" {
		s.userPubKey = nil
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return &ErrValidation{Msg: "identity: user_public_key must be base64 ed25519 public key (32 bytes); regenerate with: trace auth keygen"}
	}
	s.userPubKey = ed25519.PublicKey(raw)
	return nil
}

// IdentityEnforced reports whether a user public key is configured.
func (s *Service) IdentityEnforced() bool { return len(s.userPubKey) > 0 }

// requireUserProof verifies proof for a user-authority action. No
// configured key → claim mode, always allowed. Configured key →
// valid signature required; when proof is empty and ctx carries
// transparent CLI signing, the domain-constructed action is signed
// here (so resolved fields are bound) before verification.
func (s *Service) requireUserProof(ctx context.Context, action UserAction, proof string) error {
	if !s.IdentityEnforced() {
		return nil
	}
	if strings.TrimSpace(proof) == "" && ctx != nil {
		if keyPath, ok := ctx.Value(transparentSigningKey{}).(string); ok {
			signed, err := SignIfKeyAvailable(keyPath, action)
			if err != nil {
				return &ErrAuthority{
					Authority: "user", Actor: action.Actor,
					Msg: fmt.Sprintf("identity: %s could not sign with the user private key: %v", action.Action, err),
				}
			}
			proof = signed
		}
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(proof))
	if err != nil || len(raw) != ed25519.SignatureSize ||
		!ed25519.Verify(s.userPubKey, action.Payload(), raw) {
		return &ErrAuthority{
			Authority: "user", Actor: action.Actor,
			Msg: fmt.Sprintf("identity: %s claims user authority but no valid user signature was presented (a user public key is configured for this project); sign with the user private key (trace auth keygen creates one; TRACE_USER_KEY points at it) or act as an agent and propose instead", action.Action),
		}
	}
	return nil
}

// GenerateUserKey creates a fresh ed25519 keypair.
func GenerateUserKey() (pubB64 string, priv ed25519.PrivateKey, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", nil, err
	}
	return base64.StdEncoding.EncodeToString(pub), priv, nil
}

// DefaultUserKeyPath is ~/.config/trace/user.key.
func DefaultUserKeyPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "trace", "user.key"), nil
}

// WriteUserKeyFile writes priv base64-encoded with 0600, refusing to
// overwrite unless force.
func WriteUserKeyFile(path string, priv ed25519.PrivateKey, force bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(priv) + "\n")
	return err
}

// LoadUserKeyFile reads a base64 ed25519 private key written by
// WriteUserKeyFile.
func LoadUserKeyFile(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("identity: %s is not a base64 ed25519 private key (trace auth keygen)", path)
	}
	return ed25519.PrivateKey(decoded), nil
}

// FindUserKey locates the private key: TRACE_USER_KEY env, then
// configured path, then the default path. Missing everywhere is not
// an error — it means this process cannot sign as the user, which is
// exactly the agent case.
func FindUserKey(configuredPath string) (ed25519.PrivateKey, string, error) {
	// An explicit TRACE_USER_KEY is authoritative: pointing it at a
	// missing file means "this process holds no user key" (the agent
	// case), never a fallthrough to some other key on disk.
	if env := strings.TrimSpace(os.Getenv("TRACE_USER_KEY")); env != "" {
		priv, err := LoadUserKeyFile(env)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, "", nil
			}
			return nil, env, err
		}
		return priv, env, nil
	}
	candidates := []string{}
	if strings.TrimSpace(configuredPath) != "" {
		candidates = append(candidates, configuredPath)
	}
	if def, err := DefaultUserKeyPath(); err == nil {
		candidates = append(candidates, def)
	}
	for _, path := range candidates {
		priv, err := LoadUserKeyFile(path)
		if err == nil {
			return priv, path, nil
		}
		if !os.IsNotExist(err) {
			return nil, path, err
		}
	}
	return nil, "", nil
}

// SignIfKeyAvailable signs action when a user private key is findable
// (TRACE_USER_KEY / configured path / default path). No key → empty
// proof, no error: the domain layer decides whether that is fatal
// (identity enforced) or fine (claim mode / agent action).
func SignIfKeyAvailable(configuredPath string, action UserAction) (string, error) {
	priv, _, err := FindUserKey(configuredPath)
	if err != nil || priv == nil {
		return "", err
	}
	return SignUserAction(priv, action), nil
}

// NewForProject constructs a Service for a project root, applying the
// configured user public key (identity enforcement) when present.
// Invalid config is an error: never silently fall back to claim mode
// when the user configured identity.
func NewForProject(st *store.Store, projectRoot string) (*Service, error) {
	svc := New(st)
	cfg, _, err := config.Load(projectRoot)
	if err != nil {
		return nil, err
	}
	if err := svc.SetUserPublicKey(cfg.UserPublicKey); err != nil {
		return nil, err
	}
	return svc, nil
}
