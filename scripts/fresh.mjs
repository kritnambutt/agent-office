#!/usr/bin/env node
// Run before `pnpm start` (and so `make start`): the office runs from dist/, so after a `git pull`
// it would start the old build. This installs the dependencies again when pnpm-lock.yaml changed,
// and builds again when anything the build reads is newer than the last build. A checkout that is
// up to date starts straight away.
import { execFileSync } from 'node:child_process';
import { existsSync, readdirSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const root = path.resolve(import.meta.dirname, '..');
const at = (...p) => path.join(root, ...p);
/** Written after every build (`pnpm run build` ends with `fresh.mjs --stamp`). */
const STAMP = at('dist', '.built');
/** What the build reads: the sources, and the files that say how they're built. */
const INPUTS = ['src', 'vite.config.ts', 'tsconfig.base.json', 'tsconfig.client.json', 'tsconfig.server.json', 'package.json', 'pnpm-lock.yaml', 'cmd', 'internal', 'go.mod', 'go.sum'];
/** The client the build copies into the office binary: what the build writes, not what it reads. */
const OUTPUTS = new Set([at('internal', 'web', 'public')]);

const mtime = (p) => {
  try {
    return statSync(p).mtimeMs;
  } catch {
    return 0;
  }
};

/** The newest file under `p`. */
function newest(p) {
  let st;
  try {
    st = statSync(p);
  } catch {
    return 0;
  }
  if (!st.isDirectory()) return st.mtimeMs;
  if (OUTPUTS.has(p)) return 0;
  let n = st.mtimeMs;
  for (const e of readdirSync(p)) n = Math.max(n, newest(path.join(p, e)));
  return n;
}

const pnpm = (...args) => execFileSync('pnpm', args, { cwd: root, stdio: 'inherit', shell: process.platform === 'win32' });

if (process.argv.includes('--stamp')) {
  writeFileSync(STAMP, `${new Date().toISOString()}\n`);
  process.exit(0);
}

// An installed copy has no sources to build from: it runs the dist/ it came with.
if (existsSync(at('src'))) {
  // A pull that changed the dependencies: install them (that builds too, see "prepare").
  if (mtime(at('pnpm-lock.yaml')) > mtime(at('node_modules', '.modules.yaml'))) {
    console.log('\n  📦 The dependencies changed: installing them…\n');
    pnpm('install', '--frozen-lockfile');
  }
  const built = mtime(STAMP) || (existsSync(at('dist', 'go', 'agent-office')) ? 0 : -1);
  if (built <= 0 || INPUTS.some((p) => newest(at(p)) > built)) {
    console.log(built < 0 ? '\n  🔨 Building the office…\n' : '\n  🔨 The code changed since the last build: building the office again…\n');
    pnpm('run', 'build');
  }
}
