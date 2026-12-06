#!/bin/sh
# Rebuilds the golden files in internal/preferences/testdata from the Rust
# reference (jean-core). Run from anywhere: sh internal/preferences/testdata/rustdump/regen.sh
# The dumper builds in a scratch directory so the repository stays untouched.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../../.." && pwd)
td="$here/.."
work=${RUSTDUMP_DIR:-/tmp/jean-prefs-rustdump}
mkdir -p "$work/src"
cp "$here/src/main.rs" "$work/src/main.rs"
sed "s#@REPO@#$repo#" "$here/Cargo.toml.in" > "$work/Cargo.toml"
cp "$repo/src-server/Cargo.lock" "$work/Cargo.lock"
[ -d "$work/target" ] || { [ -d "$repo/src-server/target" ] && cp -r "$repo/src-server/target" "$work/target"; } || true
(cd "$work" && cargo build --release --offline)
bin="$work/target/release/jean-server"
"$bin" prefs > "$td/rust_default_preferences.json"
echo '{}' > "$work/empty.json"
"$bin" prefs-file "$work/empty.json" > "$td/rust_preferences_from_empty_object.json"
"$bin" ui > "$td/rust_default_ui_state.json"
"$bin" caps > "$td/rust_server_capabilities.json"
"$bin" revision > "$td/rust_default_server_preferences_revision.txt"
for f in "$td"/decode/prefs_*.json; do "$bin" prefs-file "$f" > "${f%.json}.rust.out"; done
for f in "$td"/decode/ui_*.json; do "$bin" ui-file "$f" > "${f%.json}.rust.out"; done
