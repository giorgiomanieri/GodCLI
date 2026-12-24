package coda

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Prune deletes the session files of a project's queue that drop picks, given what each one
// says and how long ago it was written. The coordinator's file, and a file that cannot be
// read (it may be being written), are never touched.
func Prune(project string, drop func(e Entry, age time.Duration) bool) {
	dir, err := safeDir(project)
	if err != nil || dir == "" {
		return
	}
	defer lockDir(dir)()
	snap, _ := read(dir, readHidden(dir))
	if snap == nil {
		return
	}
	for _, e := range snap.Entries {
		if e.Error != "" || e.Modified == 0 || !ValidStem(e.SessionID) || strings.EqualFold(e.SessionID+".json", ProjectFile) {
			continue
		}
		path := filepath.Join(dir, e.SessionID+".json")
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && drop(e, time.Since(info.ModTime())) {
			_ = os.Remove(path)
		}
	}
}
