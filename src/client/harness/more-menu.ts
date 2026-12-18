// "More" at the foot of the harness's side: the things you open now and then (Replay, Agents,
// Pair a phone, Guide, the Agent Office) in a small menu, so the side keeps to your work.
// It closes on a pick, a click outside it, or Esc.

import './more-menu.css';
import { $ } from '../ui/dom';

export function installMoreMenu() {
  const button = $('hx-more');
  const menu = $('hx-more-menu');
  const set = (open: boolean) => {
    menu.hidden = !open;
    button.setAttribute('aria-expanded', String(open));
    button.classList.toggle('on', open);
  };
  button.addEventListener('click', () => {
    set(menu.hidden === true);
    if (!menu.hidden) menu.querySelector<HTMLElement>('.hx-item')?.focus();
  });
  menu.addEventListener('click', (e) => (e.target as HTMLElement).closest('.hx-item') && set(false));
  document.addEventListener('pointerdown', (e) => !menu.hidden && !(e.target as HTMLElement).closest('.hx-more') && set(false));
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape' || menu.hidden) return;
    e.stopPropagation();
    set(false);
    button.focus();
  });
}
