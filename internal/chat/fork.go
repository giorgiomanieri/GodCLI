package chat

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Fork branches a conversation into a new session that ends at one of its
// messages, as CodeCLI's "fork from here": the anchor is a Claude row uuid
// (the message's transcriptAnchorId, the cut keeps that row) or a Codex
// message id (the cut keeps that message's whole turn, Codex's unit). With no
// anchor the whole conversation is copied (a duplicate). The source is left as
// it was; the new session is indexed at once and linked to it.
func (s *Service) Fork(ctx context.Context, provider, sessionID, anchor string) (string, error) {
	if !validID(sessionID) {
		return "", errors.New("invalid session id")
	}
	src := s.transcriptPath(ctx, provider, sessionID)
	if src == "" {
		return "", errors.New("the conversation has no transcript yet")
	}
	switch provider {
	case "claude":
		return s.forkClaude(ctx, key{provider, sessionID}, src, anchor, "fork")
	case "codex":
		through := ""
		if anchor != "" {
			off, ok := transcript.CodexMessageOffset(anchor)
			if !ok {
				return "", transcript.ErrAnchorNotFound
			}
			turn, _, err := transcript.CodexTurnOf(src, off)
			if err != nil {
				return "", err
			}
			through = turn
		}
		return s.forkCodex(ctx, key{provider, sessionID}, src, through, "fork")
	}
	return "", fmt.Errorf("%s conversations cannot be forked", agentName[provider])
}

// EditRequest replaces a user message of a conversation and what came after it.
type EditRequest struct {
	Provider, SessionID, Cwd string
	// Anchor names the message: as for Fork.
	Anchor string
	Text   string
	Images []string
	// Model and Effort apply to the CLI the edit starts; EffortAuto as for Send.
	Model, Effort string
	EffortAuto    bool
}

// Edit sends a new version of a user message. The conversation up to the turn
// before it is copied into a new session (CodeCLI rewinds Codex the same way,
// into a new thread; for Claude it resumes the CLI at the row, which GodCLI's
// terminal-run CLI cannot), the text is sent there, and the old session is
// linked to it and kept whole. Editing the first message starts a new session.
// It returns the session the conversation continues in and its terminal.
func (s *Service) Edit(ctx context.Context, r EditRequest) (string, string, error) {
	if !validID(r.SessionID) || r.Anchor == "" {
		return "", "", errors.New("invalid session id or message")
	}
	from := key{r.Provider, r.SessionID}
	if s.busy(from) {
		return "", "", ErrBusy
	}
	src := s.transcriptPath(ctx, r.Provider, r.SessionID)
	if src == "" {
		return "", "", errors.New("the conversation has no transcript yet")
	}
	var through string
	var err error
	switch r.Provider {
	case "claude":
		through, err = transcript.ClaudeEditPoint(src, r.Anchor)
	case "codex":
		off, ok := transcript.CodexMessageOffset(r.Anchor)
		if !ok {
			return "", "", transcript.ErrAnchorNotFound
		}
		_, through, err = transcript.CodexTurnOf(src, off)
	default:
		return "", "", fmt.Errorf("%s messages cannot be edited", agentName[r.Provider])
	}
	if err != nil {
		return "", "", err
	}
	target := ""
	if through != "" {
		if r.Provider == "claude" {
			target, err = s.forkClaude(ctx, from, src, through, "")
		} else {
			target, err = s.forkCodex(ctx, from, src, through, "")
		}
		if err != nil {
			return "", "", err
		}
	}
	id, term, err := s.Send(ctx, SendRequest{Provider: r.Provider, SessionID: target, Cwd: r.Cwd, Text: r.Text, Images: r.Images, Model: r.Model, Effort: r.Effort, EffortAuto: r.EffortAuto})
	if err != nil {
		return "", "", err
	}
	s.link(from, key{r.Provider, id}, "edit")
	return id, term, nil
}

// transcriptPath is a session's transcript; Path alone would miss a catalog not yet scanned.
func (s *Service) transcriptPath(ctx context.Context, provider, sessionID string) string {
	if s.cat == nil {
		return ""
	}
	return s.cat.Path(ctx, provider, sessionID)
}

// forkClaude writes the copy beside the source (the CLI finds a session by its
// project folder), indexes it and links it when reason is set.
func (s *Service) forkClaude(ctx context.Context, from key, src, upTo, reason string) (string, error) {
	id := transcript.NewUUID()
	dst := filepath.Join(filepath.Dir(src), id+".jsonl")
	if err := transcript.ClaudeFork(src, dst, id, upTo); err != nil {
		return "", err
	}
	s.forked(ctx, from, key{"claude", id}, dst, reason)
	return id, nil
}

// forkCodex writes the copy in today's folder of the source's sessions root,
// named as Codex names a rollout, so `codex resume <id>` finds it.
func (s *Service) forkCodex(ctx context.Context, from key, src, through, reason string) (string, error) {
	now := time.Now()
	id := transcript.NewUUIDv7(now)
	dst := filepath.Join(transcript.CodexSessionsRoot(src), now.Format("2006"), now.Format("01"), now.Format("02"),
		"rollout-"+now.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	if err := transcript.CodexFork(src, dst, id, through); err != nil {
		return "", err
	}
	s.forked(ctx, from, key{"codex", id}, dst, reason)
	return id, nil
}

func (s *Service) forked(ctx context.Context, from, to key, path, reason string) {
	if s.cat != nil {
		_ = s.cat.IndexFile(ctx, path)
	}
	if reason != "" {
		s.link(from, to, reason)
	}
}
