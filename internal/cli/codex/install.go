package codex

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// windowsHelperNames are the sandbox helpers Codex expects next to codex.exe.
// Without them sandboxed shell/apply_patch fail with "windows sandbox: spawn
// setup refresh" (issue #265).
var windowsHelperNames = []string{"codex-windows-sandbox-setup.exe", "codex-command-runner.exe"}

type namedBinary struct {
	FileName string
	Bytes    []byte
}

// wslInstall is the distro and Unix path of the managed Codex inside WSL.
type wslInstall struct {
	Distro   string
	UnixPath string
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	_ = rt.Emit("codex-cli:install-progress", InstallProgress{Stage: stage, Message: message, Percent: percent})
}

// runCommand runs cmd and reports its output. err is set only when the
// process could not run; a non-zero exit is ok=false.
func runCommand(cmd *exec.Cmd) (stdout, stderr string, ok bool, err error) {
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	runErr := cmd.Run()
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return "", "", false, runErr
	}
	return out.String(), errOut.String(), runErr == nil, nil
}

// exitStatusText formats an exit like Rust's ExitStatus Display.
func exitStatusText(cmd *exec.Cmd) string {
	if cmd.ProcessState == nil {
		return "unknown"
	}
	if code := cmd.ProcessState.ExitCode(); code >= 0 {
		return fmt.Sprintf("exit status: %d", code)
	}
	return cmd.ProcessState.String()
}

// download fetches url. what names the download in errors; readErr prefixes
// a body read failure, as in each Rust call site.
func download(ctx context.Context, rawURL, what, readErr string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to download %s: %v", what, err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := githubClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to download %s: %v", what, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("Failed to download %s: HTTP %s", what, statusText(resp.StatusCode))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", readErr, err)
	}
	return data, nil
}

// extractTarGzEntry returns the file whose base name is name.
func extractTarGzEntry(archive []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Failed to read tar entries: %v", err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Failed to read tar entry: %v", err)
		}
		if path.Base(strings.TrimSuffix(hdr.Name, "/")) != name {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("Failed to read '%s' from archive: %v", name, err)
		}
		return data, nil
	}
	return nil, fmt.Errorf("File '%s' not found in tar.gz archive", name)
}

// extractZipEntry returns the file whose base name is name.
func extractZipEntry(archive []byte, name string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("Failed to open zip archive: %v", err)
	}
	for _, f := range zr.File {
		if path.Base(f.Name) != name {
			continue
		}
		data, err := readZipFile(f)
		if err != nil {
			return nil, fmt.Errorf("Failed to read zip entry '%s': %v", name, err)
		}
		return data, nil
	}
	return nil, fmt.Errorf("File '%s' not found in zip archive", name)
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// enclosedBaseName mirrors the zip crate's enclosed_name()+file_name(): the
// base name, or false for names that are absolute or escape the archive root.
func enclosedBaseName(name string) (string, bool) {
	if strings.ContainsRune(name, 0) || strings.HasPrefix(name, "/") {
		return "", false
	}
	depth := 0
	for _, part := range strings.Split(name, "/") {
		switch part {
		case "", ".":
		case "..":
			if depth--; depth < 0 {
				return "", false
			}
		default:
			depth++
		}
	}
	base := path.Base(name)
	if base == "." || base == ".." || base == "/" {
		return "", false
	}
	return base, true
}

// extractWindowsZip returns codex-<target>.exe and the sandbox helpers from
// a Windows release zip. Helper names are normalized to the exact spelling
// Codex looks up.
func extractWindowsZip(archive []byte, target string) (main []byte, helpers []namedBinary, err error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, nil, fmt.Errorf("Failed to open zip archive: %v", err)
	}
	expected := "codex-" + target + ".exe"
	for _, f := range zr.File {
		name, ok := enclosedBaseName(f.Name)
		if !ok {
			continue
		}
		helper := ""
		for _, h := range windowsHelperNames {
			if strings.EqualFold(name, h) {
				helper = h
			}
		}
		if name != expected && helper == "" {
			continue
		}
		data, err := readZipFile(f)
		if err != nil {
			return nil, nil, fmt.Errorf("Failed to read '%s' from archive: %v", name, err)
		}
		if name == expected {
			main = data
		} else {
			helpers = append(helpers, namedBinary{FileName: helper, Bytes: data})
		}
	}
	if main == nil {
		return nil, nil, fmt.Errorf("Codex binary '%s' not found in zip archive", expected)
	}
	if len(helpers) == 0 {
		log.Printf("Codex Windows zip did not include sandbox helpers (%s); sandboxed tools may fail until helpers are present",
			strings.Join(windowsHelperNames, ", "))
	}
	return main, helpers, nil
}

// writeExecutable writes an executable through platform.WriteBinaryFile and
// sets mode 0755 on Unix. what names the file in errors.
func writeExecutable(path string, data []byte, writeErr, chmodErr string) error {
	if err := platform.WriteBinaryFile(path, data); err != nil {
		return fmt.Errorf("%s: %v", writeErr, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o755); err != nil {
			return fmt.Errorf("%s: %v", chmodErr, err)
		}
	}
	return nil
}

func removeQuarantine(path string) {
	if runtime.GOOS == "darwin" {
		_, _, _, _ = runCommand(platform.SilentCommand("xattr", "-d", "com.apple.quarantine", path))
	}
}

// Install downloads a Codex release from GitHub and installs it as the
// Jean-managed binary (install_codex_cli). version nil means the latest.
// Progress goes out as codex-cli:install-progress events.
func Install(ctx context.Context, rt *core.Runtime, version *string) error {
	wsl := platform.GetWSLConfig()
	emitProgress(rt, "starting", "Preparing installation...", 0)

	var v string
	if version != nil {
		v = *version
	} else {
		latest, err := fetchLatestVersion(ctx, rt)
		if err != nil {
			return err
		}
		v = latest
	}
	target, err := runtimeTarget()
	if err != nil {
		return err
	}
	downloadURL, candidate, err := findAssetURL(ctx, rt, v, codexAssetCandidates(target))
	if err != nil {
		return err
	}

	emitProgress(rt, "downloading", "Downloading Codex CLI...", 20)
	archive, err := download(ctx, downloadURL, "Codex CLI", "Failed to read archive content")
	if err != nil {
		return err
	}

	emitProgress(rt, "extracting", "Extracting archive...", 45)
	var binary []byte
	var helpers []namedBinary
	if candidate.Format == formatZip {
		binary, helpers, err = extractWindowsZip(archive, candidate.BinaryTarget)
	} else {
		binary, err = extractTarGzEntry(archive, "codex-"+candidate.BinaryTarget)
	}
	if err != nil {
		return err
	}

	if wsl.Enabled {
		unixPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		emitProgress(rt, "installing", "Installing Codex CLI into WSL...", 65)
		if err := platform.WSLWriteBytes(wsl.Distro, unixPath, binary); err != nil {
			return fmt.Errorf("Failed to write binary into WSL: %v", err)
		}
		if err := platform.WSLChmodExec(wsl.Distro, unixPath); err != nil {
			return err
		}
		in := &wslInstall{Distro: wsl.Distro, UnixPath: unixPath}
		if err := installBwrapHelper(ctx, rt, v, target, "", in); err != nil {
			log.Printf("Could not install bundled Codex bubblewrap into WSL: %v", err)
		}
		if err := installCodeModeHost(ctx, rt, v, target, "", in); err != nil {
			log.Printf("Could not install Codex code-mode host into WSL: %v", err)
		}
		if runtime.GOOS == "windows" {
			if _, err := platform.EnsureManagedCLILinkInWSL(wsl.Distro, "codex", unixPath); err != nil {
				log.Printf("Failed to expose Jean-managed codex CLI in WSL: %v", err)
			}
		}
		emitProgress(rt, "complete", "Installation complete!", 100)
		return nil
	}

	cliDir, err := ensureCLIDir(rt)
	if err != nil {
		return err
	}
	binaryPath := BinaryPath(rt)
	oldPath := binaryPath + ".old"
	if runtime.GOOS == "windows" && platform.Exists(binaryPath) {
		// A running codex.exe locks the file; move it out of the way first.
		_ = os.Remove(oldPath)
		if renameErr := os.Rename(binaryPath, oldPath); renameErr != nil {
			log.Printf("Could not rename existing binary (may be unlocked): %v", renameErr)
			if removeErr := os.Remove(binaryPath); removeErr != nil {
				return fmt.Errorf("Cannot replace existing Codex CLI binary — it may be in use by another process. Please close any running Codex sessions and try again. (rename: %v, remove: %v)", renameErr, removeErr)
			}
		}
	}
	if err := platform.WriteBinaryFile(binaryPath, binary); err != nil {
		return fmt.Errorf("Failed to write Codex CLI binary: %v", err)
	}
	if runtime.GOOS == "windows" {
		for _, h := range helpers {
			if err := platform.WriteBinaryFile(filepath.Join(cliDir, h.FileName), h.Bytes); err != nil {
				return fmt.Errorf("Failed to write Codex helper '%s': %v", h.FileName, err)
			}
			log.Printf("Installed Codex Windows helper %s (%d bytes)", h.FileName, len(h.Bytes))
		}
	}

	emitProgress(rt, "installing", "Installing Codex CLI...", 65)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binaryPath, 0o755); err != nil {
			return fmt.Errorf("Failed to set binary permissions: %v", err)
		}
	}
	if runtime.GOOS == "linux" {
		if err := installBwrapHelper(ctx, rt, v, target, cliDir, nil); err != nil {
			log.Printf("Could not install bundled Codex bubblewrap: %v", err)
		}
	}
	if err := installCodeModeHost(ctx, rt, v, target, cliDir, nil); err != nil {
		log.Printf("Could not install Codex code-mode host: %v", err)
	}
	removeQuarantine(binaryPath)
	if host := filepath.Join(cliDir, "codex-code-mode-host"); runtime.GOOS == "darwin" && platform.Exists(host) {
		removeQuarantine(host)
	}

	emitProgress(rt, "verifying", "Verifying installation...", 80)
	verify := platform.CLICommand(binaryPath, "", "--version")
	stdout, stderr, ok, err := runCommand(verify)
	if err != nil {
		return fmt.Errorf("Failed to verify Codex CLI: %v", err)
	}
	if !ok {
		output := stderr
		if output == "" {
			output = stdout
		}
		if output == "" {
			output = "exit code " + exitStatusText(verify)
		}
		return fmt.Errorf("Codex CLI verification failed: %s", output)
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(oldPath)
	}

	emitProgress(rt, "complete", "Installation complete!", 100)
	if _, err := platform.EnsureManagedCLILink("codex", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed codex CLI: %v", err)
	}
	return nil
}

// installBwrapHelper installs Codex's bundled bubblewrap as
// codex-resources/bwrap next to the binary, in hostCLIDir or inside WSL.
// Callers treat failure as a warning: older releases lack the asset.
func installBwrapHelper(ctx context.Context, rt *core.Runtime, version, target, hostCLIDir string, in *wslInstall) error {
	candidates := bwrapAssetCandidates(target)
	if len(candidates) == 0 {
		return nil
	}
	downloadURL, candidate, err := findAssetURL(ctx, rt, version, candidates)
	if err != nil {
		return err
	}
	log.Printf("Downloading Codex bubblewrap helper from %s", downloadURL)
	archive, err := download(ctx, downloadURL, "bubblewrap helper", "Failed to read bubblewrap archive")
	if err != nil {
		return err
	}
	bwrap, err := extractTarGzEntry(archive, "bwrap-"+candidate.BinaryTarget)
	if err != nil {
		return err
	}

	if in != nil {
		resources := path.Dir(in.UnixPath) + "/codex-resources"
		bwrapPath := resources + "/bwrap"
		_, stderr, ok, err := runCommand(platform.SilentCommand("wsl.exe", "-d", in.Distro, "--", "mkdir", "-p", resources))
		if err != nil {
			return fmt.Errorf("Failed to create WSL codex-resources dir: %v", err)
		}
		if !ok {
			return fmt.Errorf("Failed to create WSL codex-resources dir: %s", stderr)
		}
		if err := platform.WSLWriteBytes(in.Distro, bwrapPath, bwrap); err != nil {
			return fmt.Errorf("Failed to write bwrap into WSL: %v", err)
		}
		if err := platform.WSLChmodExec(in.Distro, bwrapPath); err != nil {
			return err
		}
		log.Printf("Installed bundled Codex bubblewrap at WSL:%s", bwrapPath)
		return nil
	}

	if hostCLIDir == "" {
		return errors.New("Missing host CLI directory for bubblewrap install")
	}
	resources := filepath.Join(hostCLIDir, "codex-resources")
	if err := os.MkdirAll(resources, 0o755); err != nil {
		return fmt.Errorf("Failed to create codex-resources directory: %v", err)
	}
	bwrapPath := filepath.Join(resources, "bwrap")
	if err := writeExecutable(bwrapPath, bwrap, "Failed to write bundled bwrap", "Failed to set bwrap permissions"); err != nil {
		return err
	}
	log.Printf("Installed bundled Codex bubblewrap at %s", bwrapPath)
	return nil
}

func codeModeHostBinaryName() string {
	if runtime.GOOS == "windows" {
		return "codex-code-mode-host.exe"
	}
	return "codex-code-mode-host"
}

// installCodeModeHost installs codex-code-mode-host next to the managed
// binary, in hostCLIDir or inside WSL.
func installCodeModeHost(ctx context.Context, rt *core.Runtime, version, target, hostCLIDir string, in *wslInstall) error {
	candidates := codeModeHostAssetCandidates(target)
	downloadURL, candidate, err := findAssetURL(ctx, rt, version, candidates)
	if err != nil {
		return err
	}
	log.Printf("Downloading Codex code-mode host from %s", downloadURL)
	archive, err := download(ctx, downloadURL, "code-mode host", "Failed to read code-mode host archive")
	if err != nil {
		return err
	}
	var host []byte
	if candidate.Format == formatZip {
		host, err = extractZipEntry(archive, "codex-code-mode-host-"+candidate.BinaryTarget+".exe")
	} else {
		host, err = extractTarGzEntry(archive, "codex-code-mode-host-"+candidate.BinaryTarget)
	}
	if err != nil {
		return err
	}

	if in != nil {
		hostPath := path.Dir(in.UnixPath) + "/codex-code-mode-host"
		if err := platform.WSLWriteBytes(in.Distro, hostPath, host); err != nil {
			return fmt.Errorf("Failed to write code-mode host into WSL: %v", err)
		}
		if err := platform.WSLChmodExec(in.Distro, hostPath); err != nil {
			return err
		}
		log.Printf("Installed Codex code-mode host at WSL:%s", hostPath)
		return nil
	}

	if hostCLIDir == "" {
		return errors.New("Missing host CLI directory for code-mode host install")
	}
	hostPath := filepath.Join(hostCLIDir, codeModeHostBinaryName())
	if err := writeExecutable(hostPath, host, "Failed to write code-mode host", "Failed to set code-mode host permissions"); err != nil {
		return err
	}
	log.Printf("Installed Codex code-mode host at %s", hostPath)
	return nil
}

// InstallMissingCodeModeHost installs only the code-mode host that
// Jean-managed Codex 0.147+ needs (install_missing_codex_code_mode_host). It
// reports whether it installed the helper.
func InstallMissingCodeModeHost(ctx context.Context, rt *core.Runtime) (bool, error) {
	prefs, err := preferences.Read(rt)
	if err != nil {
		return false, err
	}
	if prefs.CodexCLISource != "jean" || !jeanManagedInstalled(rt) {
		return false, nil
	}
	status, err := CheckInstalled(ctx, rt)
	if err != nil {
		return false, err
	}
	if status.Version == nil || !status.Installed || !codexRequiresCodeModeHost(*status.Version) {
		return false, nil
	}
	version := *status.Version
	target, err := runtimeTarget()
	if err != nil {
		return false, err
	}

	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		codexPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return false, err
		}
		if platform.WSLFileExecutable(wsl.Distro, path.Dir(codexPath)+"/codex-code-mode-host") {
			return false, nil
		}
		if err := installCodeModeHost(ctx, rt, version, target, "", &wslInstall{Distro: wsl.Distro, UnixPath: codexPath}); err != nil {
			return false, err
		}
		return true, nil
	}

	cliDir := CLIDir(rt)
	hostPath := filepath.Join(cliDir, codeModeHostBinaryName())
	if platform.Exists(hostPath) {
		return false, nil
	}
	if err := installCodeModeHost(ctx, rt, version, target, cliDir, nil); err != nil {
		return false, err
	}
	removeQuarantine(hostPath)
	return true, nil
}

// Uninstall deletes the Jean-managed Codex (uninstall_codex_cli). It refuses
// while any chat session runs, and succeeds when nothing is installed.
func Uninstall(_ context.Context, rt *core.Runtime) error {
	if n := len(registry.RunningSessions()); n > 0 {
		verb := "sessions are"
		if n == 1 {
			verb = "session is"
		}
		return fmt.Errorf("Cannot uninstall Codex CLI while %d %s running. Please stop all active sessions first.", n, verb)
	}
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		unixPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLRemovePath(wsl.Distro, unixPath); err != nil {
			return fmt.Errorf("Failed to remove Codex CLI from WSL: %v", err)
		}
		log.Printf("Removed Jean-managed Codex CLI at WSL:%s", unixPath)
	}
	dir := CLIDir(rt)
	if platform.Exists(dir) {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("Failed to remove Codex CLI directory: %v", err)
		}
		log.Printf("Removed Jean-managed Codex CLI at %s", dir)
	}
	return nil
}
