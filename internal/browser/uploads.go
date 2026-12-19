package browser

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/safepath"
)

// Limits of one upload.
const (
	MaxUploadFiles = 10
	MaxUploadSize  = 25 << 20
)

// CheckUploads accepts absolute paths of regular files of this computer (links
// followed), at most MaxUploadFiles of MaxUploadSize each, none inside the
// folders in forbidden (GodCLI's data). It returns the real paths.
func CheckUploads(paths []string, forbidden ...string) ([]string, error) {
	bad := func(msg string) error { return errf(http.StatusBadRequest, "UPLOAD_REFUSED", msg) }
	if len(paths) == 0 {
		return nil, bad("give the absolute path of at least one file")
	}
	if len(paths) > MaxUploadFiles {
		return nil, bad("at most 10 files at a time")
	}
	var roots []string
	for _, f := range forbidden {
		if f == "" {
			continue
		}
		if r, err := safepath.RealPrefix(f); err == nil {
			roots = append(roots, r)
		}
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" || len(p) > 4096 || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) || isNetworkPath(p) {
			return nil, bad("not an absolute local path: " + clip(p, 200))
		}
		real, err := safepath.Real(filepath.Clean(p))
		if err != nil {
			return nil, bad("no such file: " + clip(p, 200))
		}
		if isNetworkPath(real) {
			return nil, bad("files on network shares are not uploaded: " + clip(p, 200))
		}
		for _, root := range roots {
			if within(real, root) {
				return nil, bad("GodCLI's own files are not uploaded: " + clip(p, 200))
			}
		}
		info, err := os.Stat(real)
		if err != nil || !info.Mode().IsRegular() {
			return nil, bad("not a regular file: " + clip(p, 200))
		}
		if info.Size() > MaxUploadSize {
			return nil, bad("larger than 25 MB: " + clip(p, 200))
		}
		out = append(out, real)
	}
	return out, nil
}

func isNetworkPath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") || strings.HasPrefix(p, `\/`) || strings.HasPrefix(p, `/\`)
}

func within(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if filepath.Separator == '\\' {
		if !strings.EqualFold(filepath.VolumeName(p), filepath.VolumeName(root)) {
			return false
		}
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
