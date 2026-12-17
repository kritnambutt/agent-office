// A stages run at a glance (docs/workflows.md): its stages in order with where it stands, and when
// a stage waits for the person, what it handed off with Approve and Send back. The project window
// in the office and the harness's project strip both show it.

import { stagesOf } from '../../shared/project';
import type { ProjectRun } from '../../shared/protocol';
import type { Net } from '../net';
import { h } from './dom';
import './stages.css';

/** Where a stage stands: done, now (working, or waiting on the person), failed (sent back) or next. */
export function stageStates(run: ProjectRun) {
  const stages = stagesOf(run.roles);
  const current = stages.findIndex((s) => s.roles.some((i) => !run.roles[i].report));
  return stages.map((s, j) => {
    const roles = s.roles.map((i) => run.roles[i]);
    const waiting = run.waiting === s.name;
    const state = waiting ? 'waiting' : roles.every((r) => r.report) ? (roles.some((r) => r.verdict === 'fail') ? 'failed' : 'done') : j === current && run.status === 'running' && !run.waiting ? 'now' : 'next';
    const asks = roles.some((r) => r.ask && !r.report && r.worker);
    return { ...s, state, asks, round: Math.max(0, ...roles.map((r) => r.round ?? 0)) };
  });
}

/** The stages as a row of steps: done ones ticked, the current one lit. */
export function stagesTrack(run: ProjectRun): HTMLElement {
  return h('ol.st-track', { 'aria-label': 'Stages' }, ...stageStates(run).map((s, j) => h('li', {
    class: s.state,
    title: s.state === 'waiting' ? 'Waiting for you to approve it' : s.asks ? 'Has questions for you in its session' : '',
  }, h('span.st-n', {}, s.state === 'done' ? '✓' : String(j + 1)), h('span.st-name', {}, s.name + (s.round ? ` · round ${s.round + 1}` : '')),
  s.check ? h('small', {}, 'check') : '')));
}

/** What the stage waiting on the person handed off, with Approve and Send back with notes; null when none waits. */
export function approvalBox(net: Net, floor: string, run: ProjectRun): HTMLElement | null {
  const name = run.waiting;
  if (!name || run.status !== 'running') return null;
  const stage = stagesOf(run.roles).find((s) => s.name === name);
  if (!stage) return null;
  const notes = h('textarea.st-notes', { rows: 3, maxlength: 2000, 'aria-label': 'Notes for ' + name, placeholder: 'What should change? (only needed to send it back)' }) as HTMLTextAreaElement;
  const approve = h('button.btn.primary', { type: 'button', onclick: () => net.send({ t: 'project.approve', floor, id: run.id, stage: name }) }, 'Approve and go on');
  const back = h('button.btn', { type: 'button', onclick: () => {
    const text = notes.value.trim();
    if (!text) return notes.focus();
    net.send({ t: 'project.approve', floor, id: run.id, stage: name, notes: text });
  } }, 'Send back with notes');
  return h('section.st-approve', { 'aria-label': name + ' waits for you' },
    h('strong', {}, name + ' is ready for you'),
    ...stage.roles.map((i) => h('details', { open: true }, h('summary', {}, run.roles[i].role), h('pre', {}, run.roles[i].report ?? ''))),
    notes, h('div.st-actions', {}, back, approve));
}
