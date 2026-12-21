package projshare

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// Chat attachments of a shared project. GodCLI keeps an attachment in its own assets folder and
// the conversation names it by its path there. When the person agrees, the file is also copied
// into <project>/.godcli/assets; the computer that imports the session copies the files it lacks
// back into its own assets folder and points the conversation at them (Manifest.Assets).

// SharedAssetsDir is the folder of a project's shared attachments.
const SharedAssetsDir = ".godcli/assets"

// AssetFileName is the name GodCLI gives an attachment (assets_routes.go).
var AssetFileName = regexp.MustCompile(`^[0-9]{13}-[0-9a-f]{16}(\.(png|jpg|webp|gif)|-[A-Za-z0-9._-]{1,100})$`)

// ErrBadAsset: not an attachment GodCLI keeps.
var ErrBadAsset = errors.New("unknown attachment")

// ShareAsset copies the attachment name into the project's shared attachments.
func (s *Service) ShareAsset(project, name string) error {
	if s.AssetsDir == "" || !AssetFileName.MatchString(name) {
		return ErrBadAsset
	}
	data, err := os.ReadFile(filepath.Join(s.AssetsDir, name))
	if err != nil {
		return ErrBadAsset
	}
	dir := filepath.Join(project, filepath.FromSlash(SharedAssetsDir))
	if err := writeAtomic(filepath.Join(dir, name), data); err != nil {
		return err
	}
	_ = os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o644)
	return nil
}

// receiveAssets copies the project's shared attachments this computer lacks into its assets folder.
func (s *Service) receiveAssets(project string) {
	if s.AssetsDir == "" {
		return
	}
	dir := filepath.Join(project, filepath.FromSlash(SharedAssetsDir))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !AssetFileName.MatchString(name) {
			continue
		}
		to := filepath.Join(s.AssetsDir, name)
		if _, err := os.Stat(to); err == nil {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			_ = writeAtomic(to, data)
		}
	}
}
