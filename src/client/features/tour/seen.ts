// What this browser remembers of the guided tour: whether you've had it (it opens by itself only the
// first time), and the language you read it in. Every read and write shrugs off blocked storage.

import { LANGS, type Lang } from './steps';

const KEY = 'agent-office.tour';

export interface TourMemory {
  seen: boolean;
  lang: Lang;
}

/** The language to start in: the one you picked before, else Thai for a browser set to Thai. */
export function defaultLang(languages: readonly string[]): Lang {
  return languages.some((l) => l.toLowerCase().startsWith('th')) ? 'th' : 'en';
}

export function loadTour(languages: readonly string[] = navigator.languages ?? [navigator.language]): TourMemory {
  try {
    const saved = JSON.parse(localStorage.getItem(KEY) ?? 'null');
    if (saved && typeof saved === 'object') return { seen: saved.seen === true, lang: LANGS.includes(saved.lang) ? saved.lang : defaultLang(languages) };
  } catch {
    // storage blocked
  }
  return { seen: false, lang: defaultLang(languages) };
}

export function saveTour(m: TourMemory) {
  try {
    localStorage.setItem(KEY, JSON.stringify(m));
  } catch {
    // storage blocked
  }
}
