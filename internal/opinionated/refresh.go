package opinionated

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// A manual install can add backends. Background updates may only refresh
// registered plugins and skill copies that are already present.
func refreshInstalled(ctx context.Context, rt *core.Runtime, home, id string, latest *string) (string, error) {
	if id == "rtk" {
		if !managedRTKInstalled(rt, home) {
			return "", nil
		}
		return installRTK(ctx, rt)
	}
	updated, err := refreshRegisteredPlugins(rt, home, id)
	if err != nil {
		return "", err
	}
	roots := installedSkillRoots(home, id)
	if len(roots) > 0 {
		source, err := refreshSource(id)
		if err != nil {
			return "", err
		}
		temp := filepath.Dir(filepath.Dir(source))
		if id == "pstack" {
			temp = filepath.Dir(filepath.Dir(temp))
		}
		defer os.RemoveAll(temp)
		count, err := refreshSkillCopies(id, source, roots)
		if err != nil {
			return "", err
		}
		updated = updated || count > 0
	}
	if !updated {
		return "", nil
	}
	writePluginVersionMarker(home, id, latest)
	return id + " updated", nil
}

func managedRTKInstalled(rt *core.Runtime, home string) bool {
	path := rtkBinaryPath(rt)
	if runtime.GOOS != "windows" {
		// Unix installs share ~/.local/bin with other package managers.
		if !platform.Exists(pluginVersionMarkerPath(home, "rtk")) {
			return false
		}
		path = filepath.Join(home, ".local", "bin", rtkBinaryName())
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func refreshRegisteredPlugins(rt *core.Runtime, home, id string) (bool, error) {
	var registry struct {
		Plugins map[string][]json.RawMessage `json:"plugins"`
	}
	updated := false
	if data, err := os.ReadFile(claudeInstalledPluginsPath(home)); err == nil && json.Unmarshal(data, &registry) == nil {
		for _, key := range claudePluginKeys(id) {
			if len(registry.Plugins[key]) == 0 {
				continue
			}
			_, market, _ := strings.Cut(key, "@")
			if err := refreshPlugin(claude.ResolveBinary(rt), claudePluginCLI, market, key); err != nil {
				return false, err
			}
			updated = true
		}
	}
	key := codexPluginKey(id)
	if id == "pstack" {
		key = pstackPlugin
	}
	if (id == "pstack" || id == "superpowers") && codexPluginRegistered(home, key) {
		_, market, _ := strings.Cut(key, "@")
		if err := refreshPlugin(codex.ResolveBinary(rt), codexPluginCLI, market, key); err != nil {
			return false, err
		}
		updated = true
	}
	return updated, nil
}

func refreshPlugin(binary string, cli pluginCLI, market, key string) error {
	verb := cli.updateVerb
	if verb == "" {
		verb = cli.installVerb
	}
	for _, args := range [][]string{{"plugin", "marketplace", cli.refreshVerb, market}, {"plugin", verb, key}} {
		out, err := runOutput(platform.SilentCommand(binary, args...))
		if err != nil {
			return err
		}
		if !out.success {
			return fmt.Errorf("Could not update %s in %s", key, cli.label)
		}
	}
	return nil
}

func refreshSource(id string) (string, error) {
	switch id {
	case "pstack":
		return clonePstackSkillsDir()
	case "superpowers":
		return cloneSuperpowersSkillsDir()
	case "caveman":
		return cloneCopiedSkillPack(copiedSkillPack{id: id, repoURL: "https://github.com/JuliusBrussee/caveman"})
	case "tstack":
		return cloneCopiedSkillPack(tstackPack)
	case "security-audit":
		return cloneCopiedSkillPack(securityAuditPack)
	}
	return "", fmt.Errorf("Unknown skill pack: %s", id)
}

func installedSkillRoots(home, id string) []string {
	var roots []string
	for _, b := range installableBackends {
		for _, root := range installRoots(home, b.id) {
			var present bool
			switch id {
			case "pstack":
				present = hasSkillFile(filepath.Join(root, "poteto-mode"))
			case "superpowers", "caveman":
				present = skillInstalledMarker(root, id)
			case "tstack", "security-audit":
				pack := tstackPack
				if id == "security-audit" {
					pack = securityAuditPack
				}
				names := readManifest(pack.manifestPath(home))
				if len(names) == 0 {
					names = []string{pack.markerSkill}
				}
				present = slices.ContainsFunc(names, func(name string) bool {
					return filepath.IsLocal(name) && filepath.Base(name) == name && hasSkillFile(filepath.Join(root, name))
				})
			}
			if present {
				roots = append(roots, root)
			}
		}
	}
	return roots
}

func refreshSkillCopies(id, source string, roots []string) (int, error) {
	names, err := skillDirNames(source, id, nil)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, name := range names {
		targetName := name
		if id == "pstack" && skipSetupPstack(name) {
			continue
		}
		if id == "superpowers" {
			if isBlockedSuperpowersSkillDir(name) {
				continue
			}
			if !strings.HasPrefix(name, "superpowers") {
				targetName = "superpowers-" + name
			}
		}
		for _, root := range roots {
			target := filepath.Join(root, targetName)
			info, err := os.Lstat(target)
			if err != nil || !info.IsDir() || !hasSkillFile(target) {
				continue
			}
			src := filepath.Join(source, name)
			// Do not follow links from a downloaded pack into local files.
			if err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.Type()&os.ModeSymlink != 0 {
					return fmt.Errorf("Cannot refresh linked skill file %s", path)
				}
				return nil
			}); err != nil {
				return count, err
			}
			if err := copyDirReplace(src, target); err != nil {
				return count, err
			}
			count++
		}
	}
	return count, nil
}
