#!/usr/bin/env bash
# Generates Go types for the whole wire protocol and checks every message round-trips through them.
#   spike/go-port/typegen/run.sh
# ts-json-schema-generator needs TypeScript 5.9-6 (the repo is on 7, which has no compiler API), so it
# runs from a throwaway install instead of the repo's dependencies.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
out="$here/../typegen-out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -r "$root/src/shared" "$tmp/shared"
# PromptId is `keyof typeof PROMPTS`, a type made from a value, which the generator can't read.
printf 'export type PromptId = string;\n' > "$tmp/shared/prompts.ts"
(cd "$tmp" && printf '{"name":"t","private":true}' > package.json && pnpm add -s ts-json-schema-generator@2.10.0 typescript@6 >/dev/null)
for T in ClientMsg ServerMsg; do
  "$tmp/node_modules/.bin/ts-json-schema-generator" --path "$tmp/shared/protocol.ts" --type "$T" --no-type-check --expose all -o "$tmp/$T.schema.json"
done
node "$here/gen.mjs" "$tmp/ClientMsg.schema.json" "$tmp/ServerMsg.schema.json" "$out/samples.json" > "$out/protocol.go"
cd "$out" && gofmt -w protocol.go && go vet . && go test -v . | tail -3
