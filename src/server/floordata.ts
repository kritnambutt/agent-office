// Where a floor keeps the office's own data (its chat, workers, queue, terminals and their worktrees),
// and making a checkout that's already on this machine a floor. A floor added since the office kept
// them together has its data in the office's folder, at .agent-office/floors/<floor>/, so its project
// stays as it was: nothing of the office's in it, and one folder to look in or clear out. Floors from
// before (and the checkout an office is started in) keep theirs in the project's own .agent-office.
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, realpathSync, statSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';

/** Inside the office's data folder: one folder per floor. */
export const FLOORS_DATA_DIR = 'floors';
/** What a floor's data folder says about whose it is, so adding that checkout again moves back in. */
const MARK = 'floor.json';

/** The folder a floor keeps its data in. */
export function floorDataDir(def: { dir: string; data?: string }): string {
  return def.data ?? path.join(def.dir, '.agent-office');
}

/**
 * The data folder for a new floor of the checkout at `dir`: the one it had before, if it was a floor
 * already (in the office's folder, or in its own .agent-office, which it keeps: undefined), else a new
 * one named after the floor (`id`), with -2, -3… when another checkout has that name.
 */
export function newFloorData(officeData: string, id: string, dir: string): string | undefined {
  if (existsSync(path.join(dir, '.agent-office'))) return undefined;
  const root = path.join(officeData, FLOORS_DATA_DIR);
  const whose = (folder: string): string | undefined => {
    try {
      const d = (JSON.parse(readFileSync(path.join(root, folder, MARK), 'utf8')) as { dir?: unknown }).dir;
      return typeof d === 'string' ? d : undefined;
    } catch {
      return undefined;
    }
  };
  let names: string[] = [];
  try {
    names = readdirSync(root);
  } catch {
    // no floor has kept its data here yet
  }
  const before = names.find((n) => whose(n) === dir);
  if (before) return path.join(root, before);
  let name = id;
  for (let n = 2; names.includes(name); n++) name = `${id}-${n}`;
  return path.join(root, name);
}

/** Makes a floor's data folder, marked with the checkout it's for. Throws when it can't. */
export function makeFloorData(data: string, dir: string, repo?: string) {
  mkdirSync(data, { recursive: true, mode: 0o700 });
  const mark = path.join(data, MARK);
  if (!existsSync(mark)) writeFileSync(mark, `${JSON.stringify({ dir, repo }, null, 2)}\n`, { mode: 0o600 });
}

/**
 * The checkout someone typed the folder of (~/code/app): its top folder, as an absolute path, or why
 * it can't be a floor. It has to be the top of a git checkout, so workers get worktrees of it.
 */
export function localCheckout(typed: string, home = os.homedir()): string {
  const t = typed.trim();
  const dir = path.resolve(t === '~' || /^~[\\/]/.test(t) ? path.join(home, t.slice(1)) : t);
  if (!existsSync(dir)) throw new Error(`There's no folder at ${dir}`);
  if (!statSync(dir).isDirectory()) throw new Error(`${dir} isn't a folder`);
  let top: string;
  try {
    top = execFileSync('git', ['rev-parse', '--show-toplevel'], { cwd: dir, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'], timeout: 10_000 }).trim();
  } catch {
    throw new Error(`${dir} isn't a git checkout — the office gives each worker a worktree of it`);
  }
  if (path.resolve(top) !== realpathSync(dir)) throw new Error(`${dir} is inside the checkout at ${top} — add that folder instead`);
  return dir;
}

/**
 * The data folder of the floor whose checkout is `dir`, as the office in `officeHome` keeps it, for
 * commands run without the office (agent-office prune). Its own .agent-office when no floor says otherwise.
 */
export function dataDirOf(dir: string, officeHome: string): string {
  try {
    const defs = JSON.parse(readFileSync(path.join(officeHome, '.agent-office', 'floors.json'), 'utf8')) as { dir?: unknown; data?: unknown }[];
    const def = defs.find((d) => typeof d.dir === 'string' && path.resolve(d.dir) === path.resolve(dir));
    if (typeof def?.data === 'string' && path.isAbsolute(def.data)) return def.data;
  } catch {
    // no office there, or no floors
  }
  return path.join(dir, '.agent-office');
}
