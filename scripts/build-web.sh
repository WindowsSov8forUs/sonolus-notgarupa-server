#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
out="$root/cmd/devserver/webdist"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$out"

(
	cd "$root"
	GOOS=js GOARCH=wasm CGO_ENABLED=0 go build \
		-trimpath \
		-tags mygo_noinspector \
		-ldflags "-s -w -X github.com/egoist/mygo.production=1" \
		-o "$tmp/app.wasm" \
		./cmd/web
)

gzip -9 -n -c "$tmp/app.wasm" > "$out/app.wasm.gz"
goroot=$(GOOS= GOARCH= go env GOROOT)
cp "$goroot/lib/wasm/wasm_exec.js" "$out/wasm_exec.js"

test -s "$out/app.wasm.gz"
test -s "$out/wasm_exec.js"

raw_bytes=$(wc -c < "$tmp/app.wasm" | tr -d ' ')
gz_bytes=$(wc -c < "$out/app.wasm.gz" | tr -d ' ')
echo "web: app.wasm=${raw_bytes}B app.wasm.gz=${gz_bytes}B"
