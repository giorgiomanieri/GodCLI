package agentcfg

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Skill is one SKILL.md folder.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Scope       string `json:"scope"` // user | project | plugin | system
	// Plugin is the plugin a plugin skill comes with ("name@marketplace").
	Plugin    string `json:"plugin,omitempty"`
	Path      string `json:"path"`
	Deletable bool   `json:"deletable"`
}

type skillRoot struct {
	scope, plugin, dir string
	deletable          bool
}

// Limits of an installed skill.
const (
	maxSkillFiles = 2000
	maxSkillBytes = 100 << 20
	maxSkillDepth = 16
	// MaxSkillZip is the largest .zip accepted.
	MaxSkillZip = 50 << 20
)

// skillRoots are the folders skills are read from, in order (the first one
// with a name wins).
func (s *Service) skillRoots(ctx context.Context, provider, project string) ([]skillRoot, error) {
	var roots []skillRoot
	var proj string
	if project != "" {
		p, err := s.project(ctx, project)
		if err != nil {
			return nil, err
		}
		proj = p
	}
	acc := s.Active(ctx, provider)
	if provider == "claude" {
		if proj != "" {
			roots = append(roots, skillRoot{scope: "project", dir: filepath.Join(proj, ".claude", "skills"), deletable: true})
		}
		roots = append(roots, skillRoot{scope: "user", dir: filepath.Join(acc.Dir, "skills"), deletable: true})
		roots = append(roots, s.pluginSkillRoots(acc.Dir)...)
		return roots, nil
	}
	if proj != "" {
		roots = append(roots, skillRoot{scope: "project", dir: filepath.Join(proj, ".agents", "skills"), deletable: true})
	}
	roots = append(roots, skillRoot{scope: "user", dir: filepath.Join(acc.Dir, "skills"), deletable: true})
	if s.Dirs.Home != "" {
		roots = append(roots, skillRoot{scope: "user", dir: filepath.Join(s.Dirs.Home, ".agents", "skills"), deletable: true})
	}
	roots = append(roots, skillRoot{scope: "system", dir: filepath.Join(acc.Dir, "skills", ".system")})
	return roots, nil
}

// pluginSkillRoots reads Claude's installed_plugins.json (version 1 or 2).
func (s *Service) pluginSkillRoots(claudeDir string) []skillRoot {
	data, err := readFile(filepath.Join(claudeDir, "plugins", "installed_plugins.json"))
	if err != nil || data == nil {
		return nil
	}
	var doc struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	type entry struct {
		InstallPath string `json:"installPath"`
	}
	ids := make([]string, 0, len(doc.Plugins))
	for id := range doc.Plugins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []skillRoot
	for _, id := range ids {
		var list []entry
		if json.Unmarshal(doc.Plugins[id], &list) != nil {
			var one entry
			if json.Unmarshal(doc.Plugins[id], &one) == nil {
				list = []entry{one}
			}
		}
		for _, e := range list {
			if e.InstallPath != "" && filepath.IsAbs(e.InstallPath) {
				out = append(out, skillRoot{scope: "plugin", plugin: id, dir: filepath.Join(e.InstallPath, "skills")})
				break
			}
		}
	}
	return out
}

// Skills lists the skills an agent sees.
func (s *Service) Skills(ctx context.Context, provider, project string) ([]Skill, error) {
	if !validProvider(provider) {
		return nil, errNotFound("agent")
	}
	roots, err := s.skillRoots(ctx, provider, project)
	if err != nil {
		return nil, err
	}
	out := []Skill{}
	seen := map[string]bool{}
	for _, r := range roots {
		entries, _ := os.ReadDir(r.dir)
		for _, e := range entries {
			if !e.IsDir() || !validName(e.Name()) {
				continue
			}
			dir := filepath.Join(r.dir, e.Name())
			md := filepath.Join(dir, "SKILL.md")
			if info, err := os.Stat(md); err != nil || !info.Mode().IsRegular() {
				continue
			}
			k := r.scope + "|" + r.plugin + "|" + e.Name()
			if seen[k] {
				continue
			}
			seen[k] = true
			_, desc := frontmatter(md)
			out = append(out, Skill{Name: e.Name(), Description: desc, Scope: r.scope, Plugin: r.plugin, Path: dir, Deletable: r.deletable})
		}
	}
	return out, nil
}

// frontmatter reads name and description from the head of a SKILL.md.
func frontmatter(file string) (name, desc string) {
	f, err := os.Open(file)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	return parseFrontmatter(f)
}

func parseFrontmatter(r io.Reader) (name, desc string) {
	sc := bufio.NewScanner(io.LimitReader(r, 64<<10))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	if !sc.Scan() || strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\xef\xbb\xbf")) != "---" {
		return "", ""
	}
	var key string
	var block []string
	flush := func() {
		if key == "description" && len(block) > 0 && desc == "" {
			desc = strings.Join(block, " ")
		}
		key, block = "", nil
	}
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "---" {
			break
		}
		if key != "" && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.TrimSpace(line) == "") {
			if t := strings.TrimSpace(line); t != "" {
				block = append(block, t)
			}
			continue
		}
		flush()
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if v == ">" || v == "|" || v == ">-" || v == "|-" {
			key = k
			continue
		}
		v = unquoteYAML(v)
		switch k {
		case "name":
			name = v
		case "description":
			desc = v
		}
	}
	flush()
	if len(desc) > 1000 {
		desc = desc[:1000] + "…"
	}
	return name, desc
}

func unquoteYAML(v string) string {
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		if v[0] == '"' {
			var s string
			if json.Unmarshal([]byte(v), &s) == nil {
				return s
			}
		}
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return v
}

// findSkill is the folder of one listed skill.
func (s *Service) findSkill(ctx context.Context, provider, scope, plugin, name, project string) (Skill, error) {
	if !validName(name) {
		return Skill{}, errNotFound("skill")
	}
	list, err := s.Skills(ctx, provider, project)
	if err != nil {
		return Skill{}, err
	}
	for _, sk := range list {
		if sk.Scope == scope && sk.Plugin == plugin && sk.Name == name {
			return sk, nil
		}
	}
	return Skill{}, errNotFound("skill")
}

// SkillContent is a skill's SKILL.md (at most 256 KB).
func (s *Service) SkillContent(ctx context.Context, provider, scope, plugin, name, project string) (Skill, string, error) {
	sk, err := s.findSkill(ctx, provider, scope, plugin, name, project)
	if err != nil {
		return sk, "", err
	}
	f, err := os.Open(filepath.Join(sk.Path, "SKILL.md"))
	if err != nil {
		return sk, "", errNotFound("skill")
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, maxSkillMD))
	return sk, string(data), nil
}

// DeleteSkill moves a user or project skill to the Recycle Bin.
func (s *Service) DeleteSkill(ctx context.Context, provider, scope, name, project string) error {
	sk, err := s.findSkill(ctx, provider, scope, "", name, project)
	if err != nil {
		return err
	}
	if !sk.Deletable {
		return errf(403, "SKILL_READ_ONLY", "this skill comes with a plugin or the CLI: GodCLI does not delete it")
	}
	root := filepath.Dir(sk.Path)
	info, err := os.Lstat(sk.Path)
	if err != nil {
		return errNotFound("skill")
	}
	if info.Mode()&os.ModeSymlink == 0 && !realWithin(root, sk.Path) {
		return errf(403, "PATH_OUTSIDE", "the skill folder leads outside its place")
	}
	return s.trash(sk.Path)
}

// installRoot is where a new skill goes.
func (s *Service) installRoot(ctx context.Context, provider, scope, project string) (string, error) {
	if !validProvider(provider) {
		return "", errNotFound("agent")
	}
	switch scope {
	case "user":
		return filepath.Join(s.Active(ctx, provider).Dir, "skills"), nil
	case "project":
		p, err := s.project(ctx, project)
		if err != nil {
			return "", err
		}
		sub := ".claude"
		if provider == "codex" {
			sub = ".agents"
		}
		return inProject(p, sub, "skills")
	}
	return "", errInvalid("unknown scope")
}

// InstallSkillFolder copies a skill folder on this computer (inside the
// home folder or a known project) to the agent's skills.
func (s *Service) InstallSkillFolder(ctx context.Context, provider, scope, project, folder string) (Skill, error) {
	root, err := s.installRoot(ctx, provider, scope, project)
	if err != nil {
		return Skill{}, err
	}
	src, err := cleanAbs(folder)
	if err != nil {
		return Skill{}, err
	}
	allowed := s.Dirs.Home != "" && realWithin(s.Dirs.Home, src) || s.ProjectKnown != nil && s.knownAncestor(ctx, src)
	if !allowed {
		return Skill{}, errf(403, "PATH_OUTSIDE", "the folder must be inside your user folder or a project GodCLI knows")
	}
	md := filepath.Join(src, "SKILL.md")
	if info, err := os.Lstat(md); err != nil || !info.Mode().IsRegular() {
		return Skill{}, errf(400, "SKILL_MISSING", "the folder has no SKILL.md")
	}
	name := skillName(md, filepath.Base(src))
	if name == "" {
		return Skill{}, errf(400, "SKILL_NAME_INVALID", "the skill needs a name of letters, digits, - and _")
	}
	sk, err := s.placeSkill(root, name, func(dst string) error { return copyTree(src, dst) })
	sk.Scope = scope
	return sk, err
}

// knownAncestor reports whether p is inside a project GodCLI knows.
func (s *Service) knownAncestor(ctx context.Context, p string) bool {
	for dir := p; ; {
		if s.ProjectKnown(ctx, dir) {
			return realWithin(dir, p)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// skillName is the frontmatter name when it is a valid folder name, else fallback.
func skillName(md, fallback string) string {
	if n, _ := frontmatter(md); validName(n) {
		return n
	}
	fallback = strings.TrimSuffix(fallback, ".zip")
	if validName(fallback) {
		return fallback
	}
	return ""
}

// placeSkill fills a temporary folder next to the target and renames it into place.
func (s *Service) placeSkill(root, name string, fill func(dst string) error) (Skill, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return Skill{}, err
	}
	dst := filepath.Join(root, name)
	if _, err := os.Lstat(dst); err == nil {
		return Skill{}, errf(409, "SKILL_EXISTS", "a skill named %s exists already", name)
	}
	tmp, err := os.MkdirTemp(root, ".godcli-skill-*")
	if err != nil {
		return Skill{}, err
	}
	defer os.RemoveAll(tmp)
	if err := fill(tmp); err != nil {
		return Skill{}, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return Skill{}, err
	}
	_, desc := frontmatter(filepath.Join(dst, "SKILL.md"))
	return Skill{Name: name, Description: desc, Path: dst, Deletable: true}, nil
}

// copyTree copies regular files and folders (links are skipped), within the limits.
func copyTree(src, dst string) error {
	files, total := 0, int64(0)
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if strings.Count(rel, string(filepath.Separator)) >= maxSkillDepth {
			return errf(400, "SKILL_TOO_DEEP", "the skill has too many nested folders")
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return nil
		case d.IsDir():
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o700)
		case !d.Type().IsRegular():
			return nil
		}
		files++
		if files > maxSkillFiles {
			return errf(400, "SKILL_TOO_LARGE", "the skill has too many files")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if total > maxSkillBytes {
			return errf(400, "SKILL_TOO_LARGE", "the skill is too large")
		}
		return copyFile(p, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// InstallSkillZip installs a skill from a .zip: SKILL.md at its top, or in
// its only top folder. Entries that would land outside (absolute paths,
// "..", drive letters), links and archives over the limits are refused.
func (s *Service) InstallSkillZip(ctx context.Context, provider, scope, project, zipPath, zipName string) (Skill, error) {
	root, err := s.installRoot(ctx, provider, scope, project)
	if err != nil {
		return Skill{}, err
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return Skill{}, errf(400, "ZIP_INVALID", "the file is not a readable .zip")
	}
	defer zr.Close()
	if len(zr.File) > maxSkillFiles {
		return Skill{}, errf(400, "SKILL_TOO_LARGE", "the archive has too many files")
	}
	type item struct {
		f    *zip.File
		name string
	}
	var items []item
	tops := map[string]bool{}
	rootMD := false
	for _, f := range zr.File {
		n, err := zipEntryName(f.Name)
		if err != nil {
			return Skill{}, err
		}
		if n == "" {
			continue
		}
		if f.Mode()&fs.ModeSymlink != 0 || (!f.Mode().IsRegular() && !f.Mode().IsDir() && !strings.HasSuffix(f.Name, "/")) {
			return Skill{}, errf(400, "ZIP_UNSAFE", "the archive holds links or special files")
		}
		if strings.HasPrefix(n, "__MACOSX/") || n == "__MACOSX" {
			continue
		}
		if n == "SKILL.md" {
			rootMD = true
		}
		top, _, _ := strings.Cut(n, "/")
		tops[top] = true
		items = append(items, item{f, n})
	}
	prefix := ""
	if !rootMD {
		if len(tops) != 1 {
			return Skill{}, errf(400, "SKILL_MISSING", "the archive has no SKILL.md at its top")
		}
		for t := range tops {
			prefix = t + "/"
		}
		found := false
		for _, it := range items {
			if it.name == prefix+"SKILL.md" {
				found = true
			}
		}
		if !found {
			return Skill{}, errf(400, "SKILL_MISSING", "the archive has no SKILL.md at its top")
		}
	}
	fallback := strings.TrimSuffix(prefix, "/")
	if fallback == "" {
		fallback = strings.TrimSuffix(filepath.Base(zipName), filepath.Ext(zipName))
	}
	// Extract into a temporary folder first, then read the name from SKILL.md.
	if err := os.MkdirAll(root, 0o700); err != nil {
		return Skill{}, err
	}
	tmp, err := os.MkdirTemp(root, ".godcli-zip-*")
	if err != nil {
		return Skill{}, err
	}
	defer os.RemoveAll(tmp)
	files, total := 0, int64(0)
	for _, it := range items {
		rel, ok := strings.CutPrefix(it.name, prefix)
		if !ok || rel == "" {
			continue
		}
		if strings.Count(rel, "/") >= maxSkillDepth {
			return Skill{}, errf(400, "SKILL_TOO_DEEP", "the skill has too many nested folders")
		}
		target := filepath.Join(tmp, filepath.FromSlash(rel))
		if !within(tmp, target) {
			return Skill{}, errf(400, "ZIP_UNSAFE", "an entry would land outside the skill")
		}
		if it.f.Mode().IsDir() || strings.HasSuffix(it.f.Name, "/") {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return Skill{}, err
			}
			continue
		}
		files++
		if files > maxSkillFiles {
			return Skill{}, errf(400, "SKILL_TOO_LARGE", "the archive has too many files")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return Skill{}, err
		}
		n, err := extract(it.f, target, maxSkillBytes-total)
		if err != nil {
			return Skill{}, err
		}
		total += n
	}
	name := skillName(filepath.Join(tmp, "SKILL.md"), fallback)
	if name == "" {
		return Skill{}, errf(400, "SKILL_NAME_INVALID", "the skill needs a name of letters, digits, - and _")
	}
	sk, err := s.placeSkill(root, name, func(dst string) error { return copyTree(tmp, dst) })
	sk.Scope = scope
	return sk, err
}

// zipEntryName is an entry's path with "/" separators, or an error when it
// could land outside the folder it is extracted to.
func zipEntryName(raw string) (string, error) {
	n := strings.ReplaceAll(raw, "\\", "/")
	bad := errf(400, "ZIP_UNSAFE", "the archive has an unsafe path: %.80s", raw)
	if strings.HasPrefix(n, "/") || strings.Contains(n, ":") || strings.ContainsRune(n, 0) {
		return "", bad
	}
	for _, seg := range strings.Split(strings.TrimSuffix(n, "/"), "/") {
		if seg == ".." {
			return "", bad
		}
	}
	clean := path.Clean(n)
	if clean == "." {
		return "", nil
	}
	if strings.HasPrefix(clean, "../") || clean == ".." {
		return "", bad
	}
	return clean, nil
}

func extract(f *zip.File, target string, budget int64) (int64, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, errf(400, "ZIP_INVALID", "the archive is damaged")
	}
	defer rc.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, errf(400, "ZIP_UNSAFE", "the archive repeats a file")
	}
	n, err := io.Copy(out, io.LimitReader(rc, budget+1))
	cerr := out.Close()
	if err != nil {
		return n, errf(400, "ZIP_INVALID", "the archive is damaged")
	}
	if n > budget {
		return n, errf(400, "SKILL_TOO_LARGE", "the skill is too large")
	}
	return n, cerr
}
