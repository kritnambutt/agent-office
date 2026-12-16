import { randomBytes } from 'node:crypto';
import { SEATS, deskBuilt, nextFreeSeat } from '../../shared/layout.js';
import { PLAN_LIMIT, REPORT_LIMIT, roleStage } from '../../shared/project.js';
import type { ProjectRequest, ProjectRun } from '../../shared/protocol.js';
import { providerCommand } from '../agents.js';
import { floorDataDir } from '../floordata.js';
import { ProjectArchive } from './archive.js';
import type { Floor } from '../floor.js';
import type { Ctx } from '../office/context.js';
import { onPath } from '../workers/process.js';
import { projectBrief } from './brief.js';

// One live run per floor. Workers are ordinary desks and remain available for inspection.
const projects = new WeakMap<Floor, Project>();

export function projectFor(ctx: Ctx, floor: Floor) {
  let project = projects.get(floor);
  if (!project) projects.set(floor, project = new Project(ctx, floor));
  return project;
}

export class Project {
  run?: ProjectRun;
  private owner?: string;
  private hiring = false;

  private archive: ProjectArchive;

  constructor(private ctx: Ctx, private floor: Floor) {
    this.archive = new ProjectArchive(floorDataDir(floor.def));
    const saved = this.archive.load(floor.project.agentProviders);
    this.run = saved?.run;
    this.owner = saved?.owner;
  }

  installed() {
    const { workers, project } = this.floor;
    return project.agentProviders.filter((p) => p !== 'custom' &&
      (p === workers.defaultProvider ? workers.resolvedAgent : onPath(providerCommand(p, this.ctx.cfg.agentCmd))));
  }

  room() {
    const { workers, plan } = this.floor;
    const free = SEATS.filter((s) => deskBuilt(s, plan.wing) && !workers.deskOccupied(s.id));
    return Math.max(0, Math.min(free.length, this.ctx.machine.room()));
  }

  private publish() {
    if (!this.run) return;
    try {
      this.archive.save(this.run, this.owner);
    } catch {
      this.ctx.toastFloor(this.floor, 'Could not save project progress to disk.', 'warn');
    }
    this.ctx.toFloor(this.floor, { t: 'project.run', floor: this.floor.id, run: this.run });
  }

  start(request: ProjectRequest, by: string, owner?: string): string | undefined {
    if (this.run?.status === 'running') return 'A project is already running on this floor.';
    if (this.ctx.ledger.hiringPaused) return this.ctx.ledger.hiringPaused;
    if (this.room() < request.roles.length) return 'Not enough free desks or worker capacity for this team.';
    this.owner = owner;
    this.run = { ...request, id: randomBytes(8).toString('hex'), by, status: 'running' };
    this.publish();
    void this.advance();
  }

  manages(account?: string) {
    return account === this.owner;
  }

  stop() {
    if (!this.run || this.run.status !== 'running') return;
    this.run.status = 'stopped';
    delete this.run.error;
    this.publish();
  }

  report(worker: string, text: string): string | undefined {
    const run = this.run;
    if (!run || run.status !== 'running') return 'No active project here.';
    const i = run.roles.findIndex((r) => r.worker && r.worker.id === worker);
    if (i < 0) return 'This worker has no assignment here.';
    const step = run.roles[i];
    if (step.report) return 'Already handed off.';
    const max = roleStage(run.roles.length, i) === 'Plan' ? PLAN_LIMIT : REPORT_LIMIT;
    if (typeof text !== 'string' || !text.trim() || text.length > max || text.includes('\0')) return 'Send a handoff of 1 to ' + max + ' characters.';
    step.report = text.trim();
    const branch = this.floor.workers.get(worker)?.worktree?.branch;
    if (branch && step.worker) step.worker.branch = branch;
    if (run.roles.every((r) => r.report)) {
      run.status = 'done';
      this.ctx.toastFloor(this.floor, 'All project reports received · J to review');
    }
    this.publish();
    if (!run.error) void this.advance();
  }

  /** A plan unlocks builders together. Only their last report unlocks integration. */
  async advance() {
    const { ctx, floor, run } = this;
    if (!run || run.status !== 'running' || this.hiring) return;
    const { roles } = run;
    const next = !roles[0].report ? [roles[0]]
      : roles.slice(1, -1).every((r) => r.report) ? roles.slice(-1) : roles.slice(1, -1);
    const waiting = next.filter((r) => !r.worker);
    if (!waiting.length) return;
    this.hiring = true;
    delete run.error;
    const git = !!floor.project.branch;
    try {
      if (git) await floor.workers.fetchBase();
      if (this.run !== run || run.status !== 'running' || ctx.floors.get(floor.id) !== floor) return;
      if (this.owner ? !ctx.accounts.get(this.owner) : !ctx.accounts.sharedPassword) throw new Error('The hiring account is no longer active.');
      if (ctx.ledger.hiringPaused) throw new Error(ctx.ledger.hiringPaused);
      if (this.room() < waiting.length) throw new Error('Free up desks or increase the office worker limit.');
      const available = this.installed();
      const missing = waiting.find((r) => !available.includes(r.provider));
      if (missing) throw new Error(missing.provider + ' is no longer installed.');
      for (const r of waiting) {
        const desk = nextFreeSeat((id) => floor.workers.deskOccupied(id), floor.plan.wing);
        if (!desk) throw new Error('No free desk.');
        const brief = projectBrief(run, roles.indexOf(r), git);
        const w = floor.workers.spawn(desk.id, run.by, brief, git, 'agent', r.provider, r.model, r.effort, undefined, this.owner);
        if (typeof w === 'string') throw new Error(w);
        r.worker = { id: w.id, name: w.name, branch: w.worktree?.branch };
      }
      ctx.toastFloor(floor, 'Project · ' + waiting.map((r) => r.worker!.name + ' as ' + r.role).join(', '));
    } catch (err) {
      if (this.run === run && run.status === 'running') {
        run.error = (err as Error).message;
        ctx.toastFloor(floor, 'Project paused · J to retry', 'warn');
      }
    } finally {
      this.hiring = false;
      if (this.run === run) this.publish();
      else void this.advance();
    }
  }
}
