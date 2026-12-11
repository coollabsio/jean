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

// Env files of a project root. "Run on" uses them to copy env files from a
// server that has the project to a server that just cloned it. The native app
// reads them from one server and writes them to the other, only after the user
// opts in. Contents are secrets: never log them.

func init() {
	core.CommandRequired("list_project_env_files", []string{"project_id"}, func(_ context.Context, rt *core.Runtime, a envFilesProjectArgs) ([]string, error) {
		root, err := envFilesRoot(rt, a.ProjectID)
		if err != nil {
			return nil, err
		}
		files, err := readEnvFiles(root, false)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(files))
		for _, f := range files {
			names = append(names, f.Name)
		}
		return names, nil
	})
	core.CommandRequired("read_project_env_files", []string{"project_id"}, func(_ context.Context, rt *core.Runtime, a envFilesProjectArgs) ([]EnvFile, error) {
		root, err := envFilesRoot(rt, a.ProjectID)
		if err != nil {
			return nil, err
		}
		return readEnvFiles(root, true)
	})
	core.CommandRequired("write_project_env_files", []string{"project_id", "files"}, func(_ context.Context, rt *core.Runtime, a envFilesArgs) (*EnvFilesWriteResult, error) {
		root, err := envFilesRoot(rt, a.ProjectID)
		if err != nil {
			return nil, err
		}
		return writeEnvFiles(root, a.Files)
	})
}

// EnvFileNames is the allowlist. Other names are refused on read and write.
var EnvFileNames = []string{
	".env",
	".env.local",
	".env.development",
	".env.development.local",
	".env.test",
	".env.test.local",
	".env.production",
	".env.production.local",
}

// maxEnvFileSize bounds one env file (1 MiB).
const maxEnvFileSize = 1 << 20

type envFilesProjectArgs struct {
	ProjectID string `json:"projectId"`
}

type envFilesArgs struct {
	ProjectID string    `json:"projectId"`
	Files     []EnvFile `json:"files"`
}

// EnvFile is one env file in the project root.
type EnvFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// EnvFilesWriteResult names the files written and the files skipped because
// the target already had them.
type EnvFilesWriteResult struct {
	Written []string `json:"written"`
	Skipped []string `json:"skipped"`
}

// envFilesRoot is the root path of a local git project.
func envFilesRoot(rt *core.Runtime, projectID string) (string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return "", err
	}
	p := data.FindProject(projectID)
	if p == nil {
		return "", fmt.Errorf("Project not found: %s", projectID)
	}
	if p.IsFolder || p.Server != nil || p.Path == "" {
		return "", errors.New("env files are only available for local git projects")
	}
	return p.Path, nil
}

// readEnvFiles returns the allowlisted env files in root, in allowlist order.
// Symlinks, non-regular files and files over the size limit are skipped.
func readEnvFiles(root string, withContent bool) ([]EnvFile, error) {
	files := []EnvFile{}
	for _, name := range EnvFileNames {
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxEnvFileSize {
			continue
		}
		file := EnvFile{Name: name}
		if withContent {
			content, err := readLimited(path)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", name, err)
			}
			file.Content = content
		}
		files = append(files, file)
	}
	return files, nil
}

func readLimited(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxEnvFileSize+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxEnvFileSize {
		return "", errors.New("file is larger than 1 MiB")
	}
	return string(b), nil
}

// writeEnvFiles creates each file in root with mode 0600. It never replaces
// an existing file or follows a symlink: O_EXCL fails on both.
func writeEnvFiles(root string, files []EnvFile) (*EnvFilesWriteResult, error) {
	for _, f := range files {
		if !slices.Contains(EnvFileNames, f.Name) {
			return nil, fmt.Errorf("not an env file name: %q", f.Name)
		}
		if len(f.Content) > maxEnvFileSize {
			return nil, fmt.Errorf("%s is larger than 1 MiB", f.Name)
		}
	}
	res := &EnvFilesWriteResult{Written: []string{}, Skipped: []string{}}
	for _, f := range files {
		out, err := os.OpenFile(filepath.Join(root, f.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			res.Skipped = append(res.Skipped, f.Name)
			continue
		}
		if err != nil {
			return res, fmt.Errorf("write %s: %w", f.Name, err)
		}
		_, werr := out.WriteString(f.Content)
		cerr := out.Close()
		if err := errors.Join(werr, cerr); err != nil {
			return res, fmt.Errorf("write %s: %w", f.Name, err)
		}
		res.Written = append(res.Written, f.Name)
	}
	return res, nil
}
