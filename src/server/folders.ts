// The elevator's folder picker: the folders in one folder on the office's machine, so an admin can
// pick the projects already checked out there and make them floors, without typing their paths.
import { readdir, readFile, realpath, stat } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { normalizeRepo } from '../shared/floors.js';
import type { FolderEntry } from '../shared/protocol.js';

/** The most folders one listing holds. */
const MAX_FOLDERS = 500;
/** Folders nobody keeps a project in, that are slow or big to look through. */
const SKIP = new Set(['node_modules', 'Library', 'Applications', 'System', 'proc', 'sys', 'dev']);

export interface FolderListing {
  dir: string;
  parent?: string;
  folders: FolderEntry[];
}

/** `p` under `home` as ~/…, the way people read it and floor.add takes it. */
export function homeRelative(p: string, home = os.homedir()): string {
  return p === home ? '~' : p.startsWith(home + path.sep) ? `~${p.slice(home.length)}` : p;
}

/** ~/… as a whole path. */
function expand(p: string, home: string): string {
  const t = p.trim();
  return path.resolve(t === '~' || /^~[\\/]/.test(t) ? path.join(home, t.slice(1)) : t);
}

/** The GitHub repository a checkout's origin points at, from its .git/config (no git to run for every folder). */
async function originOf(gitDir: string): Promise<string | undefined> {
  try {
    const config = await readFile(path.join(gitDir, 'config'), 'utf8');
    const m = /\[remote "origin"\][^[]*?\burl\s*=\s*(\S+)/.exec(config);
    return m && /github\.com[/:]/i.test(m[1]) ? normalizeRepo(m[1]) : undefined;
  } catch {
    return undefined;
  }
}

/**
 * The folders in `dir` (the home folder when none), hidden ones left out, each marked when it's a
 * git checkout and when it's already one of `floors` (floor id by checkout folder).
 */
export async function listFolders(dir: string | undefined, floors: { id: string; dir: string }[], home = os.homedir()): Promise<FolderListing> {
  const abs = expand(dir?.trim() || '~', home);
  const info = await stat(abs).catch(() => undefined);
  if (!info) throw new Error(`There's no folder at ${homeRelative(abs, home)}`);
  if (!info.isDirectory()) throw new Error(`${homeRelative(abs, home)} isn't a folder`);
  const real = async (p: string) => realpath(p).catch(() => path.resolve(p));
  const floorAt = new Map(await Promise.all(floors.map(async (f) => [await real(f.dir), f.id] as const)));
  const entries = (await readdir(abs, { withFileTypes: true }))
    .filter((e) => !e.name.startsWith('.') && !SKIP.has(e.name) && (e.isDirectory() || e.isSymbolicLink()))
    .sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true }))
    .slice(0, MAX_FOLDERS);
  const folders = await Promise.all(
    entries.map(async (e): Promise<FolderEntry | undefined> => {
      const at = path.join(abs, e.name);
      // A link to a file isn't a folder.
      if (e.isSymbolicLink() && !(await stat(at).catch(() => undefined))?.isDirectory()) return undefined;
      const git = await stat(path.join(at, '.git')).catch(() => undefined);
      const entry: FolderEntry = { name: e.name, path: homeRelative(at, home) };
      if (git) {
        entry.checkout = true;
        // A worktree's .git is a file pointing elsewhere; its origin is the main checkout's.
        const repo = git.isDirectory() ? await originOf(path.join(at, '.git')) : undefined;
        if (repo) entry.repo = repo;
      }
      const floor = floorAt.get(await real(at));
      if (floor) entry.floor = floor;
      return entry;
    }),
  );
  const up = path.dirname(abs);
  return { dir: homeRelative(abs, home), parent: up === abs ? undefined : homeRelative(up, home), folders: folders.filter((f): f is FolderEntry => !!f) };
}
