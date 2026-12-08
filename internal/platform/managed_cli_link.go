package platform

import "log"

// EnsureManagedCLILink exposes a Jean-managed CLI to normal user terminals
// when no independent PATH installation exists. It creates or repairs a
// launcher at a stable path (~/.local/bin/<tool> symlink on Unix,
// %LOCALAPPDATA%\Microsoft\WindowsApps\<tool>.cmd on Windows), so replacing
// the managed binary in an upgrade does not break it. It reports whether it
// wrote a launcher.
func EnsureManagedCLILink(tool, managedBinary string) (bool, error) {
	if !Exists(managedBinary) {
		return false, nil
	}
	canonical, _ := canonicalize(managedBinary)
	if _, found := FindCLIInHostPath(tool, canonical); found {
		return false, nil
	}
	link, err := userCLILinkPath(tool)
	if err != nil {
		return false, err
	}
	if err := createOrReplaceLauncher(link, managedBinary); err != nil {
		return false, err
	}
	log.Printf("Exposed Jean-managed %s CLI to user terminals at %s", tool, link)
	return true, nil
}
