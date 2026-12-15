// Package push sends iOS push notifications to paired phones through the
// hosted Jean push relay (https://api.jean.build, or JEAN_PUSH_RELAY_URL).
//
// The phone registers a sealed device blob with every Jean server it is
// paired with (register_push_device). The server never sees the APNs token:
// it forwards the blob with a title and body to the relay's /v1/push. The
// package owns <DataDir>/push-devices.json, the in-memory presence of each
// phone (set_push_presence), and the event observer that turns chat events
// into notifications. See docs/developer/push-notifications.md.
package push
