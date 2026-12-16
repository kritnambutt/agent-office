import type { ProjectClientMsg } from '../../../shared/protocol.js';
import type { Client } from '../../office/client.js';
import type { Ctx } from '../../office/context.js';
import { readProject } from '../../project/brief.js';
import { projectFor } from '../../project/run.js';
import type { HandlerMap } from './types.js';

function handle(ctx: Ctx, c: Client, msg: ProjectClientMsg) {
  const floor = ctx.floorOf(c);
  if (!floor || floor.id !== msg.floor) return ctx.warn(c, 'Choose the current project floor first.');
  const project = projectFor(ctx, floor);
  const fail = (error: string) => ctx.sendTo(c, { t: 'project.error', floor: floor.id, error });
  if (msg.t === 'project.inspect') {
    ctx.sendTo(c, { t: 'project.info', floor: floor.id, installed: project.installed(), run: project.run });
    return;
  }
  if (msg.t === 'project.start') {
    const request = readProject(msg.request, project.installed());
    if (typeof request === 'string') return fail(request);
    const signIn = request.roles.some((r) => ctx.claudeFor(r.provider)) ? 'claude' : undefined;
    ctx.withSignIn(c, signIn, () => {
      if (ctx.floorOf(c) !== floor) return;
      const error = project.start(request, c.peer.name, c.accountId);
      if (error) fail(error);
    }, fail);
    return;
  }
  if (!project.run || project.run.id !== msg.id || project.run.status !== 'running') return fail('This run is no longer active.');
  if (!project.manages(c.accountId) && !c.admin) return fail('Only the person who started the project or an admin can do that.');
  if (msg.t === 'project.stop') project.stop();
  if (msg.t === 'project.retry') void project.advance();
  if (msg.t === 'project.report') {
    const error = project.report(msg.worker, msg.report);
    if (error) fail(error);
  }
}

export const projectHandlers = {
  'project.inspect': handle,
  'project.start': handle,
  'project.stop': handle,
  'project.retry': handle,
  'project.report': handle,
} satisfies HandlerMap<ProjectClientMsg>;
