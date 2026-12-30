package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Automatic effort: with "Auto" in the composer, each Claude prompt is first
// rated by Haiku with a fixed framework, and the session runs it at that
// level (the CLI starts with it, or /effort moves a running one).

const effortFramework = `You pick the effort level an AI assistant (Claude) should use for one prompt. Effort sets how much time, reading and checking Claude spends, and how many decisions it makes alone. It is not how smart Claude is.
Ask these four questions in this order and stop at the first yes:
1. Will the person go back and forth with Claude on this, or is it a simple task? Then low.
   Examples: brainstorming options, quick rewrites, sorting or tagging items, short answers, rough first drafts, small tweaks, simple questions.
   Not low when a wrong answer would cost money, a client or trust, however short the task or the answer: then go on to question 2.
2. Would a hidden mistake cost money, a client, trust or a wrong decision? Then high.
   Examples: checking numbers across sources, open-ended analysis, reviewing a contract for risk, fact-checking, long documents, verifying and testing work, fixing a hard bug.
3. Is the person handing off a long, hard and critical job and walking away, with no time to answer questions? All three must be true. Then xhigh. Answer max only when the prompt asks for the deepest possible work and says it is critical.
4. Everything else is medium: everyday writing, repurposing content, meeting summaries with decisions and next steps, standard reports in a set format, quick research. If you are not sure, medium.
A task being long does not make it high. A prompt that has Claude change code, files or data, or run a job of many steps, is never low.
Reply with JSON only: {"level": "low|medium|high|xhigh|max", "why": "under 12 words"}`

// whyLanguages are the interface's languages: the why is shown in the one the person uses.
var whyLanguages = map[string]string{"it": "Italian", "en": "English", "fr": "French", "es": "Spanish", "de": "German"}

type whyLangKey struct{}

// frameworkFor is the framework, asking for the why in the language ctx carries (withWhyLang).
func frameworkFor(ctx context.Context) string {
	code, _ := ctx.Value(whyLangKey{}).(string)
	if name := whyLanguages[code]; name != "" {
		return effortFramework + "\nWrite the value of \"why\" in " + name + ", whatever the language of the prompt. Keep the level in English."
	}
	return effortFramework
}

func withWhyLang(ctx context.Context, code string) context.Context {
	return context.WithValue(ctx, whyLangKey{}, code)
}

// ackRE matches a reply that only approves or goes on: it keeps the level in use.
var ackRE = regexp.MustCompile(`(?i)^\s*(ok(ay)?|s[iì]|yes|vai|go|procedi|continua|prosegui|fallo|fai pure|va bene|perfetto|grazie|thanks|esatto|giusto|d'accordo|certo|confermo|\d)\s*[.!]*\s*$`)

// AutoEffort rates a prompt with the Claude account in accountDir ("" = the default one). A
// level of "" keeps the one in use: an approval (why "" too), or a failed rating, why saying it.
type AutoEffort func(ctx context.Context, prompt, accountDir string) (level, why string)

// accountLauncher is a Launcher that also tells which account a session would run with.
type accountLauncher interface {
	AccountEnv(ctx context.Context, r LaunchRequest) []string
}

// raterAccount is the folder of the account a prompt's session runs with: the rating runs
// there too, as the default account may be at its limit while this one is not.
func (s *Service) raterAccount(ctx context.Context, r SendRequest) string {
	s.mu.Lock()
	l, launcher := s.running[key{r.Provider, r.SessionID}], s.launcher
	s.mu.Unlock()
	if l != nil {
		return l.accountDir
	}
	a, ok := launcher.(accountLauncher)
	if !ok {
		return ""
	}
	lr := LaunchRequest{Provider: r.Provider, SessionID: r.SessionID, Resume: r.SessionID != ""}
	if lr.Resume && s.cat != nil {
		lr.Transcript = s.cat.Path(ctx, r.Provider, r.SessionID)
	}
	return accountDir(a.AccountEnv(ctx, lr))
}

// SetAutoEffort replaces the rater (tests).
func (s *Service) SetAutoEffort(f AutoEffort) { s.autoEffort = f }

func (s *Service) rateEffort(ctx context.Context, prompt, account string) (string, string) {
	if ackRE.MatchString(prompt) {
		return "", ""
	}
	if s.autoEffort != nil {
		return s.autoEffort(ctx, prompt, account)
	}
	return haikuEffort(ctx, prompt, account)
}

// haikuEffort asks Haiku through the CLI, lean: no tools, MCP servers,
// commands or user settings, and no transcript (about 1.5 s).
func haikuEffort(ctx context.Context, prompt, account string) (string, string) {
	path, err := exec.LookPath("claude")
	if err != nil {
		return "", "claude was not found"
	}
	if r := []rune(prompt); len(r) > 6000 {
		prompt = string(r[:6000]) + "…"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-p", "--model", "haiku", "--no-session-persistence",
		"--system-prompt", frameworkFor(ctx), "--tools", "", "--strict-mcp-config", "--disable-slash-commands",
		"--setting-sources", "project")
	hideWindow(cmd)
	cmd.Dir = os.TempDir()
	cmd.Env = cleanEnv()
	if account != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+account) // the last one wins
	}
	cmd.Stdin = strings.NewReader("Classify the effort of the prompt below. Do not answer or carry it out.\n<prompt>\n" + prompt + "\n</prompt>")
	out, err := cmd.Output()
	if err != nil {
		return "", failure(out, err)
	}
	level, why := parseEffort(out)
	if level == "" {
		why = failure(out, errors.New("no level in the answer"))
	}
	return level, why
}

// failure is what to tell of a rating that did not work: the CLI's own words (a usage limit,
// a sign-in), else the error.
func failure(out []byte, err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if line = strings.TrimSpace(line); line == "" {
		line = err.Error()
	}
	if r := []rune(line); len(r) > 160 {
		line = string(r[:160]) + "…"
	}
	return line
}

// parseEffort reads the rater's JSON, also when wrapped in other text.
func parseEffort(out []byte) (string, string) {
	i, j := bytes.IndexByte(out, '{'), bytes.LastIndexByte(out, '}')
	if i < 0 || j < i {
		return "", ""
	}
	var v struct{ Level, Why string }
	if json.Unmarshal(out[i:j+1], &v) != nil || !claudeEfforts[strings.ToLower(v.Level)] {
		return "", ""
	}
	return strings.ToLower(v.Level), v.Why
}

// cleanEnv is GodCLI's environment without what would tie the CLI to a session or GodCLI's hooks.
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		name := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
		if name == "CLAUDECODE" || strings.HasPrefix(name, "GODCLI_HOOK") || name == "GODCLI_TERMINAL_ID" || name == "CLAUDE_CODE_ENTRYPOINT" || name == "CLAUDE_CODE_EFFORT_LEVEL" {
			continue
		}
		out = append(out, kv)
	}
	return out
}
