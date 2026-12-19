// Dictation: a 🎤 on a prompt box and in a worker's terminal. Hold it (or Ctrl+Space) and talk, and
// what you said is typed in where the cursor is once you let go; a quick tap leaves it listening,
// hands free, until the next one. Nothing is sent for you: you read it over and press Enter yourself.
// The listening is the browser's own (see speech.ts), so where a browser has none there's no 🎤.

import './dictate.css';
import { h, onModalChange, toast } from './dom';
import { chooseMic, chosenMic, mics, wave } from './micwave';
import { earsReady, earsStatus, hearWithWhisper, languageNames, setTidy, tidyOn, warmEars, type EarsStatus } from './ears';
import { openSetup } from './setup';
import { checkOnDevice, listen, onDeviceReady, prepareOnDevice, PushToTalk, speechLang, speechSupport, spliceSpoken, type ListenHandlers, type Listening } from './speech';

export interface DictateTarget {
  /** Puts a phrase where the cursor is. */
  insert(text: string): void;
  /** Whether it can't take words right now (a worker that's asleep). */
  off?(): boolean;
}

export interface Dictation {
  /** The 🎤, or null where the browser can't listen. */
  button: HTMLButtonElement | null;
  /** The words as they're heard, to put over whatever is being dictated into. Hidden until it listens. */
  live: HTMLElement;
  /** Give it each keydown of what's being dictated into: true when it was Ctrl+Space, which it took. */
  key(e: KeyboardEvent): boolean;
  /** Stops listening, for good: what was being dictated into is gone. */
  drop(): void;
}

const TITLE = 'Dictate: hold to talk (or hold Ctrl+Space) and let go, and what you said is typed in. A quick click leaves it listening until you click again';

const LANGUAGE_KEY = 'agent-office.dictation-language';
const THAI = 'th-TH';
const THAI_OFFLINE = 'thai-offline';
export type Language = '' | typeof THAI | typeof THAI_OFFLINE;

/** The languages dictation listens in, for the ⌄ menu and Settings › Dictation. */
export const languages = (): { id: Language; label: string }[] => [
  { id: '', label: `Auto (${speechLang()})` },
  { id: THAI, label: 'ไทย' },
  { id: THAI_OFFLINE, label: 'ไทย Offline' },
];

let selectedLanguage: Language = '';
try {
  const saved = localStorage.getItem(LANGUAGE_KEY);
  if (saved === THAI || saved === THAI_OFFLINE) selectedLanguage = saved;
} catch {
  // The choice still works for this page when storage is unavailable.
}

let thaiOfflinePreparing = false;

/** The language dictation listens in now. */
export const dictationLanguage = (): Language => selectedLanguage;

/** Picks the language dictation listens in, kept in this browser. */
export function setLanguage(value: Language) {
  active?.abort();
  selectedLanguage = value;
  try {
    localStorage.setItem(LANGUAGE_KEY, selectedLanguage);
  } catch {
    // The page can still use the selection.
  }
  checkOnDevice(selectedLanguage ? THAI : speechLang());
}

/**
 * The ⌄ beside a 🎤: which microphone to listen to, and in what language. Auto is the browser's
 * own language; the recognizer the browser comes with can't tell languages apart by itself.
 */
function micMenu(): HTMLElement {
  const micSelect = h('select.dictate-pick', { 'aria-label': 'Microphone' }, h('option', { value: '' }, 'System default')) as HTMLSelectElement;
  const langSelect = h(
    'select.dictate-pick',
    { 'aria-label': 'Dictation language' },
    ...languages().map((l) => h('option', { value: l.id, lang: l.id ? 'th' : undefined }, l.label)),
  ) as HTMLSelectElement;
  const note = h('p.dictate-menu-note', {});
  const langLabel = h('label', {}, 'Language', langSelect);
  const earsText = h('span', {});
  const earsBtn = h('button.btn.dictate-ears-setup', { type: 'button' }, 'Set up') as HTMLButtonElement;
  const earsLine = h('div.dictate-ears', {}, earsText, earsBtn);
  const tidyBox = h('input', { type: 'checkbox' }) as HTMLInputElement;
  const tidyText = h('span', {});
  const tidyBtn = h('button.btn.dictate-ears-setup', { type: 'button' }, 'Set up') as HTMLButtonElement;
  const tidyLine = h(
    'div.dictate-ears.dictate-tidy',
    {},
    h('label.dictate-check', { title: 'After Whisper, a small model on this computer (Typhoon 2.5, 4B) fixes words it misheard, such as ทะสอบ for ทดสอบ. A fix that changes too much is thrown away.' }, tidyBox, 'Fix misheard words'),
    tidyText,
    tidyBtn,
  );
  const pop = h(
    'div.dictate-menu.hidden',
    { role: 'dialog', 'aria-label': 'Dictation settings' },
    h('label', {}, 'Microphone', micSelect),
    langLabel,
    earsLine,
    tidyLine,
    note,
  );
  /** Whisper on the office's computer: ready, or a way to the Setup window, which installs it. */
  const showEars = (st: EarsStatus | undefined) => {
    if (!st) {
      earsLine.classList.add('hidden');
      return;
    }
    earsLine.classList.remove('hidden');
    langLabel.classList.toggle('hidden', st.ready);
    earsBtn.classList.toggle('hidden', st.ready);
    const spoken = languageNames(st.languages);
    if (st.ready) earsText.textContent = spoken ? `Language: ${spoken}, told apart by itself, with Whisper on this computer.` : 'Language: detected by itself, with Whisper on this computer.';
    else earsText.textContent = `To detect the language by itself, set up Whisper on this computer.${st.error ? ` ${st.error}` : ''}`;
    // Fixing misheard words comes after Whisper, so it shows once Whisper is there.
    const tidy = st.tidy;
    tidyLine.classList.toggle('hidden', !st.ready || !tidy);
    tidyBox.checked = tidyOn();
    tidyBox.disabled = !tidy?.ready;
    tidyBtn.classList.toggle('hidden', !!tidy?.ready);
    if (!tidy?.ready) tidyText.textContent = 'Needs llama.cpp and the Typhoon model (2.5 GB), on this computer.';
    else tidyText.textContent = tidy.error ? tidy.error : 'With Typhoon 2.5 on this computer; about 3 GB of memory while you dictate.';
  };
  tidyBox.addEventListener('change', () => {
    setTidy(tidyBox.checked);
    if (tidyBox.checked) warmEars();
  });
  tidyBtn.addEventListener('click', () => {
    close();
    openSetup('Dictation');
  });
  earsBtn.addEventListener('click', () => {
    close();
    openSetup('Dictation');
  });
  const toggle = h('button.btn.dictate-more', { type: 'button', title: 'Pick the microphone and language', 'aria-label': 'Dictation settings', 'aria-expanded': 'false' }, '⌄');
  const wrap = h('span.dictate-menu-wrap', {}, toggle, pop);
  const close = () => {
    pop.classList.add('hidden');
    toggle.setAttribute('aria-expanded', 'false');
    document.removeEventListener('pointerdown', outside, true);
  };
  const outside = (e: Event) => {
    if (!wrap.contains(e.target as Node)) close();
  };
  const fill = async () => {
    const list = await mics().catch(() => []);
    const picked = chosenMic();
    micSelect.replaceChildren(h('option', { value: '' }, 'System default'), ...list.map((m) => h('option', { value: m.id }, m.label)));
    micSelect.value = list.some((m) => m.id === picked) ? picked : '';
    note.textContent = list.length && list.every((m) => /^Microphone \d+$/.test(m.label)) ? 'Names show after you first allow the microphone.' : '';
  };
  toggle.addEventListener('mousedown', (e) => e.preventDefault());
  toggle.addEventListener('click', () => {
    if (!pop.classList.contains('hidden')) return close();
    langSelect.value = selectedLanguage;
    pop.classList.remove('hidden');
    toggle.setAttribute('aria-expanded', 'true');
    document.addEventListener('pointerdown', outside, true);
    void fill();
    void earsStatus().then(showEars);
  });
  pop.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      e.stopPropagation();
      close();
      toggle.focus();
    }
  });
  micSelect.addEventListener('change', () => {
    active?.abort();
    chooseMic(micSelect.value);
  });
  langSelect.addEventListener('change', () => setLanguage(langSelect.value as Language));
  return wrap;
}

async function prepareThaiOffline() {
  if (thaiOfflinePreparing) return;
  thaiOfflinePreparing = true;
  toast('Checking the offline Thai speech pack. Chrome may download it on first use.');
  try {
    if (await prepareOnDevice(THAI)) toast('Offline Thai dictation is ready. Press the microphone again to speak.');
    else toast('Offline Thai dictation is unavailable in this browser. Try Chrome or select ไทย to use the browser’s speech service.', 'warn');
  } catch {
    toast('Chrome couldn’t prepare the offline Thai speech pack. Check your connection and try again.', 'warn');
  } finally {
    thaiOfflinePreparing = false;
  }
}

// Whether the office has Whisper set up, so the first press already knows where to send the sound.
void earsStatus();

/** The one that's listening now: there's one microphone, so a second 🎤 cuts off the first. */
let active: { button: HTMLElement; abort(): void } | null = null;
const watchers = new Set<(on: boolean) => void>();

/** Hears when dictation starts and stops listening (voice chat mutes you meanwhile, see features/dictation). */
export function onDictating(fn: (on: boolean) => void) {
  watchers.add(fn);
}

// A window that closes takes its 🎤 with it.
onModalChange(() => {
  if (active && !active.button.isConnected) active.abort();
});

/** The end of what's being heard, which is the part that's changing. */
function tail(text: string, max = 90): string {
  return text.length > max ? `…${text.slice(text.length - max)}` : text;
}

export function dictation(target: DictateTarget, opts: { label?: string } = {}): Dictation {
  const words = h('span.dictate-words', {});
  const meter = wave();
  const live = h('div.dictate-live.hidden', { role: 'status' }, meter.el, words);
  if (speechSupport() === 'none') return { button: null, live, key: () => false, drop() {} };
  checkOnDevice(selectedLanguage ? THAI : speechLang());

  const button = h('button.btn.dictate-mic', { type: 'button', title: TITLE, 'aria-label': 'Dictate', 'aria-pressed': 'false' }, opts.label ? `🎤 ${opts.label}` : '🎤');
  let listening: Listening | null = null;
  /** Opening the microphone, before the recognizer starts: a stop now means never start it. */
  let opening = false;
  const paint = (interim = '') => {
    const on = !!listening || opening;
    button.classList.toggle('live', on);
    button.setAttribute('aria-pressed', String(on));
    live.classList.toggle('hidden', !on);
    words.textContent = !on ? '' : interim ? tail(interim) : 'Listening…';
    if (!on) meter.stop();
  };

  const start = () => {
    if (listening || opening || target.off?.()) return;
    if (speechSupport() === 'insecure') {
      toast('Dictation needs HTTPS (or localhost), like voice. Ask whoever runs the office to enable TLS.', 'warn');
      return;
    }
    const local = !earsReady() && selectedLanguage === THAI_OFFLINE;
    if (local && !onDeviceReady(THAI)) {
      void prepareThaiOffline();
      return;
    }
    active?.abort();
    const lang = selectedLanguage ? THAI : speechLang();
    if (earsReady()) warmEars();
    opening = true;
    let cancelled = false;
    active = {
      button,
      abort: () => {
        cancelled = true;
        opening = false;
        active = null;
        paint();
      },
    };
    paint();
    // The waveform's microphone first: a picked one is what the recognizer listens to, where it can.
    void meter.start().then((track) => {
      if (cancelled) return meter.stop();
      opening = false;
      let over = false;
      const handlers: ListenHandlers = {
        interim: (text) => paint(text),
        said: (text) => target.insert(text),
        end: (problem) => {
          over = true;
          if (listening && listening === mine) {
            listening = null;
            active = null;
            watchers.forEach((fn) => fn(false));
          }
          paint();
          if (problem) toast(problem, 'warn');
        },
      };
      // Whisper on the office's computer when it has it (it tells the language itself), else the browser's own.
      const mine: Listening = earsReady() && track && !local ? hearWithWhisper(handlers, track) : listen(handlers, { lang, local, track: chosenMic() ? track : undefined });
      // It couldn't even start.
      if (over) {
        active = null;
        return paint();
      }
      listening = mine;
      active = { button, abort: () => mine.abort() };
      paint();
      watchers.forEach((fn) => fn(true));
    });
  };
  const stop = () => {
    if (opening) active?.abort();
    else listening?.stop();
  };
  const talk = new PushToTalk({ live: () => !!listening || opening, start, stop });

  // The button: held down it's push to talk, and it never takes the focus from what you're typing in.
  const ups = ['pointerup', 'pointercancel'] as const;
  const lift = () => {
    for (const up of ups) window.removeEventListener(up, lift, true);
    talk.release();
  };
  button.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    // Let go anywhere, off the button or off the window, and it still hears of it.
    for (const up of ups) window.addEventListener(up, lift, true);
    try {
      button.setPointerCapture(e.pointerId);
    } catch {
      // that pointer is gone already
    }
    talk.press();
  });
  button.addEventListener('lostpointercapture', lift);
  button.addEventListener('mousedown', (e) => e.preventDefault());
  button.addEventListener('contextmenu', (e) => e.preventDefault());
  // Pressed from the keyboard (Enter or Space on it), there's no letting go to wait for: it turns on, or off.
  button.addEventListener('click', (e) => {
    if (e.detail !== 0) return;
    if (listening || opening) stop();
    else start();
  });

  // Ctrl+Space: held down it's push to talk too. Letting go of either key ends it, wherever that happens.
  const letGo = () => {
    window.removeEventListener('keyup', onKeyUp, true);
    window.removeEventListener('blur', letGo);
    talk.release();
  };
  const onKeyUp = (e: KeyboardEvent) => {
    if (e.code === 'Space' || e.key === 'Control') letGo();
  };

  return {
    button,
    live,
    key(e) {
      if (e.type !== 'keydown' || e.code !== 'Space' || !e.ctrlKey || e.altKey || e.metaKey || e.shiftKey) return false;
      e.preventDefault();
      e.stopPropagation();
      // The key repeats while it's held.
      if (e.repeat || talk.down) return true;
      talk.press();
      window.addEventListener('keyup', onKeyUp, true);
      window.addEventListener('blur', letGo);
      return true;
    },
    drop() {
      letGo();
      lift();
      if (opening) active?.abort();
      listening?.abort();
      meter.stop();
    },
  };
}

export interface DictateParts {
  /** The box, with the words and waveform under it while it listens. */
  field: HTMLElement;
  /** The 🎤 and its ⌄, to put where they fit (beside a Send button, say); null where the browser can't listen. */
  controls: HTMLElement | null;
}

/** A text box you can dictate into, and its 🎤, apart: for a box that puts its 🎤 beside its Send. */
export function dictateParts(field: HTMLTextAreaElement | HTMLInputElement): DictateParts {
  const d = dictation({
    off: () => field.disabled,
    insert: (text) => {
      const start = field.selectionStart ?? field.value.length;
      const r = spliceSpoken(field.value, start, field.selectionEnd ?? start, text);
      field.value = r.value;
      field.setSelectionRange(r.caret, r.caret);
      field.dispatchEvent(new Event('input', { bubbles: true }));
    },
  });
  if (!d.button) return { field, controls: null };
  field.addEventListener('keydown', (e) => void d.key(e as KeyboardEvent));
  return {
    field: h('div.dictate-field.dictate-under', { class: field instanceof HTMLInputElement ? 'line' : '' }, field, d.live),
    controls: h('div.dictate-controls', {}, d.button, micMenu()),
  };
}

/**
 * A text box you can dictate into: the box with a 🎤 in its corner, to put where the box would go.
 * What you say goes in where its cursor is. Where the browser can't listen, it's the box as it was.
 */
export function dictateField(field: HTMLTextAreaElement | HTMLInputElement): HTMLElement {
  const parts = dictateParts(field);
  if (!parts.controls) return field;
  parts.field.classList.remove('dictate-under');
  parts.field.append(parts.controls);
  return parts.field;
}
