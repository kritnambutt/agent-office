// The ways into Settings: Settings at the bottom of the side, ⌘, (Ctrl+, elsewhere), the desktop
// app's Hive Deck › Settings… (which calls window.hiveDeckOpenSettings, or loads /harness#settings
// from another page), and an address that ends in #settings or #settings/<pane>.

import type { Net } from '../net';
import { $ } from '../ui/dom';
import { isPane, openHarnessSettings } from './settings';

let connected = false;
let waiting: (() => void) | null = null;

/** Opens Settings now, or once the office is connected, since what it shows comes from the office. */
function openWhenUp(net: Net, pane?: string) {
  const go = () => openHarnessSettings(net, pane && isPane(pane) ? pane : undefined);
  if (connected) go();
  else waiting = go;
}

/** Opens Settings at the pane an address's #settings/<pane> names, then takes the hash off again. */
export function openSettingsAt(net: Net, hash: string) {
  openWhenUp(net, hash.split('/')[1]);
  history.replaceState(null, '', location.pathname);
}

export function installSettings(net: Net) {
  net.onStatus((up) => {
    connected = up;
    if (up && waiting) {
      const go = waiting;
      waiting = null;
      go();
    }
  });
  $('hx-settings').addEventListener('click', () => openWhenUp(net));
  (window as unknown as { hiveDeckOpenSettings: () => void }).hiveDeckOpenSettings = () => openWhenUp(net);
  document.addEventListener('keydown', (e) => {
    if (e.key !== ',' || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return;
    e.preventDefault();
    openWhenUp(net);
  });
  window.addEventListener('hashchange', () => {
    const want = location.hash.slice(1);
    if (want.startsWith('settings')) openSettingsAt(net, want);
  });
}
