package opinionated

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
)

// copiedSkillPack is a skill pack Jean copies as-is from skills/ in an
// upstream git repo into every backend's install roots.
type copiedSkillPack struct {
	id      string
	repoURL string
	// markerSkill marks the pack as installed when there is no manifest. The
	// pack's skill folders are not named after the pack.
	markerSkill string
	// knownSkills are removed on uninstall when there is no manifest.
	knownSkills []string
}

var (
	// Theo's everyday skill pack (MIT).
	tstackPack = copiedSkillPack{
		id:          "tstack",
		repoURL:     "https://github.com/t3dotgg/tstack",
		markerSkill: "full-send",
		knownSkills: []string{"babysit-pr", "council", "file-pr", "full-send", "full-stop", "leaving-pr-comments", "modernize", "sol-loop", "takeover"},
	}
	// Cloudflare security-audit skill (MIT). One skill directory under skills/.
	securityAuditPack = copiedSkillPack{
		id:          "security-audit",
		repoURL:     "https://github.com/cloudflare/security-audit-skill",
		markerSkill: "security-audit",
		knownSkills: []string{"security-audit"},
	}
)

func (p copiedSkillPack) manifestPath(home string) string {
	return filepath.Join(home, ".jean", "opinionated", p.id+"-skills.txt")
}

func copiedSkillInstalledForBackend(home string, pack copiedSkillPack, backend string) bool {
	markers := readManifest(pack.manifestPath(home))
	if len(markers) == 0 {
		markers = []string{pack.markerSkill}
	}
	for _, root := range installRoots(home, backend) {
		for _, name := range markers {
			if hasSkillFile(filepath.Join(root, name)) {
				return true
			}
		}
	}
	return false
}

func cloneCopiedSkillPack(pack copiedSkillPack) (string, error) {
	temp, err := os.MkdirTemp("", "jean-"+pack.id+"-")
	if err != nil {
		return "", fmt.Errorf("Failed to create %s temp dir %q: %v", pack.id, os.TempDir(), err)
	}
	repo := filepath.Join(temp, pack.id)
	skills := filepath.Join(repo, "skills")
	out, err := runOutput(platform.SilentCommand("git", "clone", "--depth", "1", pack.repoURL, repo))
	switch {
	case err != nil:
		err = fmt.Errorf("Failed to run git clone for %s: %v", pack.id, err)
	case !out.success:
		err = errors.New(commandFailureMessage("Failed to clone "+pack.id, out))
	case !dirContainsSkill(skills):
		err = fmt.Errorf("%s did not contain installable skills", pack.id)
	}
	if err != nil {
		_ = os.RemoveAll(temp)
		return "", err
	}
	return skills, nil
}

// installClonedSkillPack copies the pack's skills into every backend's
// install roots and records them in the pack manifest.
func installClonedSkillPack(home string, pack copiedSkillPack, skillsDir string) (string, error) {
	names, err := skillDirNames(skillsDir, "skills dir", nil)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", fmt.Errorf("%s did not contain installable skills", pack.id)
	}

	// Drop skills from an earlier install first so a smaller upstream pack
	// does not leave stale folders behind.
	if previous := readManifest(pack.manifestPath(home)); len(previous) > 0 {
		if _, err := removeSkillCopies(home, previous); err != nil {
			return "", err
		}
	}

	var installed, warnings []string
	for _, b := range installableBackends {
		ok, copied := true, 0
		for _, target := range installRoots(home, b.id) {
			count, err := copySkillDirs(skillsDir, target, "skills dir", nil)
			if err != nil {
				ok = false
				warnings = append(warnings, fmt.Sprintf("Failed to install %s for %s: %v", pack.id, b.label, err))
				continue
			}
			copied += count
		}
		if ok && copied > 0 {
			installed = append(installed, b.label)
		} else if ok {
			warnings = append(warnings, fmt.Sprintf("No %s skills found to install for %s", pack.id, b.label))
		}
	}

	if err := writeManifest(pack.manifestPath(home), names, pack.id); err != nil {
		return "", err
	}

	if len(installed) == 0 {
		detail := "No backend-specific installer succeeded"
		if len(warnings) > 0 {
			detail = strings.Join(warnings, "; ")
		}
		return "", fmt.Errorf("Failed to install %s: %s", pack.id, detail)
	}
	return withWarnings(fmt.Sprintf("%s installed for Jean backends: %s", pack.id, strings.Join(installed, ", ")), warnings), nil
}

func installCopiedSkillPack(pack copiedSkillPack) (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	skillsDir, err := cloneCopiedSkillPack(pack)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(filepath.Dir(filepath.Dir(skillsDir)))
	return installClonedSkillPack(home, pack, skillsDir)
}

// removeSkillCopies removes the named skill dirs from every backend's
// install roots, Claude included.
func removeSkillCopies(home string, names []string) ([]string, error) {
	var r removal
	for _, b := range installableBackends {
		for _, root := range installRoots(home, b.id) {
			for _, name := range names {
				r.path(filepath.Join(root, name))
			}
		}
	}
	return r.result()
}

// uninstallCopiedSkillPackFromHome removes the skills in the manifest (the
// known skills when there is none) and the manifest.
func uninstallCopiedSkillPackFromHome(home string, pack copiedSkillPack) ([]string, error) {
	names := readManifest(pack.manifestPath(home))
	if len(names) == 0 {
		names = slices.Clone(pack.knownSkills)
	}
	removed, err := removeSkillCopies(home, names)
	if err != nil {
		return nil, err
	}
	r := removal{removed: removed}
	r.path(pack.manifestPath(home))
	return r.result()
}

func uninstallCopiedSkillPack(pack copiedSkillPack) (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	removed, err := uninstallCopiedSkillPackFromHome(home, pack)
	if err != nil {
		return "", err
	}
	if len(removed) == 0 {
		return pack.id + " was not installed", nil
	}
	return fmt.Sprintf("%s uninstalled from %d locations", pack.id, len(removed)), nil
}
