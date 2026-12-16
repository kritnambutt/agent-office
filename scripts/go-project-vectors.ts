// Writes internal/project/testdata/briefs.json: the briefs src/server/project/brief.ts gives each
// role of a solo, a team and a swarm, with and without git. The Go office's project.Brief is tested
// against it. Run again only if the Node side changes:
//   node --import tsx scripts/go-project-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { projectBrief } from '../src/server/project/brief.js';
import type { ProjectRun } from '../src/shared/protocol.js';

const swarm: ProjectRun = {
  mode: 'swarm', goal: 'ทำปฏิทิน\nจองห้อง', id: 'x', by: 'Yo', status: 'running',
  roles: [
    { role: 'Planner', focus: 'Scope', provider: 'claude', report: 'Split by API and UI', worker: { id: '1', name: 'A' } },
    { role: 'Developer A', focus: '', provider: 'codex', report: 'API done', worker: { id: '2', name: 'B', branch: 'office/b-1234' } },
    { role: 'Developer B', focus: 'UI', provider: 'gemini', worker: { id: '3', name: 'C' } },
    { role: 'Lead', focus: 'Review', provider: 'claude' },
  ],
};
const runs: ProjectRun[] = [
  swarm,
  { ...swarm, mode: 'solo', roles: [swarm.roles[0]] },
  { ...swarm, mode: 'team', roles: [swarm.roles[0], swarm.roles[1], swarm.roles[3]] },
];
const cases = runs.flatMap((run) => [true, false].flatMap((git) => run.roles.map((_, index) => ({ run, index, git, brief: projectBrief(run, index, git) }))));
const file = path.join(import.meta.dirname, '../internal/project/testdata/briefs.json');
mkdirSync(path.dirname(file), { recursive: true });
writeFileSync(file, JSON.stringify(cases, null, 1) + '\n');
