import { mulberry32 } from '../../../shared/rng';
import { hexOf, shade } from './figure-shape';

// Who a low-poly person is: skin, hair, what they wear and how they're built. A look is made from a seed
// (a worker's id), so the same worker is the same person on every screen and every visit, and no two
// desks get twins unless the seeds say so. One thing they wear is in the worker's own colour (the tie,
// the jumper, the lanyard), so the person at a desk matches their dot in the workers list.

export const HAIRS = ['short', 'side', 'quiff', 'buzz', 'bob', 'long', 'ponytail', 'bun', 'curly', 'balding', 'bald'] as const;
export const TOPS = ['shirt', 'tie', 'suit', 'sweater', 'hoodie', 'tee', 'vest'] as const;
export const BEARDS = ['none', 'full', 'goatee', 'mustache'] as const;

export type Hair = (typeof HAIRS)[number];
export type Top = (typeof TOPS)[number];
export type Beard = (typeof BEARDS)[number];

export interface Look {
  skin: number;
  hair: Hair;
  hairColor: number;
  beard: Beard;
  glasses: boolean;
  top: Top;
  /** The top's own colour (the jacket of a suit, the knit of a vest). */
  topColor: number;
  /** The shirt under a suit or a vest, and the shirt itself. */
  shirt: number;
  /** The worker's colour, on the tie, the lanyard, or the top itself. */
  accent: number;
  /** Shirt sleeves rolled to the elbow. */
  rolled: boolean;
  lanyard: boolean;
  pants: number;
  shoes: number;
  /** How tall, next to 1 (about 1.76 m). */
  height: number;
  /** How broad, next to 1. */
  build: number;
  /** How wide the shoulders are next to the hips, next to 1. */
  shoulders: number;
}

const SKINS = [0xf6d3b3, 0xedc19c, 0xdfa97c, 0xc68a5d, 0x9c6642, 0x6e4a30];
const HAIR_COLORS = [0x231a15, 0x231a15, 0x3b2a20, 0x5a3b25, 0x7c5133, 0xa9743f, 0xd7b06a, 0xb5522e, 0x8d8d8d, 0xd6d3cc];
const SHIRTS = [0xf3f0ea, 0xf3f0ea, 0xcfe0f0, 0xe9d9c4, 0xdde7dc, 0xf0d9de];
const JACKETS = [0x2f3a4f, 0x4a4f5c, 0x6a5a4a, 0x8a8f9a, 0x33444a, 0x5a4a6a];
const PANTS = [0x2f3440, 0x3a4a66, 0x55504a, 0x6a5a45, 0x8a8068, 0x23262e];
const SHOES = [0x2a2420, 0x4a3426, 0x1d1f25];
const SNEAKERS = 0xe9e6df;
/** What a look has when its seed has nothing to say about the worker's colour. */
const ACCENT = '#4ecdc4';

function hash(seed: string): number {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i++) h = Math.imul(h ^ seed.charCodeAt(i), 16777619);
  return h >>> 0;
}

/** The person `seed` is, wearing `accent` (a CSS colour, the worker's own) somewhere. Always the same for the same two. */
export function lookOf(seed: string, accent: string = ACCENT): Look {
  const r = mulberry32(hash(seed));
  const pick = <T>(of: readonly T[]) => of[Math.floor(r() * of.length)];
  const feminine = r() < 0.45;
  const top = pick(TOPS);
  const casual = top === 'tee' || top === 'hoodie';
  const mine = hexOf(accent);
  const hair = pick(feminine ? (['bob', 'long', 'ponytail', 'bun', 'curly', 'bob', 'long', 'short'] as const) : (['short', 'side', 'quiff', 'buzz', 'curly', 'short', 'side', 'balding', 'bald', 'quiff'] as const));
  const older = hair === 'balding' || r() < 0.12;
  return {
    skin: pick(SKINS),
    hair,
    hairColor: older ? pick([0x8d8d8d, 0xd6d3cc, 0xb9b4ac]) : pick(HAIR_COLORS),
    beard: feminine ? 'none' : pick(['none', 'none', 'none', 'full', 'goatee', 'mustache'] as const),
    glasses: r() < 0.32,
    top,
    // The top is the worker's colour where it's one plain piece; where it has a tie or a shirt showing, that's what carries it.
    topColor: top === 'suit' ? pick(JACKETS) : top === 'shirt' || top === 'tie' ? pick(SHIRTS) : top === 'vest' ? shade(mine, 0.82) : mine,
    shirt: pick(SHIRTS),
    accent: mine,
    rolled: r() < 0.4,
    lanyard: top === 'shirt' || r() < 0.3,
    pants: pick(PANTS),
    shoes: casual && r() < 0.7 ? SNEAKERS : pick(SHOES),
    height: (feminine ? 0.91 : 0.95) + r() * 0.08,
    build: (feminine ? 0.9 : 0.96) + r() * 0.16,
    shoulders: feminine ? 0.9 + r() * 0.06 : 0.98 + r() * 0.1,
  };
}
