package cloudrun

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// globRE is a pattern of the approved list as a regexp, read as git reads ":(glob)": * and ?
// stay in one folder, ** crosses them, and a plain name covers what is under it.
func globRE(p string) *regexp.Regexp {
	p = strings.TrimSuffix(p, "/")
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); {
		switch {
		case strings.HasPrefix(p[i:], "**/") && (i == 0 || p[i-1] == '/'):
			b.WriteString("(?:.*/)?")
			i += 3
		case p[i:] == "**" && (i == 0 || p[i-1] == '/'):
			b.WriteString(".*")
			i += 2
		case p[i] == '*':
			b.WriteString("[^/]*")
			i++
		case p[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			b.WriteString(regexp.QuoteMeta(p[i : i+1]))
			i++
		}
	}
	b.WriteString("(?:/.*)?$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return regexp.MustCompile("$^") // a pattern with bytes of its own: nothing matches
	}
	return re
}

// overlay lays the files of folder (a change kept apart, with the project's own layout inside)
// over out. A file goes only where the approved list allows it, so nothing leaves the computer
// that the same change made in place would not send; the others are counted, not sent.
func overlay(out map[string][]byte, roots []string, folder string, files []string) (string, error) {
	full := folder
	if !filepath.IsAbs(full) {
		full = filepath.Join(roots[0], filepath.FromSlash(strings.ReplaceAll(folder, "\\", "/")))
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", fmt.Errorf("overlay %s cannot be read", folder)
	}
	inside := ""
	for _, r := range roots {
		if r, err = filepath.EvalSymlinks(r); err != nil {
			continue
		}
		if rel, err := filepath.Rel(r, real); err == nil && filepath.IsLocal(rel) && rel != "." {
			inside = filepath.ToSlash(rel)
			break
		}
	}
	if inside == "" {
		return "", fmt.Errorf("overlay %s is not a folder inside the project", folder)
	}
	var res []*regexp.Regexp
	for _, f := range files {
		res = append(res, globRE(f))
	}
	sent, left, size := 0, 0, 0
	err = filepath.WalkDir(real, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(real, name)
		if err != nil {
			return err
		}
		to := path.Clean(filepath.ToSlash(rel))
		ok := false
		for _, re := range res {
			ok = ok || re.MatchString(to)
		}
		if !ok || !d.Type().IsRegular() {
			left++
			return nil
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if size += len(b); size > maxSnapshot {
			return errors.New("the overlay is too large")
		}
		if bytes.IndexByte(b, 0) < 0 {
			b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		}
		out[to] = b
		sent++
		return nil
	})
	if err != nil {
		return "", err
	}
	if sent == 0 {
		return "", fmt.Errorf("overlay %s: no file in it has a place among those the user approved for the cloud", folder)
	}
	note := fmt.Sprintf("%s/ (%d files", inside, sent)
	if left > 0 {
		note += fmt.Sprintf(", %d not approved and left out", left)
	}
	return note + ")", nil
}
