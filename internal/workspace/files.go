package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// Limits.
const (
	MaxText    = 2 << 20   // text opened in the editor
	MaxEntries = 5000      // entries listed in one folder
	MaxRaw     = 50 << 20  // a file served as it is (pictures)
	MaxUpload  = 200 << 20 // one uploaded file
)

// Entry is one file or folder in a listing.
type Entry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Kind    string `json:"kind"` // file | dir
	Link    bool   `json:"link,omitempty"`
	Size    int64  `json:"size"`
	Mtime   int64  `json:"mtime"`
	Hidden  bool   `json:"hidden,omitempty"`
	Ignored bool   `json:"ignored,omitempty"`
}

// Listing is a folder's content: folders first, then files, by name.
type Listing struct {
	Path      string  `json:"path"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

// File is a file as the editor opens it.
type File struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	// Hash is the SHA-256 of the bytes on disk: saving with it fails if they changed.
	Hash string `json:"hash"`
	// Kind: text (Content set), image (served by /raw), binary or large (not opened).
	Kind    string `json:"kind"`
	Content string `json:"content,omitempty"`
	// Eol is how lines end on disk ("crlf" or "lf"); Bom tells a UTF-8 byte order mark.
	Eol string `json:"eol,omitempty"`
	Bom bool   `json:"bom,omitempty"`
}

var imageExt = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".bmp": "image/bmp", ".ico": "image/x-icon", ".svg": "image/svg+xml", ".avif": "image/avif",
}

// ImageType is the content type of a picture file, "" for any other file.
func ImageType(name string) string { return imageExt[strings.ToLower(filepath.Ext(name))] }

func entryOf(root, abs string, fi fs.FileInfo) Entry {
	e := Entry{Name: fi.Name(), Path: toSlash(root, abs), Kind: "file", Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}
	if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		e.Link = true
		if t, err := os.Stat(abs); err == nil {
			fi = t
			e.Size = t.Size()
		}
	}
	if fi.IsDir() {
		e.Kind, e.Size = "dir", 0
	}
	e.Hidden = strings.HasPrefix(e.Name, ".") || hiddenAttr(fi)
	return e
}

// List lists a folder; entries git ignores are marked.
func (s *Service) List(ctx context.Context, root, rel string) (Listing, error) {
	abs, c, err := resolve(root, rel)
	if err != nil {
		return Listing{}, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return Listing{}, ErrNotFound
	}
	if !fi.IsDir() {
		return Listing{}, ErrNotDir
	}
	des, err := os.ReadDir(abs)
	if err != nil && len(des) == 0 {
		return Listing{}, err
	}
	out := Listing{Path: c, Entries: []Entry{}}
	for _, de := range des {
		if de.Name() == ".git" {
			continue
		}
		if len(out.Entries) >= MaxEntries {
			out.Truncated = true
			break
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		out.Entries = append(out.Entries, entryOf(root, filepath.Join(abs, de.Name()), info))
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Kind == "dir") != (b.Kind == "dir") {
			return a.Kind == "dir"
		}
		la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if la != lb {
			return la < lb
		}
		return a.Name < b.Name
	})
	s.markIgnored(ctx, root, out.Entries)
	return out, nil
}

// markIgnored asks git which entries .gitignore leaves out (nothing outside a repository).
func (s *Service) markIgnored(ctx context.Context, root string, entries []Entry) {
	if len(entries) == 0 || !s.Git.Available() {
		return
	}
	var in bytes.Buffer
	for _, e := range entries {
		in.WriteString(e.Path)
		in.WriteByte(0)
	}
	res, err := s.Git.Run(ctx, root, gitcli.Opts{Stdin: in.Bytes(), Globs: true}, "check-ignore", "-z", "--stdin")
	if err != nil || (res.Code != 0 && res.Code != 1) {
		return
	}
	ignored := map[string]bool{}
	for _, p := range strings.Split(string(res.Stdout), "\x00") {
		if p != "" {
			ignored[p] = true
		}
	}
	for i := range entries {
		entries[i].Ignored = ignored[entries[i].Path]
	}
}

func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// regular is the file at a confined path: it must exist and not be a folder.
func regular(root, rel string) (string, string, fs.FileInfo, error) {
	abs, c, err := resolve(root, rel)
	if err != nil {
		return "", "", nil, err
	}
	if c == "" {
		return "", "", nil, ErrIsDir
	}
	fi, err := os.Stat(abs)
	switch {
	case err != nil:
		return "", "", nil, ErrNotFound
	case fi.IsDir():
		return "", "", nil, ErrIsDir
	case !fi.Mode().IsRegular():
		return "", "", nil, ErrBadPath
	}
	return abs, c, fi, nil
}

// regularWrite is regular for a file GodCLI is going to change.
func regularWrite(root, rel string) (string, string, fs.FileInfo, error) {
	if _, _, err := resolveWrite(root, rel); err != nil {
		return "", "", nil, err
	}
	return regular(root, rel)
}

// Read opens a file for the editor. Pictures, binary and large files come
// without content.
func (s *Service) Read(root, rel string) (File, error) {
	abs, c, fi, err := regular(root, rel)
	if err != nil {
		return File{}, err
	}
	f := File{Path: c, Name: fi.Name(), Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}
	switch {
	case ImageType(fi.Name()) != "":
		f.Kind = "image"
		return f, nil
	case fi.Size() > MaxText:
		f.Kind = "large"
		return f, nil
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return File{}, err
	}
	f.Hash, f.Size = hashOf(b), int64(len(b))
	head := b
	if len(head) > 8000 {
		head = head[:8000]
	}
	if bytes.IndexByte(head, 0) >= 0 || !utf8.Valid(b) {
		f.Kind = "binary"
		return f, nil
	}
	f.Kind = "text"
	if bytes.HasPrefix(b, []byte("\xEF\xBB\xBF")) {
		f.Bom, b = true, b[3:]
	}
	crlf := bytes.Count(b, []byte("\r\n"))
	f.Eol = "lf"
	if crlf > 0 && crlf*2 >= bytes.Count(b, []byte("\n")) {
		f.Eol = "crlf"
	}
	f.Content = strings.ReplaceAll(string(b), "\r\n", "\n")
	return f, nil
}

// Save is a write from the editor.
type Save struct {
	Content string
	// BaseHash is the hash the file had when opened; empty only with Force.
	BaseHash string
	Eol      string
	Bom      bool
	// Force writes even if the file changed on disk (the user chose to overwrite).
	Force bool
}

// Write saves a text file, refusing when it changed on disk since BaseHash.
func (s *Service) Write(root, rel string, w Save) (File, error) {
	if len(w.Content) > MaxText*2 {
		return File{}, ErrTooLarge
	}
	abs, c, fi, err := regularWrite(root, rel)
	if err != nil {
		return File{}, err
	}
	current, err := os.ReadFile(abs)
	if err != nil {
		return File{}, err
	}
	if !w.Force && (w.BaseHash == "" || w.BaseHash != hashOf(current)) {
		return File{}, ErrConflict
	}
	text := strings.ReplaceAll(w.Content, "\r\n", "\n")
	if w.Eol == "crlf" {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	data := []byte(text)
	if w.Bom {
		data = append([]byte("\xEF\xBB\xBF"), data...)
	}
	// Through a link, the file it points to is written, not the link replaced.
	target := abs
	if r, err := realPath(abs); err == nil && within(root, r) {
		target = r
	}
	if err := atomicWrite(target, data, fi.Mode().Perm()); err != nil {
		return File{}, err
	}
	nfi, err := os.Stat(target)
	if err != nil {
		return File{}, err
	}
	return File{Path: c, Name: fi.Name(), Size: int64(len(data)), Mtime: nfi.ModTime().UnixMilli(), Hash: hashOf(data), Kind: "text", Eol: w.Eol, Bom: w.Bom}, nil
}

// renameFile is os.Rename (tests make it fail).
var renameFile = os.Rename

// atomicWrite writes next to the file and renames over it. When that cannot
// be done (another program holds the file open, so Windows refuses the
// rename) it fails: writing in place could leave half a file.
func atomicWrite(target string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".godcli-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(name)
		return werr
	}
	_ = os.Chmod(name, perm)
	if err := renameFile(name, target); err != nil {
		os.Remove(name)
		return ErrLocked
	}
	return nil
}

// Create makes an empty file or a folder; its parent must exist.
func (s *Service) Create(root, rel string, dir bool) (Entry, error) {
	abs, c, err := resolveWrite(root, rel)
	if err != nil {
		return Entry{}, err
	}
	if c == "" || validName(path.Base(c)) != nil {
		return Entry{}, ErrBadName
	}
	if pfi, err := os.Stat(filepath.Dir(abs)); err != nil || !pfi.IsDir() {
		return Entry{}, ErrNotFound
	}
	if _, err := os.Lstat(abs); err == nil {
		return Entry{}, ErrExists
	}
	if dir {
		if err := os.Mkdir(abs, 0o755); err != nil {
			return Entry{}, existsOr(err)
		}
	} else {
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return Entry{}, existsOr(err)
		}
		f.Close()
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return Entry{}, err
	}
	return entryOf(root, abs, fi), nil
}

func existsOr(err error) error {
	if errors.Is(err, fs.ErrExist) {
		return ErrExists
	}
	return err
}

// Rename moves a file or folder inside the project, never over another one
// (a change of case only is allowed).
func (s *Service) Rename(root, from, to string) (Entry, error) {
	src, fc, err := resolveWrite(root, from)
	if err != nil {
		return Entry{}, err
	}
	dst, tc, err := resolveWrite(root, to)
	if err != nil {
		return Entry{}, err
	}
	if fc == "" || tc == "" || validName(path.Base(tc)) != nil {
		return Entry{}, ErrBadName
	}
	if _, err := os.Lstat(src); err != nil {
		return Entry{}, ErrNotFound
	}
	if pfi, err := os.Stat(filepath.Dir(dst)); err != nil || !pfi.IsDir() {
		return Entry{}, ErrNotFound
	}
	sameFile := samePath(fc, tc)
	if !sameFile && within(src, dst) {
		return Entry{}, ErrBadPath
	}
	if _, err := os.Lstat(dst); err == nil && !sameFile {
		return Entry{}, ErrExists
	}
	if err := os.Rename(src, dst); err != nil {
		return Entry{}, existsOr(err)
	}
	fi, err := os.Lstat(dst)
	if err != nil {
		return Entry{}, err
	}
	return entryOf(root, dst, fi), nil
}

// Delete sends a file or folder to the Recycle Bin, or with permanent
// deletes it for good. The project folder itself is never deleted.
func (s *Service) Delete(root, rel string, permanent bool) (trashed bool, err error) {
	abs, c, err := resolveWrite(root, rel)
	if err != nil {
		return false, err
	}
	if c == "" {
		return false, ErrBadPath
	}
	if _, err := os.Lstat(abs); err != nil {
		return false, ErrNotFound
	}
	if !permanent {
		if s.Trash == nil {
			return false, ErrNoTrash
		}
		if err := s.Trash(abs); err != nil {
			if errors.Is(err, ErrNoTrash) {
				return false, ErrNoTrash
			}
			return false, err
		}
		return true, nil
	}
	return false, os.RemoveAll(abs)
}

// Upload saves one uploaded file into a folder of the project.
func (s *Service) Upload(root, dirRel, name string, r io.Reader, overwrite bool) (Entry, error) {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if err := validName(name); err != nil {
		return Entry{}, err
	}
	dir, dc, err := resolveWrite(root, dirRel)
	if err != nil {
		return Entry{}, err
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return Entry{}, ErrNotDir
	}
	target, _, err := resolveWrite(root, path.Join(dc, name))
	if err != nil {
		return Entry{}, err
	}
	if fi, err := os.Lstat(target); err == nil {
		if !overwrite {
			return Entry{}, ErrExists
		}
		if fi.IsDir() || fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return Entry{}, ErrExists
		}
	}
	tmp, err := os.CreateTemp(dir, ".godcli-upload-*.tmp")
	if err != nil {
		return Entry{}, err
	}
	n, err := io.Copy(tmp, io.LimitReader(r, MaxUpload+1))
	cerr := tmp.Close()
	if err == nil {
		err = cerr
	}
	if err == nil && n > MaxUpload {
		err = ErrTooLarge
	}
	if err != nil {
		os.Remove(tmp.Name())
		return Entry{}, err
	}
	if err := renameFile(tmp.Name(), target); err != nil {
		os.Remove(tmp.Name())
		if overwrite {
			return Entry{}, ErrLocked
		}
		return Entry{}, err
	}
	fi, err := os.Lstat(target)
	if err != nil {
		return Entry{}, err
	}
	return entryOf(root, target, fi), nil
}

// Open opens a file to serve it as it is (pictures), at most MaxRaw bytes.
func (s *Service) Open(root, rel string) (*os.File, fs.FileInfo, error) {
	abs, _, fi, err := regular(root, rel)
	if err != nil {
		return nil, nil, err
	}
	if fi.Size() > MaxRaw {
		return nil, nil, ErrTooLarge
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, nil, err
	}
	return f, fi, nil
}
