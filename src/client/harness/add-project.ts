// Add a project from the harness itself: the elevator's folder picker, so the app's window never has
// to send anyone to the Agent Office for it. Like there, only admins look through the folders on the
// office's machine; everyone else is told where projects come from.

import type { ServerMsg } from '../../shared/protocol';
import type { Net } from '../net';
import { store } from '../state';
import { $, toast } from '../ui/dom';
import { openFolderPicker, routeFolderPickerMessage } from '../ui/folderpicker';

type Added = Extract<ServerMsg, { t: 'floor.added' }>;

const waiters = new Set<(msg: Added) => boolean>();

/** Server messages for the picker: its folder listings and the floors it adds. */
export function routeAddProjectMessage(msg: ServerMsg) {
  routeFolderPickerMessage(msg);
  if (msg.t === 'floor.added') for (const fn of [...waiters]) if (fn(msg)) waiters.delete(fn);
}

/** Opens the folder picker to add projects (admins only), from the + beside Projects or the composer's project menu. */
export function addProject(net: Net) {
  if (!store.me.admin) return toast('Only an admin of this office can add projects from folders on its machine.', 'warn');
  openFolderPicker({
    net,
    watchAdded: (fn) => (waiters.add(fn), () => waiters.delete(fn)),
    // The first project: go to it.
    done: (floors) => {
      if (!store.floor && floors.length) net.send({ t: 'floor.go', floor: floors[0] });
    },
  });
}

/** The + beside Projects, and the button that stands in for an empty list. */
export function installAddProject(net: Net, open = $('hx-add-project')) {
  open.addEventListener('click', () => addProject(net));
}
