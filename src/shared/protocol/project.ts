import type { AgentChoice, AgentProvider } from './agents.js';

export type ProjectMode = 'solo' | 'team' | 'swarm';
export interface ProjectRole extends AgentChoice {
  role: string;
  focus: string;
}

export interface ProjectRequest {
  mode: ProjectMode;
  goal: string;
  roles: ProjectRole[];
}

export interface ProjectStep extends ProjectRole {
  worker?: { id: string; name: string; branch?: string };
  report?: string;
}

export interface ProjectRun extends ProjectRequest {
  id: string;
  by: string;
  roles: ProjectStep[];
  status: 'running' | 'stopped' | 'done';
  error?: string;
}

export type ProjectClientMsg =
  | { t: 'project.inspect'; floor: string }
  | { t: 'project.start'; floor: string; request: ProjectRequest }
  | { t: 'project.stop'; floor: string; id: string }
  | { t: 'project.retry'; floor: string; id: string }
  | { t: 'project.report'; floor: string; id: string; worker: string; report: string };

export type ProjectServerMsg =
  | { t: 'project.info'; floor: string; installed: AgentProvider[]; run?: ProjectRun }
  | { t: 'project.run'; floor: string; run: ProjectRun }
  | { t: 'project.error'; floor: string; error: string };
