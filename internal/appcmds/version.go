package appcmds

import "github.com/coollabsio/jean/internal/preferences"

// AppVersion is the product version of the running binary. Mirrors
// app_version() in version.rs. The host records it at startup with
// preferences.SetAppVersion (internal/app.Init); preferences holds the only
// copy and publishes it through get_server_capabilities, so read it there.
func AppVersion() string {
	return preferences.GetServerCapabilities().AppVersion
}
