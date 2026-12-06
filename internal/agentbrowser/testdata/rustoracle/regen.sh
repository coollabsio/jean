#!/bin/sh
# Rebuilds testdata/toml/*.rust.out from Rust toml_edit (the version jean-core
# locks). Run from anywhere: sh internal/agentbrowser/testdata/rustoracle/regen.sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../../.." && pwd)
work=${RUSTORACLE_DIR:-/tmp/jean-agent-browser-toml-oracle}
mkdir -p "$work/src"
cp "$here/src/main.rs" "$work/src/main.rs"
cp "$here/Cargo.toml.in" "$work/Cargo.toml"
cp "$repo/jean-core/Cargo.lock" "$work/Cargo.lock"
cargo run --quiet --offline --manifest-path "$work/Cargo.toml" -- "$here/../toml"
