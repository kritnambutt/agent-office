// The people lab, for checking the low-poly people by eye (Vite dev only, it isn't built:
// http://localhost:5173/lab/people.html). Each one is a Worker wearing its Figure, as in the office, so
// what it shows is what the office shows. Query params:
//   n=<count>          how many people (default 8), each from its own seed
//   seed=<text>        the start of their seeds (default "w"): another gives other people
//   at=desk|floor      sat at desks built by the office's own buildDesk (default), or on their feet in a row
//   status=<status>    every worker's status (default working); "mix" gives each its own
//   action=<action>    what a working one is acting out (read, edit, test, web, failing); "mix" gives each its own
//   walk=1             on their feet and walking (on the spot)
//   size=<k>           how big each is next to life size (a subagent is 0.72)
//   t=<seconds>        steps everything at 60 fps up to t, then draws one frame (default 3)
//   view, height, dist, look   where the camera is: radians round the middle (0 looks from +z), metres up,
//                      metres back, and how high it looks
// Once it has drawn, window.__ready holds each person's look, triangles and how tall they are.

import * as THREE from 'three';
import { DESKS } from '../../shared/layout';
import type { WorkerAction, WorkerStatus } from '../../shared/protocol';
import { Laptop } from '../features/workers/laptop';
import { Worker, figureOf } from '../world/character';
import { preloadModels } from '../world/models';
import { buildDesk } from '../world/office';
import { toon } from '../world/toon';
import { ready, stage } from './stage';

const q = new URLSearchParams(location.search);
const num = (name: string, or: number) => (q.has(name) ? Number(q.get(name)) : or);
const s = stage(document.getElementById('c') as HTMLCanvasElement);
await preloadModels();

const COLORS = ['#ff6b6b', '#4ecdc4', '#9b5de5', '#ffd166', '#f15bb5', '#00bbf9', '#06d6a0', '#fb8500'];
const STATUSES: WorkerStatus[] = ['working', 'needs_input', 'done', 'idle', 'exited', 'working'];
const ACTIONS: (WorkerAction | undefined)[] = [undefined, 'read', 'test', 'web', 'failing', 'edit'];
const n = num('n', 8);
const desks = q.get('at') !== 'floor' && q.get('walk') !== '1';
const gap = desks ? 2.5 : 0.8;
const workers: Worker[] = [];
const facts: Record<string, unknown> = {};
for (let i = 0; i < n; i++) {
  const seed = `${q.get('seed') ?? 'w'}${i}`;
  const worker = new Worker(seed, COLORS[i % COLORS.length]);
  const x = (i - (n - 1) / 2) * gap;
  if (desks) {
    const desk = buildDesk({ ...DESKS[i % DESKS.length], x, z: 0, rotY: 0 }, i, toon('#e8a87c'));
    desk.seatAnchor.add(worker.root);
    desk.laptopAnchor.add(new Laptop().root);
    desk.vacancy.visible = false;
    s.scene.add(desk.group);
  } else {
    worker.root.position.x = x;
    s.scene.add(worker.root);
  }
  const status = q.get('status') ?? 'working';
  worker.setStatus(status === 'mix' ? STATUSES[i % STATUSES.length] : (status as WorkerStatus), false);
  worker.walking = q.get('walk') === '1';
  const figure = figureOf(worker, seed);
  figure.standing = !desks;
  figure.size = num('size', 1);
  const action = q.get('action');
  figure.action = action === 'mix' ? ACTIONS[i % ACTIONS.length] : ((action ?? undefined) as WorkerAction | undefined);
  workers.push(worker);
  const { look, triangles } = figure.body;
  facts[seed] = { triangles, hair: look.hair, top: look.top, tall: Number((figure.body.root.scale.y * 1.79).toFixed(2)) };
}

const until = num('t', 3);
for (let t = 0; t < until; t += 1 / 60) {
  for (const w of workers) {
    w.update(1 / 60, t);
    figureOf(w, '').update(1 / 60, t);
  }
}
const view = num('view', 0.5);
const dist = num('dist', desks ? 11 : 7);
s.camera.position.set(Math.sin(view) * dist, num('height', 1.9), Math.cos(view) * dist + (desks ? 0.5 : 0));
s.camera.lookAt(0, num('look', 0.95), desks ? 0.5 : 0);
s.render();
ready(facts);
