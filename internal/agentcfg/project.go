package agentcfg

import (
	"context"
	"os"
	"path/filepath"
)

// project checks a project folder sent by the client: absolute, local, an
// existing folder, and one GodCLI knows (sessions ran there).
func (s *Service) project(ctx context.Context, raw string) (string, error) {
	p, err := cleanAbs(raw)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return "", errf(404, "PROJECT_NOT_FOUND", "the project folder does not exist")
	}
	if s.ProjectKnown == nil || !s.ProjectKnown(ctx, p) {
		return "", errf(403, "PROJECT_UNKNOWN", "GodCLI knows no sessions in this folder")
	}
	return p, nil
}

// inProject is a file under a project, refused when a link leads it outside.
func inProject(project string, rel ...string) (string, error) {
	path := filepath.Join(append([]string{project}, rel...)...)
	if !realWithin(project, path) {
		return "", errf(403, "PATH_OUTSIDE", "a link leads outside the project")
	}
	return path, nil
}
