package projects

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// "Avatar Management" dispatch arms, with the bodies from
// jean-core/src/projects/commands.rs. Avatars live in <data>/avatars and
// projects store the path relative to the data dir ("avatars/<file>").

func init() {
	core.CommandRequired("set_project_avatar", []string{"project_id", "data", "mime_type"}, setProjectAvatar)
	core.CommandRequired("remove_project_avatar", []string{"project_id"}, removeProjectAvatar)
}

const maxProjectAvatarSize = 10 * 1024 * 1024

var avatarExtensions = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// avatarDestinationName gives every replacement a fresh file name, so clients
// that cache the old image by path reload it.
func avatarDestinationName(projectID, extension string) string {
	return fmt.Sprintf("%s-%s.%s", projectID, core.NewUUID(), extension)
}

// isProjectAvatarFile matches "<project>.<ext>" (legacy) and
// "<project>-<uuid>.<ext>", but not another project whose ID shares a prefix.
func isProjectAvatarFile(fileName, projectID string) bool {
	if strings.HasPrefix(fileName, projectID+".") {
		return true
	}
	suffix, ok := strings.CutPrefix(fileName, projectID+"-")
	if !ok {
		return false
	}
	i := strings.LastIndex(suffix, ".")
	return i >= 0 && avatarIsUUID(suffix[:i])
}

// avatarIsUUID accepts the forms uuid::Uuid::parse_str does: hyphenated,
// simple (32 hex digits), braced, and urn:uuid:.
func avatarIsUUID(s string) bool {
	if rest, ok := strings.CutPrefix(s, "urn:uuid:"); ok {
		s = rest
	} else if len(s) == 38 && s[0] == '{' && s[37] == '}' {
		s = s[1:37]
	}
	switch len(s) {
	case 32:
		return avatarAllHex(s)
	case 36:
		for _, i := range []int{8, 13, 18, 23} {
			if s[i] != '-' {
				return false
			}
		}
		return avatarAllHex(strings.ReplaceAll(s, "-", ""))
	}
	return false
}

func avatarAllHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return len(s) == 32
}

type avatarSetArgs struct {
	ProjectID string `json:"projectId"`
	Data      string `json:"data"`
	MimeType  string `json:"mimeType"`
}

// setProjectAvatar saves base64 image bytes the client sent (so it works for
// local, remote and web clients) and points the project at them.
func setProjectAvatar(_ context.Context, rt *core.Runtime, a avatarSetArgs) (*Project, error) {
	extension, ok := avatarExtensions[a.MimeType]
	if !ok {
		return nil, fmt.Errorf("Unsupported avatar image type: %s", a.MimeType)
	}
	image, err := base64.StdEncoding.DecodeString(a.Data)
	if err != nil {
		return nil, fmt.Errorf("Failed to decode avatar image data: %v", err)
	}
	if len(image) > maxProjectAvatarSize {
		return nil, errors.New("Avatar image is too large. Maximum size is 10MB")
	}

	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	avatarsDir := filepath.Join(rt.DataDir, "avatars")
	if err := os.MkdirAll(avatarsDir, 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create avatars directory: %v", err)
	}
	name := avatarDestinationName(a.ProjectID, extension)
	destination := filepath.Join(avatarsDir, name)
	if err := os.WriteFile(destination, image, 0o644); err != nil {
		return nil, fmt.Errorf("Failed to save avatar file: %v", err)
	}

	project.AvatarPath = core.Ptr("avatars/" + name)
	project.DefaultAvatarPath = nil
	updated := *project
	if err := SaveProjectsData(rt, data); err != nil {
		_ = os.Remove(destination)
		return nil, err
	}

	// Drop the project's previous avatar files.
	if entries, err := os.ReadDir(avatarsDir); err == nil {
		for _, e := range entries {
			if e.Name() != name && isProjectAvatarFile(e.Name(), a.ProjectID) {
				_ = os.Remove(filepath.Join(avatarsDir, e.Name()))
			}
		}
	}
	rt.EmitCacheInvalidation("projects")
	return &updated, nil
}

func removeProjectAvatar(_ context.Context, rt *core.Runtime, a projectIDArgs) (*Project, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	if project.AvatarPath != nil {
		_ = os.Remove(rustJoin(rt.DataDir, *project.AvatarPath))
	}
	project.AvatarPath = nil
	project.DefaultAvatarPath = nil
	updated := *project
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	attachDefaultAvatar(&updated)
	return &updated, nil
}
