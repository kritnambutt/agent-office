/**
 * Hiring, as the 3D office and the 2D view (/lite) both do it. No three.js here: the 2D view imports it.
 */
import { store } from '../state';

/** Whether the office hires workers across repositories (see repoChoices). */
const ACROSS_REPOS = false;

/**
 * The building's other projects a new worker can work in too, each in a worktree of its own (see
 * WorkerInfo.repos). None for now: the Go office turns down a hire across repositories until that part
 * of the port lands (workerSpawn in internal/office/workers.go), so nobody is offered what fails.
 */
export function repoChoices(): { id: string; name: string }[] {
  if (!ACROSS_REPOS) return [];
  return store.floors.filter((f) => f.id !== store.floor && f.branch && !f.cloning).map((f) => ({ id: f.id, name: f.name }));
}
