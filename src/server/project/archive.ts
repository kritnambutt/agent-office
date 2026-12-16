import { readFileSync, renameSync, writeFileSync } from 'node:fs';
import { randomBytes } from 'node:crypto';
import path from 'node:path';
import type { AgentProvider, ProjectRun, ProjectStep } from '../../shared/protocol.js';
import { PLAN_LIMIT, REPORT_LIMIT, roleStage } from '../../shared/project.js';
import { readProject } from './brief.js';

interface Saved {
  run: ProjectRun;
  owner?: string;
}

/** The latest run lives next to workers.json. Never accept arbitrary launch fields from disk. */
export class ProjectArchive {
  private file: string;
  constructor(dir: string) {
    this.file = path.join(dir, 'project-command.json');
  }

  save(run: ProjectRun, owner?: string) {
    const temp = this.file + '.' + randomBytes(6).toString('hex');
    writeFileSync(temp, JSON.stringify({ run, owner }), { mode: 0o600, flag: 'wx' });
    renameSync(temp, this.file);
  }

  load(providers: AgentProvider[]): Saved | undefined {
    try {
      const { run, owner } = JSON.parse(readFileSync(this.file, 'utf8')) as Saved;
      if (owner !== undefined && (typeof owner !== 'string' || !owner)) return;
      const request = readProject(run, providers);
      if (typeof request === 'string' || typeof run.by !== 'string' || typeof run.id !== 'string') return;
      if (!['running', 'done', 'stopped'].includes(run.status)) return;
      const roles: ProjectStep[] = request.roles;
      for (const [i, r] of run.roles.entries()) {
        const { worker, report } = r;
        if (worker) {
          if (typeof worker.id !== 'string' || typeof worker.name !== 'string') return;
          const branch = typeof worker.branch === 'string' ? worker.branch : undefined;
          roles[i].worker = { id: worker.id, name: worker.name, branch };
        }
        if (report !== undefined) {
          const max = roleStage(roles.length, i) === 'Plan' ? PLAN_LIMIT : REPORT_LIMIT;
          if (!worker || typeof report !== 'string' || !report.trim() || report.length > max || report.includes('\0')) return;
          roles[i].report = report;
        }
      }
      // Loading a file never launches a worker. If a hire was interrupted, the owner can retry it.
      const restored: ProjectRun = { ...request, id: run.id, by: run.by, status: run.status, roles };
      if (run.status === 'running' && (run.error || !roles.some((r) => r.worker && !r.report))) {
        restored.error = 'The office restarted before the next hire. Retry to continue.';
      }
      return { run: restored, owner };
    } catch {
      return;
    }
  }
}
