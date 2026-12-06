#!/bin/sh
# Regenerates ../rust_golden.json from the Rust reference: the JSONC span
# functions copied verbatim from jean-core/src/jean_mcp_config.rs, plus
# toml_edit 0.23.10 for the TOML cases. Needs cargo with the crates cached.
# Run from the repository root: sh internal/jeanmcp/testdata/rustref/gen.sh
set -e
SRC=jean-core/src/jean_mcp_config.rs
HERE=internal/jeanmcp/testdata/rustref
WORK=$(mktemp -d)
mkdir -p "$WORK/src"
cat > "$WORK/Cargo.toml" <<'TOML'
[package]
name = "jeanmcp-ref"
version = "0.1.0"
edition = "2021"
[dependencies]
serde_json = "1"
toml_edit = "=0.23.10"
TOML
{
  echo 'use serde_json::json; use std::path::Path;'
  sed -n '780,1265p' "$SRC"   # validate_jsonc .. escape_toml_string
  sed -n '1857,1902p' "$SRC"  # remove_jsonc_object_property
  sed -n '616,635p' "$SRC"    # remove_name_from_disabled_mcp_servers
} | sed 's/^fn /pub fn /; s/^struct /pub struct /' > "$WORK/src/lib.rs"
cp "$HERE/main.rs" "$WORK/src/main.rs"
(cd "$WORK" && cargo run --offline -q) > internal/jeanmcp/testdata/rust_golden.json
rm -rf "$WORK"
