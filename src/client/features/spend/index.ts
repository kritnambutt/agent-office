/**
 * The 💰 panel: tokens and cost per route, and what squeeze and the office's code tools saved the
 * workers (internal/savings, through /api/spend). It's in the ☰ menu; the replay page's 💰 tab has
 * the full spend.
 */
import type { Ctx } from '../../core/context';
import type { HudAction } from '../../ui/menu';
import { openSpendPanel } from './ui';

export function installSpend(_ctx: Ctx) {
  const icon = '💰';
  const title = 'Tokens and savings';
  const detail = 'What the workers spent per route, and the tokens squeeze and the code tools saved them';
  const menu: HudAction = { id: 'spend', icon, label: title, section: 'Open', title: () => detail, run: openSpendPanel };
  return { menu };
}
