#!/bin/sh
# Rebuilds the golden files in internal/chat/model/testdata from the Rust
# reference. The dumper compiles the real jean-core/src/chat/types.rs and the
# real AcpPermissionRequest struct, in a scratch directory, so the repository
# stays untouched. Run from anywhere: sh internal/chat/model/testdata/rustdump/regen.sh
#
# Inputs and outputs:
#   decode/<Type>__<case>.json   -> decode/<Type>__<case>.rust.out   (serde decode, then to_string_pretty, or ERROR)
#   methods/<case>.json          -> methods/<case>.rust.out          (SessionMetadata helper methods)
#   sessionops/<case>.json       -> sessionops/<case>.rust.out       (Session mutators)
#   rust_defaults.txt, rust_enums.json
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../../../.." && pwd)
td="$here/.."
work=${RUSTDUMP_DIR:-/tmp/jean-chat-model-rustdump}
mkdir -p "$work/src/chat"
cp "$here/src/main.rs" "$work/src/main.rs"
cp "$here/Cargo.toml.in" "$work/Cargo.toml"
cp "$repo/src-server/Cargo.lock" "$work/Cargo.lock"
# HashMap -> BTreeMap: the same serde behavior, but sorted keys, as Go writes
# maps. Rust's HashMap order is random per run, which no golden can pin.
sed 's/HashMap/BTreeMap/g' "$repo/jean-core/src/chat/types.rs" > "$work/src/chat/types.rs"
{
	echo 'use super::types::Backend;'
	echo 'use serde::{Deserialize, Serialize};'
	echo 'use serde_json::Value;'
	awk '/^#\[derive/ { held = $0; next }
	     /^pub struct AcpPermissionRequest \{/ { print held; on = 1 }
	     on { print }
	     on && /^\}/ { exit }' "$repo/jean-core/src/chat/acp_permissions.rs"
} > "$work/src/chat/acp_permissions.rs"
(cd "$work" && cargo build --release --offline --quiet)
bin="$work/target/release/chat-model-rustdump"
"$bin" defaults > "$td/rust_defaults.txt"
"$bin" enums > "$td/rust_enums.json"
for f in "$td"/decode/*.json; do
	[ -e "$f" ] || continue
	name=$(basename "$f" .json)
	"$bin" decode "${name%%__*}" "$f" > "${f%.json}.rust.out"
done
for f in "$td"/methods/*.json; do
	[ -e "$f" ] || continue
	"$bin" methods "$f" > "${f%.json}.rust.out"
done
for f in "$td"/sessionops/*.json; do
	[ -e "$f" ] || continue
	"$bin" session-ops "$f" > "${f%.json}.rust.out"
done
echo "goldens written to $td"
