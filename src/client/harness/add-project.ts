// Add a project from the harness itself. In the desktop app that's the computer's own folder picker
// (Finder's on a Mac), and any folder will do, git or not; in a browser it's the elevator's
// built-in picker, since a web page can't learn where a folder is. Either way the app's window
// never has to send anyone to the Agent Office for it, and, like there, only admins add folders on
// the office's machine; everyone else is told where projects come from.

import type { ServerMsg } from '../../shared/protocol';
import type { Net } from '../net';
import { nativeFolders, pickNativeFolders } from '../shared/native-folders';
import { store } from '../state';
import { $, toast } from '../ui/dom';
import { openFolderPicker, routeFolderPickerMessage } from '../ui/folderpicker';

type Added = Extract<ServerMsg, { t: 'floor.added' }>;

const waiters = new Set<(msg: Added) => boolean>();

/** Longer than the office takes to set up a floor in a folder. */
const ADD_MS = 60_000;

/** Server messages for the picker: its folder listings and the floors it adds. */
export function routeAddProjectMessage(msg: ServerMsg) {
  routeFolderPickerMessage(msg);
  if (msg.t === 'floor.added') for (const fn of [...waiters]) if (fn(msg)) waiters.delete(fn);
}

/** The first project: go to it. */
function arrive(net: Net, floors: string[]) {
  if (!store.floor && floors.length) net.send({ t: 'floor.go', floor: floors[0] });
}

const nameOf = (path: string) => path.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || path;

/** Adds one folder as a project: its floor, or why it couldn't be added. */
function addOne(net: Net, path: string): Promise<{ floor?: string; error?: string }> {
  return new Promise((resolve) => {
    const timer = window.setTimeout(() => {
      waiters.delete(hear);
      resolve({ error: "the office didn't answer — try again" });
    }, ADD_MS);
    const hear = (msg: Added) => {
      if (msg.repo !== path) return false;
      clearTimeout(timer);
      resolve(msg.floor ? { floor: msg.floor } : { error: msg.error ?? "couldn't be added" });
      return true;
    };
    waiters.add(hear);
    net.send({ t: 'floor.add', repo: path });
  });
}

/** Adds the folders picked in the computer's own picker, one after another, saying how it went. */
async function addFolders(net: Net, paths: string[]) {
  if (!paths.length) return;
  const added: string[] = [];
  for (const path of paths) {
    const r = await addOne(net, path);
    if (r.floor) added.push(r.floor);
    else toast(`${nameOf(path)}: ${r.error}`, 'error');
  }
  arrive(net, added);
}

/** Opens a folder picker to add projects (admins only), from the + beside Projects or the composer's project menu. */
export function addProject(net: Net) {
  if (!store.me.admin) return toast('Only an admin of this office can add projects from folders on its machine.', 'warn');
  if (nativeFolders()) {
    pickNativeFolders().then(
      (paths) => addFolders(net, paths),
      (e: Error) => toast(`Couldn't open the folder picker: ${e.message}`, 'error'),
    );
    return;
  }
  openFolderPicker({
    net,
    watchAdded: (fn) => (waiters.add(fn), () => waiters.delete(fn)),
    done: (floors) => arrive(net, floors),
  });
}

/** The + beside Projects, and the button that stands in for an empty list. */
export function installAddProject(net: Net, open = $('hx-add-project')) {
  open.addEventListener('click', () => addProject(net));
}
