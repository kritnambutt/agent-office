#!/usr/bin/env node
// The office is the Go binary `make build` puts in dist/go/agent-office. This only starts it, for
// whatever still runs `node bin/agent-office.js` (a server set up before the switch to Go).
import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import path from 'node:path';

const bin = path.join(import.meta.dirname, '..', 'dist', 'go', 'agent-office');
if (!existsSync(bin)) {
  console.error('agent-office: dist/go/agent-office is missing. Build it with `make build` (it needs Go: https://go.dev/dl).');
  process.exit(1);
}
const child = spawn(bin, process.argv.slice(2), { stdio: 'inherit' });
for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(sig, () => child.kill(sig));
child.on('exit', (code, signal) => process.exit(code ?? (signal ? 1 : 0)));
