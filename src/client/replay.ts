// The replay page (/replay): what one worker did, event by event, off its floor's event log (the Go
// office's internal/events). Pick a floor and a worker, then scrub back through its log, step it, or
// play it back; with "Follow live" on, new events come in as the worker works. What the worker was
// doing at each event (its prompt, the tools it had running, its subagents, what it had spent) is
// folded from the log by replay/timeline.ts. A stretch of it (or all of it) saves as a GIF of at most
// 200 frames, drawn and encoded here in the browser (replay/frame.ts, replay/gif.ts). Playing the
// worker's moves back in the 3D office comes with the office's own part of the port (step 17).
// Its 💰 tab (?view=spend) is what the workers spent, per worker and model (replay/spend-view.ts),
// and its 🐝 tab (?view=swarms) the swarms Antigravity runs on this machine (replay/swarms-view.ts).

import { $, clip, h, timeAgo, toast } from './ui/dom';
import { argsLine, describe, short, Timeline, type Doing, type Moment, type ReplayEvent } from './replay/timeline';
import { changed, crop, encodeGif, frameDelay, pickFrames, Quantizer, type GifFrame } from './replay/gif';
import { drawFrame, FRAME_HEIGHT, FRAME_WIDTH, PALETTE } from './replay/frame';
import { showSpend } from './replay/spend-view';
import { showSwarms } from './replay/swarms-view';

interface ReplayWorker {
  id: string;
  name: string;
  provider?: string;
  live: boolean;
  since?: number;
  last: number;
}
interface ReplayFloor {
  id: string;
  name: string;
  workers: ReplayWorker[];
}

/** The most events the page loads of one log. */
const MAX_EVENTS = 50_000;
/** How many events the list shows around the one you're at. */
const AROUND = 120;
/** The longest and shortest wait between two events played back (ms). */
const LONGEST = 1500;
const SHORTEST = 40;

const DOING: Record<Doing, string> = { new: 'not started', working: 'working', waiting: 'waiting on someone', idle: 'ready', stopped: 'stopped', home: 'sent home' };
const ICON: Partial<Record<ReplayEvent['kind'], string>> = {
  hire: '🧑‍💼', ask: '💬', prompt: '💬', resume: '🔁', exit: '⏹', home: '🏠', usage: '🪙', guard: '🛡',
  'session.start': '🚪', 'session.end': '🚪', 'tool.start': '🔧', 'tool.end': '✔', permission: '✋', notify: '🔔',
  'subagent.start': '👥', 'subagent.stop': '👥', 'turn.end': '🏁', 'turn.fail': '❌', interrupt: '⛔', compact: '🗜',
  'step.start': '🧠', 'step.end': '🧠', status: 'ℹ', error: '❗',
};

const params = new URLSearchParams(location.search);
let floors: ReplayFloor[] = [];
let floorId = params.get('floor') ?? '';
let workerId = params.get('worker') ?? '';
let timeline = new Timeline();
let index = -1;
let playing: ReturnType<typeof setTimeout> | null = null;
let stream: EventSource | null = null;
/** The stretch a GIF is made of (event indices), -1 for the log's start or end. */
let markIn = -1;
let markOut = -1;
let makingGif = false;
/** Bumped on every pick, so a load still running for the last one drops what it gets. */
let loading = 0;

const floorSel = $('floor') as HTMLSelectElement;
const workerSel = $('worker') as HTMLSelectElement;
const scrub = $('scrub') as HTMLInputElement;
const live = $('live') as HTMLInputElement;
const speed = $('speed') as HTMLSelectElement;

function note(text: string): void {
  $('note').textContent = text;
  $('note').classList.toggle('hidden', !text);
}

async function getJSON<T>(url: string): Promise<{ status: number; body?: T }> {
  const res = await fetch(url, { credentials: 'same-origin' });
  if (res.status === 401) {
    location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
    return { status: 401 };
  }
  return { status: res.status, body: res.ok ? ((await res.json()) as T) : undefined };
}

async function loadFloors(): Promise<void> {
  const { status, body } = await getJSON<{ floors: ReplayFloor[] }>('/api/replay');
  if (status === 404) {
    note('Replay reads the event log the Go office keeps of every worker. This office keeps none: start it with the Go build (make build-go).');
    return;
  }
  if (!body) {
    note(`Couldn't load the workers (${status}).`);
    return;
  }
  floors = body.floors;
  if (!floors.some((f) => f.id === floorId)) floorId = floors.find((f) => f.workers.length)?.id ?? floors[0]?.id ?? '';
  floorSel.replaceChildren(...floors.map((f) => h('option', { value: f.id, selected: f.id === floorId }, `${f.name} (${f.workers.length})`)));
  fillWorkers();
}

function fillWorkers(): void {
  const floor = floors.find((f) => f.id === floorId);
  const workers = floor?.workers ?? [];
  if (!workers.some((w) => w.id === workerId)) workerId = workers[0]?.id ?? '';
  workerSel.replaceChildren(
    ...workers.map((w) => h('option', { value: w.id, selected: w.id === workerId }, `${w.live ? '🟢' : '⚪'} ${w.name} · ${timeAgo(w.last)}`)),
  );
  workerSel.disabled = !workers.length;
  if (!workers.length) {
    note(floor ? `Nobody on ${floor.name} has done anything yet.` : 'There are no floors open.');
    $('player').classList.add('hidden');
    return;
  }
  void openWorker();
}

/** Loads the picked worker's whole log, a page at a time, then follows it if asked to. */
async function openWorker(): Promise<void> {
  const mine = ++loading;
  pause();
  stream?.close();
  stream = null;
  timeline = new Timeline();
  index = -1;
  markIn = markOut = -1;
  history.replaceState(null, '', `/replay?floor=${encodeURIComponent(floorId)}&worker=${encodeURIComponent(workerId)}`);
  note('Loading…');
  const base = `/api/replay/${encodeURIComponent(floorId)}/${encodeURIComponent(workerId)}`;
  for (;;) {
    const { body } = await getJSON<{ events: ReplayEvent[]; more: boolean }>(`${base}?after=${timeline.lastSeq}&limit=5000`);
    if (mine !== loading) return;
    if (!body) {
      note("Couldn't load that worker's log.");
      return;
    }
    timeline.add(body.events);
    if (!body.more) break;
    if (timeline.length >= MAX_EVENTS) {
      toast(`Showing the first ${MAX_EVENTS.toLocaleString()} events of a long log`, 'warn');
      break;
    }
  }
  note('');
  $('player').classList.remove('hidden');
  index = timeline.length - 1;
  render();
  follow();
}

/** Opens the stream of new events when "Follow live" is on and the worker is still at work. */
function follow(): void {
  stream?.close();
  stream = null;
  const worker = floors.find((f) => f.id === floorId)?.workers.find((w) => w.id === workerId);
  if (!live.checked || !worker?.live || timeline.length >= MAX_EVENTS) return;
  const url = `/api/replay/${encodeURIComponent(floorId)}/${encodeURIComponent(workerId)}/stream?after=${timeline.lastSeq}`;
  const mine = loading;
  stream = new EventSource(url);
  stream.onmessage = (msg) => {
    if (mine !== loading) return;
    const atEnd = index === timeline.length - 1;
    if (!timeline.add([JSON.parse(msg.data) as ReplayEvent])) return;
    // At the end, it stays at the end; scrubbed back, it stays where it was.
    if (atEnd && !playing) index = timeline.length - 1;
    render();
  };
}

function go(i: number): void {
  index = Math.max(0, Math.min(i, timeline.length - 1));
  render();
}

function play(): void {
  if (playing) return pause();
  if (index >= timeline.length - 1) index = -1;
  $('play').textContent = '⏸ Pause';
  const tick = () => {
    if (index >= timeline.length - 1) return pause();
    const cur = timeline.events[index];
    const next = timeline.events[index + 1];
    const gap = cur ? (next.at - cur.at) / Number(speed.value) : 0;
    playing = setTimeout(() => {
      go(index + 1);
      tick();
    }, Math.max(SHORTEST, Math.min(LONGEST, gap)));
  };
  playing = setTimeout(tick, 0);
}

function pause(): void {
  if (playing) clearTimeout(playing);
  playing = null;
  $('play').textContent = '▶ Play';
}

function render(): void {
  const n = timeline.length;
  scrub.max = String(Math.max(0, n - 1));
  scrub.value = String(Math.max(0, index));
  const m = timeline.at(index);
  const e = timeline.events[index];
  $('where').textContent = e ? `${index + 1} of ${n} · ${new Date(e.at).toLocaleString()}` : 'No events';
  renderWho(m);
  renderStrip();
  renderMarks();
  renderMoment(m);
  renderEvents();
}

function renderWho(m: Moment): void {
  const w = floors.find((f) => f.id === floorId)?.workers.find((x) => x.id === workerId);
  const first = timeline.events[0];
  $('who').replaceChildren(
    `${m.name || w?.name || workerId}`,
    h('span.muted', {}, ` · ${m.provider || w?.provider || 'unknown CLI'}${first ? ` · hired ${new Date(first.at).toLocaleString()}` : ''} · ${w?.live ? 'at work' : 'gone home'}`),
  );
}

let stripFor = -1;
function renderStrip(): void {
  // The strip only changes when the log grows.
  if (stripFor === timeline.length) return;
  stripFor = timeline.length;
  const n = Math.max(1, timeline.length);
  $('strip').replaceChildren(
    ...timeline.spans().map((s) => h('span', { class: `d-${s.doing}`, style: `flex: ${Math.max(1, s.to - s.from)} 0 0`, title: `${DOING[s.doing]} (events ${s.from + 1}–${s.to + 1} of ${n})` })),
  );
}

function since(at: number, now: number): string {
  const s = Math.max(0, Math.round((now - at) / 1000));
  return s < 60 ? `${s}s` : s < 3600 ? `${Math.floor(s / 60)}m ${s % 60}s` : `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}

function renderMoment(m: Moment): void {
  const parts: (Node | string)[] = [
    h('h3', {}, 'Doing'),
    h('p', {}, h('span', { class: `rp-doing d-${m.doing}` }, DOING[m.doing]), m.since ? ` for ${since(m.since, m.at)}` : ''),
  ];
  if (m.prompt) parts.push(h('h3', {}, m.promptBy ? `Prompt, from ${m.promptBy}` : 'Prompt'), h('p', {}, clip(m.prompt, 600)));
  if (m.asking) parts.push(h('h3', {}, 'Asking'), h('p', {}, m.asking));
  if (m.tools.length) {
    parts.push(h('h3', {}, `Tools running (${m.tools.length})`), h('ul', {}, ...m.tools.map((t) => h('li', {}, `${t.agent ? '[sub] ' : ''}${t.tool} ${argsLine(t.args, 80)} · ${since(t.since, m.at)}`))));
  }
  if (m.subagents.length) parts.push(h('h3', {}, 'Subagents'), h('ul', {}, ...m.subagents.map((s) => h('li', {}, `${s.type || 'subagent'} · ${since(s.since, m.at)}`))));
  if (m.problem) parts.push(h('h3', {}, 'Last problem'), h('p.rp-problem', {}, clip(m.problem, 300)));
  const sp = m.spent;
  parts.push(
    h('h3', {}, 'So far'),
    h('div.rp-nums', {},
      h('span', {}, `Turns: ${m.turns}`),
      h('span', {}, `Tool calls: ${m.toolCalls}`),
      h('span', {}, `Failed: ${m.failedTools}`),
      h('span', {}, `Model calls: ${m.steps}`),
      h('span', {}, `Input: ${short(sp.input)}`),
      h('span', {}, `Output: ${short(sp.output)}`),
      h('span', {}, `Cache read: ${short(sp.cacheRead)}`),
      h('span', {}, `Cache write: ${short(sp.cacheWrite)}`),
      h('span', {}, `Cost: ${sp.costKnown ? `$${sp.cost.toFixed(2)}` : sp.cost ? `≥ $${sp.cost.toFixed(2)}` : 'not known'}`),
      h('span', {}, `Guard: ${m.guard.allow}✓ ${m.guard.ask}? ${m.guard.deny}✗`),
    ),
  );
  if (m.models.length) parts.push(h('h3', {}, 'Models'), h('p', {}, m.models.join(', ')));
  $('moment').replaceChildren(...parts);
}

function renderEvents(): void {
  const n = timeline.length;
  const from = Math.max(0, index - AROUND / 2);
  const to = Math.min(n, from + AROUND);
  const rows: HTMLElement[] = [];
  if (from > 0) rows.push(h('li.more', {}, `${from} earlier`));
  for (let i = from; i < to; i++) {
    const e = timeline.events[i];
    const cls = i === index ? 'now' : i > index ? 'later' : '';
    rows.push(
      h('li', { class: cls, 'data-i': String(i), title: `#${e.seq} ${e.kind}${e.raw ? ` (${e.raw})` : ''}` },
        h('time', {}, new Date(e.at).toLocaleTimeString()),
        h('span', {}, e.ok === false ? '❌' : (ICON[e.kind] ?? '·')),
        h('span.txt', {}, clip(describe(e), 300)),
      ),
    );
  }
  if (to < n) rows.push(h('li.more', {}, `${n - to} later`));
  $('events').replaceChildren(...rows);
  $('events').querySelector('li.now')?.scrollIntoView({ block: 'nearest' });
}

function renderMarks(): void {
  const n = timeline.length;
  const from = markIn >= 0 ? markIn : 0;
  const to = markOut >= 0 ? markOut : n - 1;
  $('marks').textContent = markIn >= 0 || markOut >= 0 ? `GIF: events ${from + 1}–${to + 1}` : '';
}

const nextFrame = () => new Promise<void>((done) => requestAnimationFrame(() => done()));

/** Saves the marked stretch (else the whole log) as a GIF: at most 200 frames, made here in the browser. */
async function saveGif(): Promise<void> {
  if (makingGif || !timeline.length) return;
  const from = markIn >= 0 ? markIn : 0;
  const to = markOut >= 0 ? markOut : timeline.length - 1;
  if (to < from) {
    toast('The GIF has to end after it starts: mark "From here" before "To here"', 'warn');
    return;
  }
  makingGif = true;
  pause();
  const button = $('gif') as HTMLButtonElement;
  button.disabled = true;
  try {
    const canvas = h('canvas', { width: String(FRAME_WIDTH), height: String(FRAME_HEIGHT) });
    const ctx = canvas.getContext('2d', { willReadFrequently: true })!;
    const quantizer = new Quantizer(PALETTE);
    const spans = timeline.spans();
    const picks = pickFrames(from, to);
    const frames: GifFrame[] = [];
    let prev: Uint8Array | null = null;
    for (let k = 0; k < picks.length; k++) {
      const i = picks[k];
      drawFrame(ctx, timeline, i, spans);
      const all = quantizer.map(ctx.getImageData(0, 0, FRAME_WIDTH, FRAME_HEIGHT).data);
      const next = picks[k + 1];
      const delayMs = next === undefined ? 2500 : frameDelay(timeline.events[next].at - timeline.events[i].at, Number(speed.value));
      const rect = changed(prev, all, FRAME_WIDTH, FRAME_HEIGHT);
      prev = all;
      // Nothing changed: the last frame shows for longer instead.
      if (!rect && frames.length) frames[frames.length - 1].delayMs += delayMs;
      else frames.push({ ...(rect ?? { left: 0, top: 0, width: FRAME_WIDTH, height: FRAME_HEIGHT }), indices: crop(all, FRAME_WIDTH, rect ?? { left: 0, top: 0, width: FRAME_WIDTH, height: FRAME_HEIGHT }), delayMs });
      if (k % 8 === 0) {
        button.textContent = `🎞 ${Math.round((100 * k) / picks.length)}%`;
        await nextFrame();
      }
    }
    const gif = encodeGif(FRAME_WIDTH, FRAME_HEIGHT, PALETTE, frames);
    const url = URL.createObjectURL(new Blob([gif.buffer as ArrayBuffer], { type: 'image/gif' }));
    const name = (timeline.at(0).name || workerId).replace(/[^\w.-]+/g, '-');
    const a = h('a', { href: url, download: `replay-${name}-${from + 1}-${to + 1}.gif` });
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
    toast(`Saved a GIF of ${picks.length} frames (${Math.round(gif.length / 1024)} KB)`);
  } catch (err) {
    toast(`Couldn't make the GIF: ${(err as Error).message}`, 'error');
  } finally {
    makingGif = false;
    button.disabled = false;
    button.textContent = '🎞 GIF';
  }
}

floorSel.addEventListener('change', () => {
  floorId = floorSel.value;
  workerId = '';
  fillWorkers();
});
workerSel.addEventListener('change', () => {
  workerId = workerSel.value;
  void openWorker();
});
scrub.addEventListener('input', () => {
  pause();
  go(Number(scrub.value));
});
live.addEventListener('change', follow);
$('events').addEventListener('click', (ev) => {
  const li = (ev.target as HTMLElement).closest('li[data-i]');
  if (!li) return;
  pause();
  go(Number(li.getAttribute('data-i')));
});
$('play').addEventListener('click', play);
$('mark-in').addEventListener('click', () => {
  markIn = markIn === index ? -1 : index;
  renderMarks();
});
$('mark-out').addEventListener('click', () => {
  markOut = markOut === index ? -1 : index;
  renderMarks();
});
$('gif').addEventListener('click', () => void saveGif());
$('first').addEventListener('click', () => (pause(), go(0)));
$('prev').addEventListener('click', () => (pause(), go(index - 1)));
$('next').addEventListener('click', () => (pause(), go(index + 1)));
$('last').addEventListener('click', () => (pause(), go(timeline.length - 1)));
addEventListener('keydown', (ev) => {
  const t = ev.target as HTMLElement;
  if (t.tagName === 'SELECT' || (t.tagName === 'INPUT' && (t as HTMLInputElement).type !== 'checkbox')) return;
  const keys: Record<string, () => void> = {
    ArrowLeft: () => (pause(), go(index - 1)),
    ArrowRight: () => (pause(), go(index + 1)),
    Home: () => (pause(), go(0)),
    End: () => (pause(), go(timeline.length - 1)),
    ' ': play,
    '[': () => $('mark-in').click(),
    ']': () => $('mark-out').click(),
  };
  const f = keys[ev.key];
  if (!f || !timeline.length) return;
  ev.preventDefault();
  f();
});

// ?view=spend: what the workers spent, rather than one worker's replay.
if (params.get('view') === 'spend') {
  document.body.classList.add('view-spend');
  $('tab-replay').classList.remove('on');
  $('tab-spend').classList.add('on');
  void showSpend($('spend'), (floor, worker) => {
    location.href = `/replay?floor=${encodeURIComponent(floor)}&worker=${encodeURIComponent(worker)}`;
  });
} else if (params.get('view') === 'swarms') {
  // ?view=swarms: the swarms Antigravity runs on this machine, read-only.
  document.body.classList.add('view-swarms');
  $('tab-replay').classList.remove('on');
  $('tab-swarms').classList.add('on');
  const show = (id: string | null) =>
    void showSwarms($('swarms'), id, (next) => {
      history.replaceState(null, '', `/replay?view=swarms&swarm=${encodeURIComponent(next)}`);
      show(next);
    });
  show(params.get('swarm'));
} else void loadFloors();
