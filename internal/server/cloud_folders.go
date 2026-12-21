package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// cloudEntry is the folder a cloud service (Dropbox, OneDrive, Google Drive…) keeps in sync on
// this computer: a project can live there like in any other folder.
type cloudEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Kind is the service: dropbox, onedrive, gdrive, icloud, box, mega, nextcloud, pcloud, other.
	Kind string `json:"kind"`
}

// googleDriveRoots are the names "My Drive" has in Google Drive for desktop, by language.
var googleDriveRoots = []string{"My Drive", "Il mio Drive", "Mi unidad", "Mon Drive", "Meine Ablage", "Meu Drive", "Mijn Drive"}

// cloudFolders finds the sync folders of the cloud services installed for the user.
func cloudFolders() []cloudEntry {
	home, _ := os.UserHomeDir()
	return findCloudFolders(home, os.Getenv, driveRoots(), runtime.GOOS)
}

func findCloudFolders(home string, getenv func(string) string, drives []folderEntry, goos string) []cloudEntry {
	var out []cloudEntry
	seen := map[string]bool{}
	add := func(kind, name, p string) {
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			return
		}
		seen[key] = true
		out = append(out, cloudEntry{Name: name, Path: p, Kind: kind})
	}

	// OneDrive: Windows names its folders in the environment.
	add("onedrive", "OneDrive", getenv("OneDriveConsumer"))
	if biz := getenv("OneDriveCommercial"); biz != "" {
		add("onedrive", filepath.Base(biz), biz)
	}
	add("onedrive", "OneDrive", getenv("OneDrive"))

	// Dropbox writes where its folders are in info.json.
	for _, dir := range []string{getenv("LOCALAPPDATA"), getenv("APPDATA"), filepath.Join(home, ".dropbox")} {
		if dir == "" {
			continue
		}
		f := filepath.Join(dir, "info.json")
		if filepath.Base(dir) != ".dropbox" {
			f = filepath.Join(dir, "Dropbox", "info.json")
		}
		for _, d := range dropboxInfo(f) {
			add("dropbox", d.Name, d.Path)
		}
	}

	// Google Drive for desktop: a drive letter with "My Drive" at its root.
	for _, d := range drives {
		for _, name := range googleDriveRoots {
			add("gdrive", "Google Drive", filepath.Join(d.Path, name))
		}
	}

	// macOS keeps the File Provider folders (Dropbox, OneDrive, Google Drive, Box…) together.
	if goos == "darwin" && home != "" {
		if entries, err := os.ReadDir(filepath.Join(home, "Library", "CloudStorage")); err == nil {
			for _, e := range entries {
				name := e.Name()
				kind := cloudKind(name)
				p := filepath.Join(home, "Library", "CloudStorage", name)
				if kind == "gdrive" {
					for _, root := range googleDriveRoots {
						add(kind, "Google Drive", filepath.Join(p, root))
					}
				}
				add(kind, strings.ReplaceAll(name, "-", " - "), p)
			}
		}
		add("icloud", "iCloud Drive", filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs"))
	}

	// The usual folders in the home folder.
	if home != "" {
		for _, c := range []struct{ kind, name, dir string }{
			{"dropbox", "Dropbox", "Dropbox"},
			{"onedrive", "OneDrive", "OneDrive"},
			{"gdrive", "Google Drive", "Google Drive"},
			{"gdrive", "Google Drive", "My Drive"},
			{"icloud", "iCloud Drive", "iCloudDrive"},
			{"box", "Box", "Box"},
			{"mega", "MEGA", "MEGA"},
			{"mega", "MEGA", "MEGAsync"},
			{"nextcloud", "Nextcloud", "Nextcloud"},
			{"pcloud", "pCloud", "pCloud Drive"},
		} {
			add(c.kind, c.name, filepath.Join(home, c.dir))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

// dropboxInfo reads the personal and business folders from Dropbox's info.json.
func dropboxInfo(file string) []folderEntry {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var info map[string]struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(b, &info) != nil {
		return nil
	}
	var out []folderEntry
	for _, k := range []string{"personal", "business"} {
		if v, ok := info[k]; ok && v.Path != "" {
			name := "Dropbox"
			if k == "business" {
				name = filepath.Base(v.Path)
			}
			out = append(out, folderEntry{Name: name, Path: v.Path})
		}
	}
	return out
}

// cloudKind tells the service from the name of a macOS CloudStorage folder.
func cloudKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasPrefix(n, "dropbox"):
		return "dropbox"
	case strings.HasPrefix(n, "onedrive"):
		return "onedrive"
	case strings.HasPrefix(n, "googledrive"):
		return "gdrive"
	case strings.HasPrefix(n, "box"):
		return "box"
	case strings.HasPrefix(n, "mega"):
		return "mega"
	case strings.HasPrefix(n, "nextcloud"):
		return "nextcloud"
	case strings.HasPrefix(n, "pcloud"):
		return "pcloud"
	}
	return "other"
}
