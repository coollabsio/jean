// Package androidweb lets the Android app's page reach http:// Jean servers.
// It is a MyGo native module, implemented in Kotlin (kotlin/); other systems
// lack it (NewWebPolicy returns errors.ErrUnsupported).
//
// Android's web view serves the app at https://mygo.localhost, and Android
// blocks both the page's requests to http:// (mixed content) and cleartext
// traffic. Jean servers on a LAN or Tailscale are often http://, as on iOS,
// where mobile/mygo.json sets NSAllowsArbitraryLoadsInWebContent. The
// library's manifest (kotlin/src/main/AndroidManifest.xml) allows cleartext;
// AllowHTTP allows mixed content in a window's web view.
package androidweb

import "github.com/egoist/mygo"

// WebPolicy sets what the app's web views may load.
//
//mygo:native
type WebPolicy interface {
	// AllowHTTP lets the window's page reach http:// servers.
	AllowHTTP(win *mygo.Window) error
}
