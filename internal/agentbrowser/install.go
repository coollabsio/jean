package agentbrowser

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	// Jean installs only releases at least this old. Most compromised npm
	// releases are found and removed within this time.
	minReleaseAge = 3 * 24 * time.Hour
	// The release workflow of this repository must have built the package.
	sourceRepository = "https://github.com/vercel-labs/agent-browser"
	// Chrome for Testing builds kept after `agent-browser install`. The
	// previous build stays because browsers started before still run from it.
	keptChromeBuilds = 2
)

// installMu serializes installs: the native app, Web Access clients and
// startup can all request one, and they share one npm prefix.
var installMu sync.Mutex

// versionParts parses the leading numeric dotted parts of a version string,
// skipping any non-digit prefix ("agent-browser 0.8.0" gives [0 8 0]).
func versionParts(version string) []uint64 {
	v := strings.TrimLeftFunc(strings.TrimSpace(version), func(r rune) bool { return r < '0' || r > '9' })
	var parts []uint64
	for _, part := range strings.Split(strings.NewReplacer("-", ".", "+", ".").Replace(v), ".") {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			break
		}
		parts = append(parts, n)
	}
	return parts
}

func isNewerVersion(latest, current string) bool {
	l, c := versionParts(latest), versionParts(current)
	return len(l) > 0 && len(c) > 0 && slices.Compare(l, c) > 0
}

type npmRegistry struct {
	Versions []any          `json:"versions"`
	Time     map[string]any `json:"time"`
}

// settledRelease is the newest stable release published at least
// minReleaseAge before now. registry is `npm view <pkg> time versions --json`
// output. `time` still lists unpublished releases, so only entries also in
// `versions` count.
func settledRelease(registry []byte, now time.Time) (string, bool) {
	var reg npmRegistry
	if json.Unmarshal(registry, &reg) != nil || reg.Versions == nil || reg.Time == nil {
		return "", false
	}
	keys := make([]string, 0, len(reg.Time))
	for k := range reg.Time {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	best, bestParts, found := "", []uint64(nil), false
	for _, version := range keys {
		published := slices.ContainsFunc(reg.Versions, func(v any) bool { s, ok := v.(string); return ok && s == version })
		stable := !strings.ContainsFunc(version, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
		raw, isString := reg.Time[version].(string)
		if !published || !stable || !isString {
			continue
		}
		at, err := time.Parse(time.RFC3339, raw)
		if err != nil || now.Sub(at) < minReleaseAge {
			continue
		}
		// On a tie, the later entry wins.
		if parts := versionParts(version); !found || slices.Compare(parts, bestParts) >= 0 {
			best, bestParts, found = version, parts, true
		}
	}
	return best, found
}

func runNPM(npmPath string, args []string, cwd string) (string, error) {
	stdout, stderr, ok, err := run(platform.HostCLICommand(npmPath, cwd, args...))
	if err != nil {
		return "", fmt.Errorf("Failed to run npm %s (is npm on PATH?): %v", args[0], err)
	}
	out := strings.TrimSpace(string(stdout))
	if ok {
		return out, nil
	}
	detail := strings.TrimSpace(string(stderr))
	if detail == "" {
		detail = out
	}
	return "", fmt.Errorf("npm %s failed: %s", args[0], detail)
}

func fetchSettledRelease(npmPath string) (string, error) {
	raw, err := runNPM(npmPath, []string{"view", NPMPackage, "time", "versions", "--json"}, "")
	if err != nil {
		return "", err
	}
	var probe any
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return "", fmt.Errorf("Failed to read agent-browser releases: %v", err)
	}
	version, ok := settledRelease([]byte(raw), time.Now())
	if !ok {
		return "", fmt.Errorf("No agent-browser release is older than %d days", int(minReleaseAge.Hours()/24))
	}
	return version, nil
}

type attestationBundle struct {
	PredicateType any `json:"predicateType"`
	Bundle        struct {
		DsseEnvelope struct {
			Payload any `json:"payload"`
		} `json:"dsseEnvelope"`
	} `json:"bundle"`
}

type auditEntry struct {
	Name               any                 `json:"name"`
	Version            any                 `json:"version"`
	Message            any                 `json:"message"`
	AttestationBundles []attestationBundle `json:"attestationBundles"`
}

// checkProvenance checks `npm audit signatures --json --include-attestations`
// output. npm lists a package as verified only after it checks the signed
// SLSA provenance. Anyone can publish with provenance from their own repo, so
// the workflow repository must also be sourceRepository, and the provenance
// must be for the tarball npm installed (integrity is its SRI hash).
//
// npm before 11.12 ignores --include-attestations: it prints only the
// "invalid" and "missing" lists, but it still verifies the signature and the
// attestations. For that output, fetchAttestations gets the attestations from
// the registry so the repository can be read.
func checkProvenance(auditJSON, version, integrity string, fetchAttestations func() ([]byte, error)) error {
	var probe any
	if err := json.Unmarshal([]byte(auditJSON), &probe); err != nil {
		return fmt.Errorf("Failed to read npm audit signatures output: %v", err)
	}
	var audit map[string]json.RawMessage // stays nil for a non-object
	_ = json.Unmarshal([]byte(auditJSON), &audit)
	find := func(key string) *auditEntry {
		var entries []json.RawMessage
		_ = json.Unmarshal(audit[key], &entries)
		for _, raw := range entries {
			var e auditEntry
			if json.Unmarshal(raw, &e) == nil && e.Name == NPMPackage && e.Version == version {
				return &e
			}
		}
		return nil
	}
	if invalid := find("invalid"); invalid != nil {
		if message, ok := invalid.Message.(string); ok && message != "" {
			return fmt.Errorf("agent-browser %s has an invalid npm signature (%s). Old npm versions can fail this check: update npm", version, message)
		}
		return fmt.Errorf("agent-browser %s has an invalid npm signature", version)
	}
	_, hasVerified := audit["verified"]
	_, hasInvalid := audit["invalid"]
	_, hasMissing := audit["missing"]
	var bundles []attestationBundle
	switch verified := find("verified"); {
	case verified != nil:
		bundles = verified.AttestationBundles
	case !hasVerified && hasInvalid && hasMissing && find("missing") == nil:
		raw, err := fetchAttestations()
		if err != nil {
			return err
		}
		var registry struct {
			Attestations []attestationBundle `json:"attestations"`
		}
		if err := json.Unmarshal(raw, &registry); err != nil {
			return fmt.Errorf("Failed to read agent-browser %s attestations: %v", version, err)
		}
		bundles = registry.Attestations
	default:
		return fmt.Errorf("agent-browser %s has no verified provenance attestation", version)
	}

	digest, err := sriSHA512Hex(integrity)
	if err != nil {
		return fmt.Errorf("agent-browser %s: %v", version, err)
	}
	repository, forTarball := "", false
	for _, b := range bundles {
		payload, ok := b.Bundle.DsseEnvelope.Payload.(string)
		if b.PredicateType != "https://slsa.dev/provenance/v1" || !ok {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			continue
		}
		var statement struct {
			Subject []struct {
				Digest struct {
					SHA512 any `json:"sha512"`
				} `json:"digest"`
			} `json:"subject"`
			Predicate struct {
				BuildDefinition struct {
					ExternalParameters struct {
						Workflow struct {
							Repository any `json:"repository"`
						} `json:"workflow"`
					} `json:"externalParameters"`
				} `json:"buildDefinition"`
			} `json:"predicate"`
		}
		if json.Unmarshal(decoded, &statement) != nil {
			continue
		}
		if repo, ok := statement.Predicate.BuildDefinition.ExternalParameters.Workflow.Repository.(string); ok {
			repository = repo
			for _, subject := range statement.Subject {
				forTarball = forTarball || subject.Digest.SHA512 == digest
			}
			break
		}
	}
	switch {
	case repository == "":
		return fmt.Errorf("agent-browser %s has no SLSA provenance with a source repository", version)
	case repository != sourceRepository:
		return fmt.Errorf("agent-browser %s was built from %s, not %s", version, repository, sourceRepository)
	case !forTarball:
		return fmt.Errorf("agent-browser %s provenance is not for the installed package", version)
	}
	return nil
}

// sriSHA512Hex returns the hex digest of a "sha512-<base64>" SRI hash.
func sriSHA512Hex(integrity string) (string, error) {
	for _, hash := range strings.Fields(integrity) {
		if b64, ok := strings.CutPrefix(hash, "sha512-"); ok {
			if raw, err := base64.StdEncoding.DecodeString(b64); err == nil {
				return hex.EncodeToString(raw), nil
			}
		}
	}
	return "", fmt.Errorf("npm recorded no sha512 integrity for the package")
}

// stagedIntegrity reads the SRI hash npm recorded for the package.
func stagedIntegrity(staging string) string {
	data, _ := os.ReadFile(filepath.Join(staging, "package-lock.json"))
	var lock struct {
		Packages map[string]struct {
			Integrity string `json:"integrity"`
		} `json:"packages"`
	}
	_ = json.Unmarshal(data, &lock)
	return lock.Packages["node_modules/"+NPMPackage].Integrity
}

// fetchRegistryAttestations downloads the attestations of a release from the
// URL its registry metadata gives (the URL npm verifies them from).
func fetchRegistryAttestations(npmPath, version string) ([]byte, error) {
	url, err := runNPM(npmPath, []string{"view", NPMPackage + "@" + version, "dist.attestations.url"}, "")
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("agent-browser %s has no provenance attestation in the npm registry", version)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(url)
	if err != nil {
		return nil, fmt.Errorf("Failed to download agent-browser %s attestations: %v", version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Failed to download agent-browser %s attestations: HTTP %d", version, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

func installedPackageVersion(cliDir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(cliDir, "node_modules", NPMPackage, "package.json"))
	if err != nil {
		return "", false
	}
	var manifest struct {
		Version any `json:"version"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return "", false
	}
	v, ok := manifest.Version.(string)
	return v, ok
}

// installPackage installs an exact version into a staging folder and moves
// it over cliDir only after the checks pass, so CLIs never start an
// unverified binary.
func installPackage(npmPath, cliDir, version string) error {
	staging := cliDir + ".staging"
	_ = os.RemoveAll(staging)
	err := stagePackage(npmPath, staging, version)
	if err == nil {
		err = replaceDir(staging, cliDir)
	}
	_ = os.RemoveAll(staging)
	return err
}

// stagePackage runs npm with scripts off until the provenance check passes;
// then `npm rebuild` runs the postinstall script.
func stagePackage(npmPath, staging, version string) error {
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %v", staging, err)
	}
	spec := NPMPackage + "@" + version
	if _, err := runNPM(npmPath, []string{"install", "--ignore-scripts", "--save-exact", "--prefix", staging, spec}, ""); err != nil {
		return err
	}
	// npm exits non-zero for an invalid signature but still prints the JSON.
	stdout, _, _, err := run(platform.HostCLICommand(npmPath, staging, "audit", "signatures", "--json", "--include-attestations"))
	if err != nil {
		return fmt.Errorf("Failed to run npm audit signatures: %v", err)
	}
	fetch := func() ([]byte, error) { return fetchRegistryAttestations(npmPath, version) }
	if err := checkProvenance(string(stdout), version, stagedIntegrity(staging), fetch); err != nil {
		return err
	}
	if _, err := runNPM(npmPath, []string{"rebuild", NPMPackage, "--prefix", staging}, ""); err != nil {
		return err
	}
	if err := relativizeBinLink(staging); err != nil {
		return err
	}
	if bin := managedBinPath(staging); !platform.IsFile(bin) {
		return fmt.Errorf("npm did not create %s", bin)
	}
	return nil
}

// relativizeBinLink rewrites the bin link agent-browser's postinstall points
// at the native binary with an absolute path into staging, which breaks when
// replaceDir renames the folder.
func relativizeBinLink(staging string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	link := managedBinPath(staging)
	target, err := os.Readlink(link)
	if err != nil {
		return nil
	}
	// Node writes the target as a real path, so staging may not match it
	// when one of its parents is a symlink.
	realStaging, err := filepath.EvalSymlinks(staging)
	if err != nil {
		realStaging = staging
	}
	inside, ok := stripPathPrefix(target, realStaging)
	if !ok {
		if inside, ok = stripPathPrefix(target, staging); !ok {
			return nil
		}
	}
	// The link is in <staging>/node_modules/.bin.
	err = os.Remove(link)
	if err == nil {
		err = os.Symlink(filepath.Join("..", "..", inside), link)
	}
	if err != nil {
		return fmt.Errorf("Failed to relink %s: %v", link, err)
	}
	return nil
}

// stripPathPrefix strips prefix from path. prefix must match whole path
// components.
func stripPathPrefix(path, prefix string) (string, bool) {
	path, prefix = filepath.Clean(path), filepath.Clean(prefix)
	if path == prefix {
		return "", true
	}
	rest, ok := strings.CutPrefix(path, strings.TrimSuffix(prefix, string(filepath.Separator))+string(filepath.Separator))
	return rest, ok
}

// replaceDir moves from to to. A running browser keeps its files, so to is
// first renamed aside and restored if the second rename fails.
func replaceDir(from, to string) error {
	old := to + ".old"
	_ = os.RemoveAll(old)
	_, statErr := os.Lstat(to)
	hadOld := statErr == nil
	if hadOld {
		if err := os.Rename(to, old); err != nil {
			return fmt.Errorf("Failed to move %s aside (is it in use?): %v", to, err)
		}
	}
	if err := os.Rename(from, to); err != nil {
		if hadOld {
			_ = os.Rename(old, to)
		}
		return fmt.Errorf("Failed to move the new install into place: %v", err)
	}
	if hadOld {
		if err := os.RemoveAll(old); err != nil {
			log.Printf("Failed to remove %s: %v", old, err)
		}
	}
	return nil
}

// staleChromeDirs returns the chrome-<version> folder names older than the
// newest keptChromeBuilds. Other names are never returned.
func staleChromeDirs(names []string) []string {
	type build struct {
		parts []uint64
		name  string
	}
	var builds []build
	for _, name := range names {
		rest, ok := strings.CutPrefix(name, "chrome-")
		if parts := versionParts(rest); ok && len(parts) > 0 {
			builds = append(builds, build{parts, name})
		}
	}
	sort.SliceStable(builds, func(i, j int) bool { return slices.Compare(builds[i].parts, builds[j].parts) > 0 })
	var stale []string
	for i := keptChromeBuilds; i < len(builds); i++ {
		stale = append(stale, builds[i].name)
	}
	return stale
}

// pruneOldChromeBuilds deletes old Chrome builds from agent-browser's cache.
// Each `agent-browser install` adds a ~400 MB folder and never removes one.
func pruneOldChromeBuilds(browsersDir string) {
	entries, err := os.ReadDir(browsersDir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	for _, name := range staleChromeDirs(names) {
		path := filepath.Join(browsersDir, name)
		if err := os.RemoveAll(path); err != nil {
			log.Printf("Failed to remove %s: %v", path, err)
		} else {
			log.Printf("Removed old agent-browser Chrome %s", path)
		}
	}
}

// Install is install_agent_browser: npm-install agent-browser into app
// data, then download Chromium (`agent-browser install`). Idempotent: a
// broken install is repaired; a newer installed version is never downgraded.
func Install(rt *core.Runtime) (Status, error) {
	installMu.Lock()
	defer installMu.Unlock()
	cliDir := managedCLIDir(rt)
	npmPath, err := appcmds.RequireNPM("agent-browser")
	if err != nil {
		return Status{}, err
	}
	target, err := fetchSettledRelease(npmPath)
	if err != nil {
		return Status{}, err
	}
	installed, ok := installedPackageVersion(cliDir)
	if !platform.IsFile(managedBinPath(cliDir)) || !ok || isNewerVersion(target, installed) {
		if err := installPackage(npmPath, cliDir, target); err != nil {
			return Status{}, fmt.Errorf("agent-browser %s was not installed: %v", target, err)
		}
	}

	binary := managedBinPath(cliDir)
	if !platform.IsFile(binary) {
		return Status{}, fmt.Errorf("npm install completed but agent-browser was not found at %s", binary)
	}

	// Download Chrome for Testing into agent-browser's cache. Linux servers
	// often need OS shared libs; --with-deps helps when available.
	args := []string{"install"}
	if runtime.GOOS == "linux" {
		args = append(args, "--with-deps")
	}
	stdout, stderr, ok, err := run(platform.HostCLICommand(binary, "", args...))
	if err != nil {
		return Status{}, fmt.Errorf("Failed to run `agent-browser install` for Chromium download: %v", err)
	}
	if !ok {
		// Retry without --with-deps (older versions lack the flag).
		_, retryErr, retryOK, err := run(platform.HostCLICommand(binary, "", "install"))
		if err != nil {
			return Status{}, fmt.Errorf("Failed to run `agent-browser install`: %v", err)
		}
		if !retryOK {
			detail := "unknown error"
			for _, s := range [][]byte{stderr, stdout, retryErr} {
				if t := strings.TrimSpace(string(s)); t != "" {
					detail = t
					break
				}
			}
			return Status{}, fmt.Errorf("agent-browser install (Chromium) failed: %s", detail)
		}
	}

	if home, err := os.UserHomeDir(); err == nil {
		pruneOldChromeBuilds(filepath.Join(home, ".agent-browser", "browsers"))
	}

	resolved := Resolve(rt)
	if !resolved.Installed {
		return Status{}, fmt.Errorf("agent-browser install finished but binary still not detected")
	}
	status := statusFor(rt, resolved, cliDir)
	if resolved.Path == "" {
		entry := newEntry(binary, rt)
		status.ClaudeSnippet, status.CodexSnippet = entry.claudeSnippet(), entry.codexSnippet()
	}
	status.ManagedInstall = true
	return status, nil
}
