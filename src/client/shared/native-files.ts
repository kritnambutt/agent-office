// In the desktop app, the composer's + attaches files with the computer's own file picker (Finder's
// on a Mac): the page asks with `hive-deck:pick-files` through the window's script bridge, and the
// app (desktop/files.go) hands back the files chosen by calling window.hiveDeckPickedFiles. They're
// paths on the computer the office runs on, so nothing is copied. In a browser there's no bridge,
// and the browser's own file chooser is used, the files going up to the office.

import { sendToApp } from './outside';

interface Picked {
  paths: string[];
  error?: string;
}

type Receiver = (p: Picked) => void;

let waiting: Receiver | null = null;

/** Whether the computer's own file picker can be used: in the desktop app. */
export function nativeFiles(): boolean {
  return sendToApp !== null;
}

/** Shows the computer's file picker and resolves to the files chosen ([] when cancelled). */
export function pickNativeFiles(): Promise<string[]> {
  const send = sendToApp;
  if (!send) return Promise.reject(new Error('Not in the desktop app'));
  return new Promise((resolve, reject) => {
    const before = waiting;
    waiting = (p) => {
      before?.(p);
      if (p.error) reject(new Error(p.error));
      else resolve(p.paths);
    };
    if (before) return;
    (window as unknown as { hiveDeckPickedFiles: Receiver }).hiveDeckPickedFiles = (p) => {
      const fn = waiting;
      waiting = null;
      fn?.({ paths: Array.isArray(p?.paths) ? p.paths.filter((x) => typeof x === 'string') : [], error: p?.error });
    };
    send('wails:runtime:ready');
    send('hive-deck:pick-files');
  });
}
