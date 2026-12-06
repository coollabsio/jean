// Package serverupdate ports jean-core/src/server_update: user-triggered host
// self-update for Web Access clients (check_server_update,
// apply_server_update). See docs/go-rewrite/PLAN.md.
//
// Two host channels:
//   - Server (JEAN_HEADLESS=1): fetch server-latest.json, download the arch
//     tarball, verify SHA-256, replace the binary atomically, then restart
//     through systemd or re-exec. Containers are skipped: update the image.
//   - Desktop (the native app hosting Web Access): fetch the desktop
//     latest.json and report availability. Apply emits
//     host:install-desktop-update so the native shell runs its updater.
package serverupdate
