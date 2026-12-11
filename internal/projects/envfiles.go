package projects

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/coollabsio/jean/internal/core"
)

// Env file copy for "Run on" (issue #846): after Jean clones a project onto
// another server, the native app offers to copy the project's env files from
// a server that has them. Only the names in envFileNames, in the project
// root, are read or written. Never log file contents.

var envFileNames = []string{
	".env",
	".env.local",
	".env.development",
	".env.development.local",
	".env.production",
	".env.production.local",
}

const maxEnvFileBytes = 1024 * 1024

// EnvFile is one env file and its contents.
type EnvFile struct {
	Name     string `json:"name"`
	Contents string `json:"contents"`
}

func init() {
	core.CommandRequired("list_project_env_files", []string{"project_id"}, func(_ context.Context, rt *core.Runtime, a struct {
		ProjectID string `json:"projectId"`
	}) ([]string, error) {
		root, err := envProjectRoot(rt, a.ProjectID)
		if err != nil {
			return nil, err
		}
		return ListEnvFiles(root), nil
	})
	core.CommandRequired("read_project_env_files", []string{"project_id", "names"}, func(_ context.Context, rt *core.Runtime, a struct {
		ProjectID string   `json:"projectId"`
		Names     []string `json:"names"`
	}) ([]EnvFile, error) {
		root, err := envProjectRoot(rt, a.ProjectID)
		if err != nil {
			return nil, err
		}
		return ReadEnvFiles(root, a.Names)
	})
	core.CommandRequired("write_project_env_files", []string{"project_id", "files"}, func(_ context.Context, rt *core.Runtime, a struct {
		ProjectID string    `json:"projectId"`
		Files     []EnvFile `json:"files"`
	}) ([]string, error) {
		root, err := envProjectRoot(rt, a.ProjectID)
		if err != nil {
			return nil, err
		}
		return WriteEnvFiles(root, a.Files)
	})
}

// envProjectRoot is the checkout directory of a git project. The client sends
// a project id, never a path, so these commands cannot touch other folders.
func envProjectRoot(rt *core.Runtime, projectID string) (string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return "", err
	}
	p := data.FindProject(projectID)
	if p == nil || p.IsFolder || p.Server != nil || p.Path == "" {
		return "", fmt.Errorf("Project not found: %s", projectID)
	}
	if info, err := os.Stat(p.Path); err != nil || !info.IsDir() {
		return "", fmt.Errorf("Project directory not found: %s", p.Path)
	}
	return p.Path, nil
}

// envFilePath refuses names outside the allow list, so "../x" or "a/.env"
// cannot escape the project root.
func envFilePath(root, name string) (string, error) {
	if !slices.Contains(envFileNames, name) {
		return "", fmt.Errorf("Refusing to copy %q. Jean only copies project env files such as .env and .env.local.", name)
	}
	return filepath.Join(root, name), nil
}

// ListEnvFiles returns the allow-listed env files that are regular files
// (not symlinks) in root, in allow-list order.
func ListEnvFiles(root string) []string {
	out := []string{}
	for _, name := range envFileNames {
		if info, err := os.Lstat(filepath.Join(root, name)); err == nil && info.Mode().IsRegular() {
			out = append(out, name)
		}
	}
	return out
}

// ReadEnvFiles reads the named env files from root.
func ReadEnvFiles(root string, names []string) ([]EnvFile, error) {
	files := make([]EnvFile, 0, len(names))
	for _, name := range names {
		path, err := envFilePath(root, name)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("Failed to read %s: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file in the project root.", name)
		}
		if info.Size() > maxEnvFileBytes {
			return nil, fmt.Errorf("%s is larger than 1MB. Copy it manually.", name)
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("Failed to read %s: %w", name, err)
		}
		b, err := io.ReadAll(io.LimitReader(f, maxEnvFileBytes+1))
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("Failed to read %s: %w", name, err)
		}
		if len(b) > maxEnvFileBytes {
			return nil, fmt.Errorf("%s is larger than 1MB. Copy it manually.", name)
		}
		files = append(files, EnvFile{Name: name, Contents: string(b)})
	}
	return files, nil
}

// WriteEnvFiles creates the env files in root with mode 0600 and returns the
// names it wrote. It never replaces a file (or symlink) that already exists:
// those names are skipped.
func WriteEnvFiles(root string, files []EnvFile) ([]string, error) {
	paths := make([]string, len(files))
	for i, f := range files {
		path, err := envFilePath(root, f.Name)
		if err != nil {
			return nil, err
		}
		if len(f.Contents) > maxEnvFileBytes {
			return nil, fmt.Errorf("%s is larger than 1MB.", f.Name)
		}
		paths[i] = path
	}
	written := []string{}
	for i, f := range files {
		out, err := os.OpenFile(paths[i], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return written, fmt.Errorf("Failed to write %s: %w", f.Name, err)
		}
		_, werr := out.WriteString(f.Contents)
		cerr := out.Close()
		if werr != nil || cerr != nil {
			os.Remove(paths[i])
			return written, fmt.Errorf("Failed to write %s: %w", f.Name, errors.Join(werr, cerr))
		}
		written = append(written, f.Name)
	}
	return written, nil
}
