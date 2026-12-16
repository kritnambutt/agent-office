// One frame of a replay's GIF: the worker at one event, drawn on a canvas in a few flat colors
// (PALETTE), so the GIF's fixed palette holds them and their text's soft edges.

import { argsLine, describe, short, type Doing, type Moment, type ReplayEvent, type Timeline } from './timeline';

export const FRAME_WIDTH = 720;
export const FRAME_HEIGHT = 405;

const INK = 0x2b2d42;
const PAPER = 0xfffaf3;
const PAPER2 = 0xfff1de;
const MUTED = 0x7a6f65;
const WHITE = 0xffffff;
const HIGHLIGHT = 0xffe8a3;
const DOING_COLOR: Record<Doing, number> = { new: 0xe9e2d8, working: 0x06d6a0, waiting: 0xef476f, idle: 0xe9e2d8, stopped: 0xb8b0a6, home: INK };
const DOING_TEXT: Record<Doing, string> = { new: 'not started', working: 'working', waiting: 'waiting on someone', idle: 'ready', stopped: 'stopped', home: 'sent home' };

/** steps colors from a to b, both ends included. */
function ramp(a: number, b: number, steps: number): number[] {
  return Array.from({ length: steps }, (_, i) => {
    const t = i / (steps - 1);
    const mix = (s: number) => Math.round(((a >> s) & 255) * (1 - t) + ((b >> s) & 255) * t);
    return (mix(16) << 16) | (mix(8) << 8) | mix(0);
  });
}

/** Every color a frame is drawn in, and the blends its text's edges make with what's under them. */
export const PALETTE: number[] = [
  ...new Set([
    ...ramp(INK, PAPER, 24),
    ...ramp(INK, WHITE, 12),
    ...ramp(INK, PAPER2, 8),
    ...ramp(INK, HIGHLIGHT, 8),
    ...ramp(MUTED, PAPER, 8),
    ...ramp(MUTED, WHITE, 6),
    ...ramp(MUTED, HIGHLIGHT, 4),
    ...ramp(0x06d6a0, WHITE, 8),
    ...ramp(0x06d6a0, INK, 4),
    ...ramp(0xef476f, WHITE, 8),
    ...ramp(0xc9184a, WHITE, 6),
    ...ramp(0xef476f, INK, 4),
    ...ramp(0xe9e2d8, INK, 6),
    ...ramp(0xb8b0a6, INK, 4),
    ...ramp(0xff8a5b, WHITE, 6),
    ...ramp(0x5bc0eb, WHITE, 4),
    ...ramp(HIGHLIGHT, PAPER, 3),
    PAPER2, 0xe9e2d8, 0xb8b0a6, 0xc9184a,
  ]),
].slice(0, 256);

const css = (c: number) => `#${c.toString(16).padStart(6, '0')}`;
const FONT = 'system-ui, -apple-system, "Segoe UI", sans-serif';

/** Text cut to fit width, with … */
function fit(ctx: CanvasRenderingContext2D, text: string, width: number): string {
  if (ctx.measureText(text).width <= width) return text;
  let lo = 0;
  let hi = text.length;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (ctx.measureText(`${text.slice(0, mid)}…`).width <= width) lo = mid;
    else hi = mid - 1;
  }
  return `${text.slice(0, lo)}…`;
}

/** text in at most lines lines of width, the last cut with … */
function wrap(ctx: CanvasRenderingContext2D, text: string, width: number, lines: number): string[] {
  const out: string[] = [];
  let line = '';
  const words = text.replace(/\s+/g, ' ').trim().split(' ');
  for (let i = 0; i < words.length; i++) {
    const next = line ? `${line} ${words[i]}` : words[i];
    if (ctx.measureText(next).width <= width || !line) {
      line = next;
      continue;
    }
    if (out.length === lines - 1) {
      out.push(fit(ctx, `${line} ${words.slice(i).join(' ')}`, width));
      return out;
    }
    out.push(line);
    line = words[i];
  }
  if (line) out.push(fit(ctx, line, width));
  return out;
}

function since(at: number, now: number): string {
  const s = Math.max(0, Math.round((now - at) / 1000));
  return s < 60 ? `${s}s` : s < 3600 ? `${Math.floor(s / 60)}m ${s % 60}s` : `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}

/** Draws the worker as it was at event index of timeline. */
export function drawFrame(ctx: CanvasRenderingContext2D, timeline: Timeline, index: number, spans: ReturnType<Timeline['spans']>): void {
  const W = FRAME_WIDTH;
  const H = FRAME_HEIGHT;
  const m: Moment = timeline.at(index);
  const e: ReplayEvent | undefined = timeline.events[index];
  ctx.textBaseline = 'alphabetic';
  ctx.fillStyle = css(PAPER);
  ctx.fillRect(0, 0, W, H);

  // The bar: who, and when.
  ctx.fillStyle = css(PAPER2);
  ctx.fillRect(0, 0, W, 44);
  ctx.fillStyle = css(INK);
  ctx.fillRect(0, 44, W, 3);
  ctx.font = `800 18px ${FONT}`;
  ctx.fillText(fit(ctx, m.name || e?.worker || 'Worker', 300), 16, 29);
  const nameW = Math.min(300, ctx.measureText(m.name || e?.worker || 'Worker').width);
  ctx.font = `600 14px ${FONT}`;
  ctx.fillStyle = css(MUTED);
  ctx.fillText(m.provider ? `· ${m.provider}` : '', 24 + nameW, 29);
  const when = e ? new Date(e.at).toLocaleString() : '';
  ctx.fillText(when, W - 16 - ctx.measureText(when).width, 29);

  // What it's doing, and for how long.
  ctx.font = `800 15px ${FONT}`;
  const label = DOING_TEXT[m.doing];
  const pillW = ctx.measureText(label).width + 24;
  ctx.fillStyle = css(DOING_COLOR[m.doing]);
  ctx.beginPath();
  ctx.roundRect(16, 60, pillW, 28, 14);
  ctx.fill();
  ctx.fillStyle = css(m.doing === 'working' || m.doing === 'waiting' || m.doing === 'home' ? WHITE : INK);
  ctx.fillText(label, 28, 79);
  ctx.fillStyle = css(MUTED);
  ctx.font = `600 14px ${FONT}`;
  if (m.since) ctx.fillText(`for ${since(m.since, m.at)}`, 26 + pillW, 79);

  // Left: the prompt, what it's asking, its tools and subagents, the last problem.
  const colW = 330;
  let y = 112;
  const head = (text: string) => {
    ctx.font = `800 11px ${FONT}`;
    ctx.fillStyle = css(MUTED);
    ctx.fillText(text.toUpperCase(), 16, y);
    y += 18;
  };
  const body = (text: string, lines: number, color = INK) => {
    ctx.font = `600 14px ${FONT}`;
    ctx.fillStyle = css(color);
    for (const l of wrap(ctx, text, colW, lines)) {
      ctx.fillText(l, 16, y);
      y += 18;
    }
    y += 8;
  };
  if (m.prompt) {
    head(m.promptBy ? `Prompt, from ${m.promptBy}` : 'Prompt');
    body(m.prompt, 3);
  }
  if (m.asking) {
    head('Asking');
    body(m.asking, 2, 0xc9184a);
  }
  if (m.tools.length) {
    head(`Tools running (${m.tools.length})`);
    for (const t of m.tools.slice(0, 3)) body(`${t.agent ? '[sub] ' : ''}${t.tool} ${argsLine(t.args, 60)}`, 1);
  }
  if (m.subagents.length && y < 300) {
    head('Subagents');
    body(m.subagents.map((s) => s.type || 'subagent').join(', '), 1);
  }
  if (m.problem && y < 300) {
    head('Last problem');
    body(m.problem, 2, 0xc9184a);
  }

  // Right: the events up to this one, the last of them marked.
  const x0 = 370;
  ctx.fillStyle = css(WHITE);
  ctx.strokeStyle = css(INK);
  ctx.lineWidth = 3;
  ctx.beginPath();
  ctx.roundRect(x0, 60, W - x0 - 16, 262, 12);
  ctx.fill();
  ctx.stroke();
  const rows = 9;
  const first = Math.max(0, index - rows + 1);
  ctx.font = `600 13px ${FONT}`;
  for (let i = first, r = 0; i <= index && r < rows; i++, r++) {
    const ev = timeline.events[i];
    const ry = 66 + r * 28;
    if (i === index) {
      ctx.fillStyle = css(HIGHLIGHT);
      ctx.fillRect(x0 + 3, ry, W - x0 - 22, 28);
    }
    ctx.fillStyle = css(i === index ? INK : MUTED);
    ctx.fillText(new Date(ev.at).toLocaleTimeString(), x0 + 10, ry + 19);
    ctx.fillStyle = css(ev.ok === false || ev.kind === 'turn.fail' || ev.kind === 'error' ? 0xc9184a : INK);
    ctx.fillText(fit(ctx, describe(ev), W - x0 - 120), x0 + 96, ry + 19);
  }

  // The strip along the whole log, where this event is on it, and the totals so far.
  const sx = 16;
  const sw = W - 32;
  const sy = 338;
  const n = Math.max(1, timeline.length - 1);
  for (const s of spans) {
    ctx.fillStyle = css(DOING_COLOR[s.doing]);
    ctx.fillRect(sx + (s.from / n) * sw, sy, Math.max(1, ((s.to - s.from) / n) * sw), 12);
  }
  ctx.strokeStyle = css(INK);
  ctx.lineWidth = 2;
  ctx.strokeRect(sx, sy, sw, 12);
  const mx = sx + (Math.max(0, index) / n) * sw;
  ctx.fillStyle = css(0xff8a5b);
  ctx.beginPath();
  ctx.moveTo(mx - 7, sy - 8);
  ctx.lineTo(mx + 7, sy - 8);
  ctx.lineTo(mx, sy + 2);
  ctx.closePath();
  ctx.fill();

  const sp = m.spent;
  const cost = sp.costKnown ? `$${sp.cost.toFixed(2)}` : sp.cost ? `≥ $${sp.cost.toFixed(2)}` : 'cost not known';
  ctx.font = `700 13px ${FONT}`;
  ctx.fillStyle = css(INK);
  ctx.fillText(`Turns ${m.turns} · Tool calls ${m.toolCalls} · Failed ${m.failedTools} · Tokens ${short(sp.input + sp.output + sp.cacheRead + sp.cacheWrite)} · ${cost}`, 16, 378);
  ctx.fillStyle = css(MUTED);
  ctx.font = `600 12px ${FONT}`;
  const mark = `Agent Office replay · event ${index + 1} of ${timeline.length}`;
  ctx.fillText(mark, W - 16 - ctx.measureText(mark).width, 398);
}
