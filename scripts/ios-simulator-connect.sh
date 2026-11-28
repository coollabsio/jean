#!/usr/bin/env bash
# Boot an iOS simulator, launch the Jean shell against two jean-server
# processes, and prove the app connects to each in turn.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

app="$(find src-tauri/gen/apple -type d -name 'Jean.app' | head -1)"
if [[ -z "${app}" ]]; then
  echo "Jean.app was not found under src-tauri/gen/apple" >&2
  exit 1
fi

bin="${JEAN_SERVER_BIN:-$root/src-server/target/debug/jean-server}"
if [[ ! -x "$bin" ]]; then
  echo "jean-server binary not found at $bin" >&2
  exit 1
fi

work="$(mktemp -d)"
mkdir -p "$work/one" "$work/two" "$work/shots"
cleanup() {
  if [[ -n "${pid_one:-}" ]]; then kill "$pid_one" 2>/dev/null || true; fi
  if [[ -n "${pid_two:-}" ]]; then kill "$pid_two" 2>/dev/null || true; fi
}
trap cleanup EXIT

start_server() {
  local name="$1" port="$2" token="$3" home="$4" log="$5"
  HOME="$home" \
    XDG_DATA_HOME="$home/data" \
    XDG_CONFIG_HOME="$home/config" \
    XDG_CACHE_HOME="$home/cache" \
    RUST_LOG="${RUST_LOG:-info}" \
    JEAN_ALLOWED_ORIGINS='*' \
    "$bin" --host 127.0.0.1 --port "$port" --token "$token" >"$log" 2>&1 &
  echo $!
}

pid_one="$(start_server one 18761 ios-token-one "$work/one" "$work/one.log")"
pid_two="$(start_server two 18762 ios-token-two "$work/two" "$work/two.log")"

for _ in $(seq 1 60); do
  if grep -q "HTTP server listening" "$work/one.log" && grep -q "HTTP server listening" "$work/two.log"; then
    break
  fi
  sleep 1
done
if ! grep -q "HTTP server listening" "$work/one.log" || ! grep -q "HTTP server listening" "$work/two.log"; then
  echo "jean-server did not listen" >&2
  echo "--- one ---" >&2
  cat "$work/one.log" >&2 || true
  echo "--- two ---" >&2
  cat "$work/two.log" >&2 || true
  exit 1
fi

udid="$(python3 - <<'PY'
import json, subprocess
raw = subprocess.check_output(["xcrun", "simctl", "list", "devices", "available", "-j"])
devices = json.loads(raw)["devices"]
for runtime, entries in devices.items():
    if "iOS" not in runtime:
        continue
    for device in entries:
        if device.get("isAvailable") and device.get("name", "").startswith("iPhone"):
            print(device["udid"])
            raise SystemExit
raise SystemExit("no iPhone simulator")
PY
)"

xcrun simctl boot "$udid" || true
xcrun simctl bootstatus "$udid" -b

xcrun simctl install "$udid" "$app"

seed='{"connections":[{"name":"One","url":"http://127.0.0.1:18761","token":"ios-token-one"},{"name":"Two","url":"http://127.0.0.1:18762","token":"ios-token-two"}],"active":"One","switchTo":"Two","switchAfterSecs":8}'

SIMCTL_CHILD_JEAN_IOS_REMOTES="$seed" \
  xcrun simctl launch "$udid" com.jean.desktop

wait_for() {
  local file="$1" pattern="$2" seconds="$3"
  for _ in $(seq 1 "$seconds"); do
    if grep -q "$pattern" "$file"; then
      return 0
    fi
    sleep 1
  done
  return 1
}

if ! wait_for "$work/one.log" "authenticated /ws connection" 90; then
  echo "server one never accepted a websocket" >&2
  cat "$work/one.log" >&2 || true
  xcrun simctl io "$udid" screenshot "$work/shots/failed-before.png" || true
  exit 1
fi
if grep -q "authenticated /ws connection" "$work/two.log"; then
  echo "server two connected before the switch" >&2
  exit 1
fi

xcrun simctl io "$udid" screenshot "$work/shots/connected-one.png"

if ! wait_for "$work/two.log" "authenticated /ws connection" 40; then
  echo "server two never accepted a websocket" >&2
  echo "--- one ---" >&2
  cat "$work/one.log" >&2 || true
  echo "--- two ---" >&2
  cat "$work/two.log" >&2 || true
  xcrun simctl io "$udid" screenshot "$work/shots/failed-after.png" || true
  exit 1
fi

xcrun simctl io "$udid" screenshot "$work/shots/connected-two.png"

mkdir -p "$root/ios-proof"
cp "$work/one.log" "$root/ios-proof/server-one.log"
cp "$work/two.log" "$root/ios-proof/server-two.log"
cp "$work/shots/"*.png "$root/ios-proof/" || true

echo "server one:"
grep -n "authenticated /ws connection\|authenticated /api/init\|authenticated invoke get_server_capabilities\|WebSocket client disconnected" "$root/ios-proof/server-one.log" || true
echo "server two:"
grep -n "authenticated /ws connection\|authenticated /api/init\|authenticated invoke get_server_capabilities\|WebSocket client disconnected" "$root/ios-proof/server-two.log" || true
echo "screenshots: $root/ios-proof"
