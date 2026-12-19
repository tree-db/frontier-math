#!/bin/sh
set -eu
cd "$(dirname "$0")"
sdk=$(cd ../tools && GOWORK=off go list -mod=readonly -m -f '{{if not .Replace}}{{.Dir}}{{end}}' treedb.dev)
test -n "$sdk"
install -m 0644 "$sdk/examples/remote_http/worker.mjs" remote_http.mjs
node worker.test.mjs
