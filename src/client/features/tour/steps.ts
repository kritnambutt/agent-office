// The guided tour's steps, in the order it shows them: what each is about is in its words (copy.ts,
// copy-th.ts), and what it points at is here. Pure: no DOM and no three.js, so the tests read it.

/** A step, by what it's about. Its words are looked up by it (see TourCopy). */
export type StepId = 'welcome' | 'move' | 'floors' | 'hire' | 'talk' | 'watch' | 'overview' | 'needsyou' | 'swarm' | 'review' | 'boards' | 'menu' | 'start';

/** Something on the screen a step puts its spotlight on: the project in the corner, the 🤖 Workers button, the ☰ menu. */
export type HudTarget = 'project' | 'workers' | 'menu';

/**
 * Somewhere in the building a step takes the camera to: a free desk, a desk with a worker at it (a
 * free one when there are none yet), the meeting table, the pull requests board.
 */
export type WorldTarget = 'desk' | 'worker' | 'meeting' | 'pulls';

export interface Step {
  id: StepId;
  icon: string;
  hud?: HudTarget;
  world?: WorldTarget;
  /** How far back and how high the camera looks at its `world` from (see shotFor), where the usual would see it badly. */
  shot?: { back?: number; up?: number };
  /** Only shown in an office that has this (see stepsFor). */
  needs?: 'overview';
}

export const STEPS: readonly Step[] = [
  { id: 'welcome', icon: '👋' },
  { id: 'move', icon: '🕹️' },
  { id: 'floors', icon: '🏢', hud: 'project' },
  { id: 'hire', icon: '🪑', world: 'desk' },
  { id: 'talk', icon: '💻', world: 'worker' },
  { id: 'watch', icon: '👀', hud: 'workers' },
  { id: 'overview', icon: '🏙️', needs: 'overview' },
  { id: 'needsyou', icon: '🙋' },
  // Under the loft: from the usual height the camera would look at the boss's floor instead.
  { id: 'swarm', icon: '🐝', world: 'meeting', shot: { back: 8, up: 1.4 } },
  { id: 'review', icon: '✅', world: 'worker' },
  { id: 'boards', icon: '📌', world: 'pulls', shot: { back: 8.5, up: 1.2 } },
  { id: 'menu', icon: '☰', hud: 'menu' },
  { id: 'start', icon: '🚀' },
];

/** The steps for this office: without the ones about what it doesn't have. */
export function stepsFor(has: { overview: boolean }): Step[] {
  return STEPS.filter((s) => !s.needs || has[s.needs]);
}

/** What a step says, in one language. `**bold**` is the only markup, in `body` and in what a key does. */
export interface StepCopy {
  title: string;
  body?: readonly string[];
  /** A key, a button or a name, and what happens when you press it. */
  keys?: readonly (readonly [string, string])[];
  /** A last line, under the keys. */
  foot?: string;
  /** The label on the pin over what the camera went to: by target, since a step's can fall back on another (see WorldTarget). */
  pin?: Partial<Record<WorldTarget, string>>;
}

/** Every word of the tour in one language. */
export interface TourCopy {
  ui: {
    name: string;
    back: string;
    next: string;
    /** The last step's button. */
    done: string;
    skip: string;
    /** "3 of 12". */
    count(i: number, n: number): string;
    /** Said once the tour closes, the first time. */
    replay: string;
    /** What teammates see under your name tag while it's open (see Modal.doing). */
    doing: string;
  };
  steps: Record<StepId, StepCopy>;
}

export const LANGS = ['en', 'th'] as const;
export type Lang = (typeof LANGS)[number];
export const LANG_NAMES: Record<Lang, string> = { en: 'EN', th: 'ไทย' };
