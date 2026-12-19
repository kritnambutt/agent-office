// A quiet chip that opens a small menu, as the composer's agent pickers have them (model-picker.css
// draws both): used for where a new session works (its project and its branch) and how it starts.
// The menu opens under its chip, or over it when there's more room there; Esc or a click outside
// closes it, and the arrow keys walk its items.

import './model-picker.css';
import { h } from '../ui/dom';

const CHECK = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8.5l3 3 6-7"/></svg>';
const CARET = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4.5 6.5 8 10l3.5-3.5"/></svg>';

export const icon = (cls: string, svg: string) => {
  const el = h('span', { class: cls });
  el.innerHTML = svg;
  return el;
};

export const caret = () => icon('mp-caret', CARET);

/** A line of a menu: a label with an optional note under it, ticked when on. */
export function menuItem(label: Node | string, on: boolean, act: () => void, opts: { note?: string; disabled?: boolean; lead?: Node } = {}) {
  const b = h(
    'button.mp-item',
    { type: 'button', role: 'menuitemradio', 'aria-checked': String(on), disabled: opts.disabled },
    opts.lead ?? null,
    h('span.mp-label', {}, label, opts.note ? h('small', {}, opts.note) : null),
    on ? icon('mp-check', CHECK) : null,
  );
  b.addEventListener('click', act);
  return b;
}

export interface ChipMenu {
  element: HTMLElement;
  chip: HTMLButtonElement;
  /** Draws the chip again (and the menu, when it's open). */
  paint(): void;
  close(): void;
}

export interface ChipMenuOptions {
  title: string;
  /** The menu's edge that lines up with the chip's. */
  align: 'left' | 'right';
  /** What the chip shows. */
  face(): Node[];
  /** Fills the menu; `close` shuts it. */
  build(menu: HTMLElement, close: () => void): void;
}

export function chipMenu(opts: ChipMenuOptions): ChipMenu {
  const chip = h('button.mp-chip', { type: 'button', 'aria-haspopup': 'menu', 'aria-expanded': 'false', title: opts.title }) as HTMLButtonElement;
  const element = h('div.mp-wrap', {}, chip);
  let menu: HTMLElement | null = null;

  const close = () => {
    if (!menu) return;
    menu.remove();
    menu = null;
    chip.setAttribute('aria-expanded', 'false');
    chip.classList.remove('on');
  };

  const fill = () => {
    if (!menu) return;
    menu.replaceChildren();
    opts.build(menu, close);
    const r = chip.getBoundingClientRect();
    const below = window.innerHeight - r.bottom - 12;
    const above = r.top - 12;
    const up = menu.offsetHeight > below && above > below;
    menu.classList.toggle('up', up);
    // Never past the window's edge: a long menu scrolls instead.
    menu.style.maxHeight = `${Math.max(160, up ? above : below)}px`;
  };

  const paint = () => {
    chip.replaceChildren(...opts.face());
    fill();
  };

  chip.addEventListener('click', () => {
    if (menu) return close();
    menu = h('div.mp-menu', { role: 'menu', class: opts.align === 'left' ? 'mp-left' : '' });
    element.append(menu);
    fill();
    chip.setAttribute('aria-expanded', 'true');
    chip.classList.add('on');
    (menu.querySelector<HTMLElement>('input') ?? menu.querySelector<HTMLElement>('.mp-item[aria-checked="true"]') ?? menu.querySelector<HTMLElement>('.mp-item'))?.focus();
  });

  element.addEventListener('keydown', (e) => {
    if (!menu) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close();
      chip.focus();
      return;
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const items = [...menu.querySelectorAll<HTMLElement>('.mp-item:not(:disabled)')].filter((b) => !b.hidden);
    if (!items.length) return;
    e.preventDefault();
    const i = items.indexOf(document.activeElement as HTMLElement);
    items[(i + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length].focus();
  });
  const outside = (e: PointerEvent) => {
    if (!element.isConnected) return document.removeEventListener('pointerdown', outside);
    if (menu && !element.contains(e.target as Node)) close();
  };
  document.addEventListener('pointerdown', outside);

  paint();
  return { element, chip, paint, close };
}
