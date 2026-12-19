// In the desktop app, projects are picked with the computer's own folder picker (Finder's on a Mac)
// rather than the office's built-in one. The page asks with `hive-deck:pick-folders` through the
// window's script bridge (outside.ts); the app (desktop/folders.go) shows the picker over the window
// and hands back the folders chosen by calling window.hiveDeckPickedFolders. In a browser there's no
// bridge, and the built-in picker is used instead.

import { sendToApp } from './outside';

interface Picked {
  paths: string[];
  error?: string;
}

type Receiver = (p: Picked) => void;

let waiting: Receiver | null = null;

/** Whether the computer's own folder picker can be used: in the desktop app. */
export function nativeFolders(): boolean {
  return sendToApp !== null;
}

/**
 * Shows the computer's folder picker and resolves to the folders chosen, as absolute paths ([] when
 * cancelled). Rejects with what went wrong, or at once outside the app.
 */
export function pickNativeFolders(): Promise<string[]> {
  const send = sendToApp;
  if (!send) return Promise.reject(new Error('Not in the desktop app'));
  // One picker at a time: a second ask while it's open is the same one.
  return new Promise((resolve, reject) => {
    const before = waiting;
    waiting = (p) => {
      before?.(p);
      if (p.error) reject(new Error(p.error));
      else resolve(p.paths);
    };
    if (before) return;
    (window as unknown as { hiveDeckPickedFolders: Receiver }).hiveDeckPickedFolders = (p) => {
      const fn = waiting;
      waiting = null;
      fn?.({ paths: Array.isArray(p?.paths) ? p.paths.filter((x) => typeof x === 'string') : [], error: p?.error });
    };
    // The office's pages don't load the app's runtime, which says when it's there: say so, or the
    // app holds the answer back.
    send('wails:runtime:ready');
    send('hive-deck:pick-folders');
  });
}
