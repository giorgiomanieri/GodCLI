package agentcfg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// maxSkillMD is the largest SKILL.md shown and edited.
const maxSkillMD = 256 << 10

// CreatorDir holds the folders the skill creator's chats run in. They are no projects.
func CreatorDir(dataDir string) string { return filepath.Join(dataDir, "skill-creator") }

// Creator makes the folder of the chat that creates skills, one for each project it is opened
// from ("" or a folder GodCLI does not know: none), and writes its instructions there, in the
// CLAUDE.md Claude reads by itself. They are written again at each call: the accounts' folders
// may have changed.
func (s *Service) Creator(ctx context.Context, dataDir, project string) (string, error) {
	if project != "" {
		p, err := s.project(ctx, project)
		if err != nil || within(filepath.Clean(dataDir), p) {
			project = ""
		} else {
			project = p
		}
	}
	name := "general"
	if project != "" {
		sum := sha256.Sum256([]byte(strings.ToLower(project)))
		name = hex.EncodeToString(sum[:6])
	}
	dir := filepath.Join(CreatorDir(dataDir), name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	var places strings.Builder
	for _, a := range []struct{ provider, label string }{{"claude", "Claude Code"}, {"codex", "Codex"}} {
		user, err := s.installRoot(ctx, a.provider, "user", "")
		if err != nil {
			return "", err
		}
		places.WriteString("- " + a.label + ", every project: " + filepath.Join(user, "<name>", "SKILL.md") + "\n")
		if project == "" {
			continue
		}
		// A project whose skills folder leads elsewhere is not offered.
		if local, err := s.installRoot(ctx, a.provider, "project", project); err == nil {
			places.WriteString("- " + a.label + ", only the project " + project + ": " + filepath.Join(local, "<name>", "SKILL.md") + "\n")
		}
	}
	text := strings.Replace(creatorRules, "{places}", places.String(), 1)
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte(text), 0o600); err != nil {
		return "", err
	}
	return dir, nil
}

// creatorRules follow the practices of Anthropic's skill-creator.
const creatorRules = `# GodCLI skill creator

This folder is the chat of GodCLI's Skills panel: the person wants to create or change an agent
skill, and reads you in a narrow panel beside their work. Answer in the person's language, in
short messages. If a skill-creator skill is available, invoke it and follow its process; what
follows holds either way.

## Process

1. Understand. Ask what the skill should let the agent do, when it should trigger (the words and
   situations), what it should produce, with an example, the edge cases, and the tools or files it
   needs. Ask with AskUserQuestion when the choices can be listed, a few questions at a time. Do
   not ask what the person has said already. Also settle which agents get it (Claude Code, Codex
   or both) and whether it is for every project or for one.
2. Plan. Show the plan: name, description, the outline of SKILL.md and the files beside it. Wait
   for the person to approve it before writing anything.
3. Write the skill in the places below.
4. Check. Read the files again, then offer two or three realistic requests to try it with.

To change a skill that exists, read it first, ask what should change, show the change and write it
once approved. Keep its name, which is its folder's.

## Where skills go

{places}
For both agents, write the same skill in the place of each. GodCLI lists a skill as soon as its
SKILL.md is there; sessions already open may need a restart to see it.

## How to write a good skill

- SKILL.md starts with YAML frontmatter: "name" (lowercase letters, digits and hyphens, at most
  64, the same as the folder) and "description".
- The description is what makes the agent use the skill: what it does and when to use it, in the
  third person, at most 1024 characters. Name the triggers generously: agents tend not to use a
  skill that would help.
- The body gives instructions in the imperative and explains why, instead of piling up MUSTs.
  Keep it under 500 lines and write only what the agent does not already know.
- Longer material goes in files beside SKILL.md (references/, scripts/, assets/), each named in
  SKILL.md with when to read or run it. A step repeated every time deserves a script.
- A skill holds nothing that would surprise the person who reads its description, and no secrets.

Write only in the places above. Do not change other skills, settings or hooks unless asked.
`

// SaveSkill rewrites the SKILL.md of a user or project skill.
func (s *Service) SaveSkill(ctx context.Context, provider, scope, name, project, content string) error {
	sk, err := s.findSkill(ctx, provider, scope, "", name, project)
	if err != nil {
		return err
	}
	if !sk.Deletable {
		return errf(403, "SKILL_READ_ONLY", "this skill comes with a plugin or the CLI: GodCLI does not change it")
	}
	md := filepath.Join(sk.Path, "SKILL.md")
	if !realWithin(filepath.Dir(sk.Path), md) {
		return errf(403, "PATH_OUTSIDE", "the skill folder leads outside its place")
	}
	// A longer file was shown cut: saving it would lose its end.
	if info, err := os.Stat(md); err != nil || info.Size() > maxSkillMD || len(content) > maxSkillMD {
		return errf(400, "SKILL_TOO_LARGE", "SKILL.md is too large to edit here")
	}
	if _, desc := parseFrontmatter(strings.NewReader(content)); desc == "" {
		return errf(400, "SKILL_NO_DESCRIPTION", "SKILL.md must start with a --- block that has a description")
	}
	defer lockFile(md)()
	return writeAtomic(md, []byte(content))
}
