/**
 * The guided tour's card: one step at a time along the bottom of the screen, with the office in view
 * above it. A step about something on the screen gets a spotlight round it, and one about somewhere in
 * the building a pin over it (the camera goes there: see index.ts).
 */
import './ui.css';
import { h, openModal, setDoing, type Modal } from '../../ui/dom';
import { LANGS, LANG_NAMES, type Lang, type Step, type TourCopy } from './steps';

export interface CardHandlers {
  next(): void;
  back(): void;
  lang(lang: Lang): void;
  /** Closed, by its ✕, Esc, Skip or the last step's button. */
  closed(): void;
}

export interface Card {
  /** Draws step `i` (from 0) of `n`, in `lang`. */
  show(step: Step, copy: TourCopy, lang: Lang, i: number, n: number): void;
  /** Puts the spotlight round `el`, dimming the rest of the screen; null takes it off. */
  spotlight(el: Element | null): void;
  /** Puts the pin at a spot on the screen (CSS pixels) saying `label`; null takes it away. */
  pin(at: { x: number; y: number } | null, label?: string): void;
  close(): void;
}

/** `**bold**` in `text`, as nodes. */
function rich(text: string): (Node | string)[] {
  return text.split('**').map((part, i) => (i % 2 ? h('b', {}, part) : part));
}

/** Opens the card (see Card). It's a window like any other: Esc and its ✕ close it, and you're back to looking around. */
export function openTourCard(on: CardHandlers): Card {
  const icon = h('span.tour-icon', { 'aria-hidden': 'true' });
  const title = h('h2');
  const langs = h('div.tour-langs', { role: 'group', 'aria-label': 'Language' });
  const body = h('div.body');
  const foot = h('footer');
  const el = h('div.modal.tour-card', { role: 'dialog', 'aria-label': 'Guided tour' }, h('header', {}, icon, title, langs), body, foot);
  const spot = h('div.tour-spot.hidden', { 'aria-hidden': 'true' });
  const pinLabel = h('span.tour-pin-label');
  const pin = h('div.tour-pin.hidden', { 'aria-hidden': 'true' }, pinLabel, h('i'));
  /** What the spotlight is on, to follow it when the window's resized. */
  let lit: Element | null = null;

  // ← and → turn the pages wherever focus is; Enter and Space press whichever button has it (Next, to begin with).
  const onKey = (e: KeyboardEvent) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    e.preventDefault();
    e.stopPropagation();
    if (e.key === 'ArrowRight') on.next();
    else on.back();
  };
  const place = () => {
    spot.classList.toggle('hidden', !lit);
    if (!lit) return;
    const r = lit.getBoundingClientRect();
    const pad = 6;
    Object.assign(spot.style, { left: `${r.left - pad}px`, top: `${r.top - pad}px`, width: `${r.width + pad * 2}px`, height: `${r.height + pad * 2}px` });
  };

  const modal: Modal = openModal(el, {
    // A stray click on the office mustn't end the tour: its ✕, Esc and Skip do.
    backdropCloses: false,
    onClose: () => {
      window.removeEventListener('keydown', onKey, true);
      window.removeEventListener('resize', place);
      on.closed();
    },
  });
  modal.backdrop.classList.add('tour-backdrop');
  modal.backdrop.append(spot, pin);
  window.addEventListener('keydown', onKey, true);
  window.addEventListener('resize', place);

  return {
    show(step, copy, lang, i, n) {
      const words = copy.steps[step.id];
      const last = i === n - 1;
      icon.textContent = step.icon;
      title.textContent = words.title;
      el.setAttribute('aria-label', `${copy.ui.name}: ${words.title}`);
      el.lang = lang;
      setDoing(modal, copy.ui.doing);
      langs.replaceChildren(...LANGS.map((l) => h('button.tour-lang', { type: 'button', lang: l, 'aria-pressed': String(l === lang), onclick: () => on.lang(l) }, LANG_NAMES[l])));
      body.replaceChildren(
        ...(words.body ?? []).map((p) => h('p', {}, ...rich(p))),
        ...(words.keys ? [h('div.tour-keys', {}, ...words.keys.flatMap(([k, what]) => [h('span.tour-key', {}, k), h('span', {}, ...rich(what))]))] : []),
        ...(words.foot ? [h('p.tour-foot', {}, ...rich(words.foot))] : []),
      );
      body.scrollTop = 0;
      const next = h('button.btn.primary', { type: 'button', onclick: () => (last ? modal.close() : on.next()) }, last ? copy.ui.done : `${copy.ui.next} →`);
      foot.replaceChildren(
        h('span.grow.tour-progress', {}, h('span.tour-dots', { 'aria-hidden': 'true' }, ...Array.from({ length: n }, (_, d) => h('i', { class: d === i ? 'on' : d < i ? 'seen' : '' }))), copy.ui.count(i + 1, n)),
        i === 0 ? h('button.tour-skip', { type: 'button', onclick: () => modal.close() }, copy.ui.skip) : h('button.btn', { type: 'button', onclick: () => on.back() }, `← ${copy.ui.back}`),
        next,
      );
      next.focus({ preventScroll: true });
    },
    spotlight(target) {
      lit = target;
      place();
    },
    pin(at, label) {
      pin.classList.toggle('hidden', !at);
      if (!at) return;
      if (label !== undefined && pinLabel.textContent !== label) pinLabel.textContent = label;
      pin.style.transform = `translate(${Math.round(at.x)}px, ${Math.round(at.y)}px)`;
    },
    close: () => modal.close(),
  };
}
