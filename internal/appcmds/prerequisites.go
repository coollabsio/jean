package appcmds

import (
	"fmt"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// SystemPrerequisites is the check_system_prerequisites result.
type SystemPrerequisites struct {
	GitInstalled              bool    `json:"gitInstalled"`
	GitVersion                *string `json:"gitVersion"`
	NodeInstalled             bool    `json:"nodeInstalled"`
	NodeVersion               *string `json:"nodeVersion"`
	NPMInstalled              bool    `json:"npmInstalled"`
	NPMVersion                *string `json:"npmVersion"`
	Platform                  string  `json:"platform"`
	AutomaticInstallSupported bool    `json:"automaticInstallSupported"`
	AutomaticInstallCommand   *string `json:"automaticInstallCommand"`
	ManualInstallURL          string  `json:"manualInstallUrl"`
}

const manualNodeInstallURL = "https://nodejs.org/en/download"

const linuxAutomaticInstallCommand = `set -e; if ! command -v git >/dev/null; then if command -v apt-get >/dev/null; then sudo apt-get update && sudo apt-get install -y git; elif command -v dnf >/dev/null; then sudo dnf install -y git; elif command -v pacman >/dev/null; then sudo pacman -S --needed git; else echo 'Install Git from https://git-scm.com/download/linux'; exit 1; fi; fi; if ! command -v node >/dev/null || ! command -v npm >/dev/null; then printf '\nInstalling the current Node.js LTS with the official nvm installer (not the often outdated distro Node.js package)...\n'; export NVM_DIR="$HOME/.nvm"; curl -fsSL https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.3/install.sh | bash; . "$NVM_DIR/nvm.sh"; nvm install --lts; nvm alias default 'lts/*'; fi; git --version; node --version; npm --version`

const npmRequirementHint = "requires Node.js and npm. Install a supported Node.js LTS using the official instructions at https://nodejs.org/en/download (distribution packages can be outdated), then retry. Jean onboarding can also install it automatically on supported Linux servers."

// toolVersion reads `<command> --version` through shared CLI detection, so
// Windows finds npm.cmd. nil when the tool is missing or the version is unknown.
func toolVersion(command string) *string {
	return core.OptionalString(platform.DetectCLIInPath(command, "", "").Version)
}

// serverPlatformName names the OS as "windows", "mac" or "linux".
func serverPlatformName() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "mac"
	}
	return "linux"
}

// CheckSystemPrerequisites reports git, node and npm availability. It backs
// the check_system_prerequisites command.
func CheckSystemPrerequisites() SystemPrerequisites {
	git, node, npm := toolVersion("git"), toolVersion("node"), toolVersion("npm")
	if git == nil || node == nil || npm == nil {
		// An install since Jean started (onboarding runs nvm) is only on the
		// login-shell PATH. npm needs node on PATH (`#!/usr/bin/env node`),
		// so reload PATH and check again instead of asking for a restart.
		platform.FixMacOSPath()
		platform.FixLinuxPath()
		git, node, npm = toolVersion("git"), toolVersion("node"), toolVersion("npm")
	}
	var install *string
	if runtime.GOOS == "linux" {
		install = core.OptionalString(linuxAutomaticInstallCommand)
	}
	return SystemPrerequisites{
		GitInstalled:              git != nil,
		GitVersion:                git,
		NodeInstalled:             node != nil,
		NodeVersion:               node,
		NPMInstalled:              npm != nil,
		NPMVersion:                npm,
		Platform:                  serverPlatformName(),
		AutomaticInstallSupported: install != nil,
		AutomaticInstallCommand:   install,
		ManualInstallURL:          manualNodeInstallURL,
	}
}

// RequireNPM confirms Node.js and npm are available and returns the resolved
// npm launcher (npm.cmd on Windows, so HostCLICommand can run it). tool names
// the CLI that needs npm in the error.
func RequireNPM(tool string) (string, error) {
	return requireNPMFromDetection(tool, toolVersion("node"), platform.DetectCLIInPath("npm", "", ""))
}

func requireNPMFromDetection(tool string, nodeVersion *string, npm platform.CLIDetection) (string, error) {
	if nodeVersion != nil && npm.Version != "" && npm.Path != "" {
		return npm.Path, nil
	}
	return "", fmt.Errorf("%s %s", tool, npmRequirementHint)
}
