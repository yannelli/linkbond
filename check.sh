#!/bin/sh
set -eu
cd "$(dirname "$0")"
files=$(gofmt -l ./*.go)
if [ -n "$files" ]; then
    printf 'Run gofmt on:\n%s\n' "$files" >&2
    exit 1
fi
go vet ./...
for arch in amd64 arm64 arm; do
    GOOS=linux GOARCH=$arch GOARM=7 CGO_ENABLED=0 go vet ./...
done
go test -race -timeout 45s ./...
for script in setup.sh linkbond.init routes.sh server-network.sh; do sh -n "$script"; done
sh routes_test.sh
sh server_network_test.sh
node --check view.js
node view_test.js
luac -p rpc.lua
lua rpc_test.lua
python3 build.py
