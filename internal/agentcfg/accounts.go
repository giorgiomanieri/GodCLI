package agentcfg

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultAccount is the name of the CLI's own folder (~/.claude, ~/.codex).
const DefaultAccount = "default"

// Dirs are the folders the CLIs use when GodCLI changes nothing.
type Dirs struct {
	Home    string
	DataDir string
	// ClaudeDir is CLAUDE_CONFIG_DIR or ~/.claude; ClaudeJSON its .claude.json
	// (~/.claude.json unless CLAUDE_CONFIG_DIR is set).
	ClaudeDir, ClaudeJSON string
	// CodexDir is CODEX_HOME or ~/.codex.
	CodexDir string
}

// DefaultDirs follows CLAUDE_CONFIG_DIR and CODEX_HOME like the CLIs do.
func DefaultDirs(dataDir string) Dirs {
	home, _ := os.UserHomeDir()
	d := Dirs{Home: home, DataDir: dataDir, ClaudeDir: filepath.Join(home, ".claude"), ClaudeJSON: filepath.Join(home, ".claude.json"),
		CodexDir: filepath.Join(home, ".codex")}
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		v = filepath.Clean(v)
		d.ClaudeDir, d.ClaudeJSON = v, filepath.Join(v, ".claude.json")
	}
	if v := os.Getenv("CODEX_HOME"); v != "" {
		d.CodexDir = filepath.Clean(v)
	}
	return d
}

// Account is one folder an agent keeps its login, settings and sessions in.
type Account struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Default  bool   `json:"default"`
	Dir      string `json:"dir"`
	Active   bool   `json:"active"`
	// What the CLI's files say about the login (never a token).
	SignedIn     bool   `json:"signedIn"`
	Method       string `json:"method,omitempty"` // subscription | apiKey
	Email        string `json:"email,omitempty"`
	Plan         string `json:"plan,omitempty"`
	Organization string `json:"organization,omitempty"`
}

func validProvider(p string) bool { return p == "claude" || p == "codex" }

// validProfile accepts profile names: lower-case letters, digits, "-" and "_".
func validProfile(s string) bool {
	if s == "" || len(s) > 32 || s == DefaultAccount || s == "active" {
		return false
	}
	for i, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || i > 0 && (r == '-' || r == '_')) {
			return false
		}
	}
	return true
}

func (s *Service) profilesRoot(provider string) string {
	return filepath.Join(s.Dirs.DataDir, "accounts", provider)
}

func (s *Service) defaultDir(provider string) string {
	if provider == "claude" {
		return s.Dirs.ClaudeDir
	}
	return s.Dirs.CodexDir
}

// Profiles are the accounts of an agent: its own folder first, then GodCLI's profiles by name.
func (s *Service) Profiles(provider string) []Account {
	out := []Account{{Provider: provider, Name: DefaultAccount, Default: true, Dir: s.defaultDir(provider)}}
	entries, _ := os.ReadDir(s.profilesRoot(provider))
	var names []string
	for _, e := range entries {
		if e.IsDir() && e.Type()&os.ModeSymlink == 0 && validProfile(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, Account{Provider: provider, Name: n, Dir: filepath.Join(s.profilesRoot(provider), n)})
	}
	return out
}

func (s *Service) profile(provider, name string) (Account, error) {
	for _, a := range s.Profiles(provider) {
		if a.Name == name {
			return a, nil
		}
	}
	return Account{}, errNotFound("account")
}

// Active is the account new sessions of the agent start with.
func (s *Service) Active(ctx context.Context, provider string) Account {
	var name string
	if s.DB != nil {
		_ = s.DB.QueryRowContext(ctx, "SELECT name FROM agentcfg_active WHERE provider = ?", provider).Scan(&name)
	}
	if name != "" {
		if a, err := s.profile(provider, name); err == nil {
			return a
		}
	}
	a, _ := s.profile(provider, DefaultAccount)
	return a
}

// Accounts lists the accounts with what their files say about the login.
func (s *Service) Accounts(ctx context.Context, provider string) ([]Account, error) {
	if !validProvider(provider) {
		return nil, errNotFound("agent")
	}
	active := s.Active(ctx, provider).Name
	list := s.Profiles(provider)
	for i := range list {
		list[i].Active = list[i].Name == active
		s.readLogin(&list[i])
	}
	return list, nil
}

// AddAccount creates an empty profile; the login then happens in its terminal.
func (s *Service) AddAccount(provider, name string) (Account, error) {
	if !validProvider(provider) {
		return Account{}, errNotFound("agent")
	}
	if !validProfile(name) {
		return Account{}, errf(400, "ACCOUNT_NAME_INVALID", "use 1 to 32 lower-case letters, digits, - or _")
	}
	dir := filepath.Join(s.profilesRoot(provider), name)
	if _, err := os.Lstat(dir); err == nil {
		return Account{}, errf(409, "ACCOUNT_EXISTS", "an account with this name exists already")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Account{}, err
	}
	return Account{Provider: provider, Name: name, Dir: dir}, nil
}

// RemoveAccount moves a profile GodCLI created to the Recycle Bin (its
// sessions with it). The CLI's own folder is never removed.
func (s *Service) RemoveAccount(ctx context.Context, provider, name string) error {
	if !validProvider(provider) {
		return errNotFound("agent")
	}
	if name == DefaultAccount {
		return errf(400, "ACCOUNT_DEFAULT", "the default account is the CLI's own folder: GodCLI does not remove it")
	}
	if !validProfile(name) {
		return errNotFound("account")
	}
	root := s.profilesRoot(provider)
	dir := filepath.Join(root, name)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !realWithin(root, dir) {
		return errNotFound("account")
	}
	if s.InUse != nil && s.InUse(provider, dir) {
		return errf(409, "ACCOUNT_IN_USE", "a session of this account is open in GodCLI: close it first")
	}
	if err := s.trash(dir); err != nil {
		return err
	}
	if s.DB != nil {
		_, _ = s.DB.ExecContext(ctx, "DELETE FROM agentcfg_active WHERE provider = ? AND name = ?", provider, name)
	}
	return nil
}

// SetActive chooses the account new sessions start with.
func (s *Service) SetActive(ctx context.Context, provider, name string) error {
	if !validProvider(provider) {
		return errNotFound("agent")
	}
	if _, err := s.profile(provider, name); err != nil {
		return err
	}
	if s.DB == nil {
		return errors.New("no database")
	}
	if name == DefaultAccount {
		_, err := s.DB.ExecContext(ctx, "DELETE FROM agentcfg_active WHERE provider = ?", provider)
		return err
	}
	_, err := s.DB.ExecContext(ctx, "INSERT INTO agentcfg_active (provider, name) VALUES (?, ?) ON CONFLICT(provider) DO UPDATE SET name = excluded.name", provider, name)
	return err
}

// EnvFor is what a terminal of this account adds to its environment.
func EnvFor(a Account) []string {
	if a.Default {
		return nil
	}
	if a.Provider == "claude" {
		return []string{"CLAUDE_CONFIG_DIR=" + a.Dir}
	}
	return []string{"CODEX_HOME=" + a.Dir}
}

// claudeJSON is the .claude.json of a Claude account.
func (s *Service) claudeJSON(a Account) string {
	if a.Default {
		return s.Dirs.ClaudeJSON
	}
	return filepath.Join(a.Dir, ".claude.json")
}

// ProfileOf is the account whose folder holds a transcript (the default one otherwise).
func (s *Service) ProfileOf(provider, transcript string) Account {
	sub := "projects"
	if provider == "codex" {
		sub = "sessions"
	}
	list := s.Profiles(provider)
	if transcript != "" {
		p := filepath.Clean(transcript)
		for _, a := range list[1:] {
			if within(filepath.Join(a.Dir, sub), p) {
				return a
			}
		}
	}
	return list[0]
}

// readLogin fills in what the CLI's files say about who is signed in. Only
// the fields named here are decoded: tokens are never read into memory as text.
func (s *Service) readLogin(a *Account) {
	if a.Provider == "claude" {
		var creds struct {
			OAuth *struct {
				AccessToken      json.RawMessage `json:"accessToken"`
				SubscriptionType string          `json:"subscriptionType"`
			} `json:"claudeAiOauth"`
		}
		if data, err := readFile(filepath.Join(a.Dir, ".credentials.json")); err == nil && data != nil {
			_ = json.Unmarshal(data, &creds)
		}
		var cfg struct {
			OAuthAccount *struct {
				Email string `json:"emailAddress"`
				Org   string `json:"organizationName"`
			} `json:"oauthAccount"`
			PrimaryAPIKey json.RawMessage `json:"primaryApiKey"`
		}
		if data, err := readFile(s.claudeJSON(*a)); err == nil && data != nil {
			_ = json.Unmarshal(data, &cfg)
		}
		if creds.OAuth != nil && len(creds.OAuth.AccessToken) > 2 {
			a.SignedIn, a.Method, a.Plan = true, "subscription", creds.OAuth.SubscriptionType
		}
		if cfg.OAuthAccount != nil {
			a.Email, a.Organization = cfg.OAuthAccount.Email, cfg.OAuthAccount.Org
			if a.Email != "" && !a.SignedIn {
				// macOS keeps the token in the keychain: the account is what shows the login.
				a.SignedIn, a.Method = true, "subscription"
			}
		}
		if !a.SignedIn && len(cfg.PrimaryAPIKey) > 2 {
			a.SignedIn, a.Method = true, "apiKey"
		}
		return
	}
	var auth struct {
		APIKey json.RawMessage `json:"OPENAI_API_KEY"`
		Tokens *struct {
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	data, err := readFile(filepath.Join(a.Dir, "auth.json"))
	if err != nil || data == nil || json.Unmarshal(data, &auth) != nil {
		return
	}
	if auth.Tokens != nil && auth.Tokens.IDToken != "" {
		a.SignedIn, a.Method = true, "subscription"
		a.Email, a.Plan = idTokenClaims(auth.Tokens.IDToken)
		auth.Tokens.IDToken = ""
	} else if len(auth.APIKey) > 2 && string(auth.APIKey) != "null" {
		a.SignedIn, a.Method = true, "apiKey"
	}
}

// idTokenClaims reads the email and ChatGPT plan from an OpenAI id token's
// payload (shown only, so the signature is not checked).
func idTokenClaims(tok string) (email, plan string) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || len(parts[1]) > 64<<10 {
		return "", ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", ""
	}
	var claims struct {
		Email string `json:"email"`
		Auth  struct {
			Plan string `json:"chatgpt_plan_type"`
		} `json:"https://api.openai.com/auth"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return "", ""
	}
	return claims.Email, claims.Auth.Plan
}
