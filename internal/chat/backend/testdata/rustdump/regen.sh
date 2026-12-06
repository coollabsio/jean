#!/bin/sh
# Rebuilds internal/chat/backend/testdata/events.golden from the Rust
# reference. It compiles the real event structs of jean-core (claude.rs,
# pi.rs, commands.rs) and types.rs in a scratch directory, so the repository
# stays untouched. Run from anywhere:
#   sh internal/chat/backend/testdata/rustdump/regen.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../../../.." && pwd)
src="$repo/jean-core/src/chat"
work=${RUSTDUMP_DIR:-/tmp/jean-chat-backend-rustdump}
mkdir -p "$work/src/chat"
cp "$here/main.rs" "$work/src/main.rs"
cp "$here/Cargo.toml.in" "$work/Cargo.toml"
cp "$repo/src-server/Cargo.lock" "$work/Cargo.lock"
cp "$src/types.rs" "$work/src/chat/types.rs"
printf 'pub mod acp_permissions;\npub mod events;\npub mod types;\n' > "$work/src/chat/mod.rs"

# struct <name> from <file>, with its #[derive] line, every field made pub.
cut_struct() {
	awk -v name="$1" '
	     /^#\[derive/ { held = $0; next }
	     $0 ~ "^(pub )?struct " name " \\{" { print held; on = 1 }
	     on { print }
	     on && /^\}/ { exit }' "$2" |
		sed -E 's/^(pub )?struct /pub struct /; s/^    (pub )?([a-z_]+):/    pub \2:/'
}

{
	echo 'use super::types::Backend;'
	echo 'use serde::{Deserialize, Serialize};'
	echo 'use serde_json::Value;'
	cut_struct AcpPermissionRequest "$src/acp_permissions.rs"
} > "$work/src/chat/acp_permissions.rs"

{
	echo '#![allow(dead_code)]'
	echo 'use serde_json::Value;'
	for name in ChunkEvent ToolUseEvent ErrorEvent CancelledEvent UserTurnEvent ToolBlockEvent ThinkingEvent ToolResultEvent; do
		cut_struct "$name" "$src/claude.rs"
	done
	cut_struct DoneEvent "$src/pi.rs"
	cut_struct CodexGoalEvent "$src/commands.rs"
} > "$work/src/chat/events.rs"

(cd "$work" && RUSTFLAGS=-Awarnings cargo build --release --offline --quiet)
"$work/target/release/chat-backend-rustdump" > "$here/../events.golden"
echo "wrote $here/../events.golden"
