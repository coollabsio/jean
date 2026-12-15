# Push Relay

`jean-push-relay` (`cmd/jean-push-relay`, `internal/pushrelay`) is a small standalone HTTP service that sends iOS push notifications to Apple's push service (APNs). Coollabs hosts it at `https://api.jean.build`. Other services will share that host, so all relay routes start with `/push`.

## Why it exists

APNs accepts a push for the App Store build of the Jean iOS app only when the push is signed with the coollabs APNs key (`.p8`). Jean servers are self-hosted, and we cannot give that key to every server. So the relay holds the key, and Jean servers send their pushes through it.

The relay stores nothing:

1. The phone sends its APNs token to `POST /push/v1/devices`. The relay returns a sealed device blob: the token and its APNs environment, encrypted with AES-256-GCM under a key that only the relay has.
2. The phone gives the blob to each of its Jean servers. A server cannot read the token from it.
3. A server sends `POST /push/v1/push` with the blob, a title and an optional body. The relay opens the blob and sends the push to APNs.

## HTTP API

| Route                   | Request                                                                 | Responses                                                                         |
| ----------------------- | ----------------------------------------------------------------------- | --------------------------------------------------------------------------------- |
| `POST /push/v1/devices` | `{"token":"<hex>","environment":"production"\|"sandbox"}`               | `200 {"device":"<base64url>"}`, `400 bad_request`, `429 rate_limited`             |
| `POST /push/v1/push`    | `{"device","title","body"?,"session_id"?,"worktree_id"?,"server_ref"?}` | `204`, `400 bad_request`, `410 device_gone`, `429 rate_limited`, `502 apns_error` |
| `GET /healthz`          |                                                                         | `200 ok`                                                                          |

Errors are `{"error":"<code>"}`. On `410 device_gone` (APNs status 410, or reason `BadDeviceToken`, `DeviceTokenNotForTopic` or `Unregistered`) the Jean server must delete the device.

Limits:

- Request body: 8 KiB. The token is hex, 64 to 200 characters.
- The title is cut to 200 characters and the body to 1000 characters. If the APNs payload is still larger than 4 KiB, the body is cut more.
- 120 pushes per hour per device (keyed by the SHA-256 of the token, so a new blob for the same token shares the limit).
- 30 registrations per minute per client IP. The client IP is the IP in the `JEAN_PUSH_RELAY_CLIENT_IP_HEADER` header when it holds one. Otherwise it is the last `X-Forwarded-For` entry when `JEAN_PUSH_RELAY_TRUST_PROXY=1`, else `RemoteAddr`.
- Behind Cloudflare, the last `X-Forwarded-For` entry is a Cloudflare edge IP that changes per request, so set `JEAN_PUSH_RELAY_CLIENT_IP_HEADER=CF-Connecting-IP`. A client that connects to the server directly, past Cloudflare, can set that header. It then only chooses its own limit key, as a new source IP would.

The rate limits are in memory. A restart resets them, and more than one replica multiplies them.

APNs requests use a provider JWT (ES256) that is kept for 40 minutes. When APNs answers `403 ExpiredProviderToken`, the relay makes a new JWT and sends the push once more.

## Environment variables

| Variable                           | Required | Default            | Meaning                                                                                                    |
| ---------------------------------- | -------- | ------------------ | ---------------------------------------------------------------------------------------------------------- |
| `JEAN_PUSH_RELAY_SEAL_KEY`         | yes      |                    | Base64 of 32 random bytes. Encrypts the device blobs.                                                      |
| `JEAN_APNS_KEY`                    | one of   |                    | Contents of the `.p8` file (PEM). A literal `\n` is read as a newline, for single-line environment values. |
| `JEAN_APNS_KEY_FILE`               | one of   |                    | Path to the `.p8` file. Used when `JEAN_APNS_KEY` is empty.                                                |
| `JEAN_APNS_KEY_ID`                 | yes      |                    | Key ID of the `.p8` key (Apple Developer → Keys).                                                          |
| `JEAN_APNS_TEAM_ID`                | yes      |                    | Apple Developer team ID.                                                                                   |
| `JEAN_APNS_TOPIC`                  | no       | `io.coollabs.jean` | Bundle ID of the iOS app.                                                                                  |
| `JEAN_PUSH_RELAY_ADDR`             | no       | `:8080`            | Listen address.                                                                                            |
| `JEAN_PUSH_RELAY_TRUST_PROXY`      | no       |                    | `1` when the relay is behind a reverse proxy that sets `X-Forwarded-For`.                                  |
| `JEAN_PUSH_RELAY_CLIENT_IP_HEADER` | no       |                    | Header with the client IP, set by a proxy in front of the relay: `CF-Connecting-IP` behind Cloudflare.     |

If the configuration is missing or invalid, the relay names the variable and exits with status 2. It never prints the key.

## Deploy

1. Make the seal key: `openssl rand -base64 32`. Keep it secret, and keep it.
2. Build the image: `docker build -f Dockerfile.push-relay -t jean-push-relay .`
3. In Coolify, add a Dockerfile application from this repository with Dockerfile location `/Dockerfile.push-relay` and port `8080`.
4. Set the environment variables above, `JEAN_PUSH_RELAY_TRUST_PROXY=1` (Coolify's proxy sets `X-Forwarded-For`), and `JEAN_PUSH_RELAY_CLIENT_IP_HEADER=CF-Connecting-IP` (the domain goes through Cloudflare).
5. Set the domain to `https://api.jean.build`. If another service later owns that domain, route the `/push` path prefix to this container. The proxy terminates TLS; the relay speaks plain HTTP.
6. Set **Watch Paths** to `cmd/jean-push-relay/**`, `internal/pushrelay/**` and `Dockerfile.push-relay`, so other Jean commits do not deploy the relay again.
7. Health check: `GET /healthz`. The image also has a Docker `HEALTHCHECK` (`jean-push-relay healthcheck`).

The relay stops gracefully on `SIGTERM` and finishes requests that are in flight.

**Rotating the seal key** makes every device blob invalid. Pushes for old blobs answer `400 bad_request`. Phones register again the next time the app starts, and send the new blob to their servers.

## Payload

The APNs payload is `{"aps":{"alert":{"title","body"?},"sound":"default","thread-id"?},"session_id"?,"worktree_id"?,"server_ref"?}`. An empty body is left out, so the banner shows only the title. The `apns-collapse-id` header is the `session_id`, so a newer push of a session replaces the older one on the phone. `server_ref` is the phone's id for the Jean server that sent the push. The phone uses it, with `session_id` and `worktree_id`, to open the session when the user taps the notification ([mobile-app.md](mobile-app.md)).

## Privacy

Titles and bodies pass through the relay to Apple. The title is the session name, and the body is the status with the project and worktree names. When the user turns on **Hide session names** in the phone app, the title is only the status ("Finished", "Needs your input", …) and there is no body. The relay does not store or log them. It never logs device tokens. For a failed push, it logs only the APNs status and reason. The ids (`session_id`, `worktree_id`, `server_ref`) are random ids, not content.
