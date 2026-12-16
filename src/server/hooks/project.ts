import type http from 'node:http';
import { readBody, send } from '../http/util.js';
import type { Ctx } from '../office/context.js';
import { projectFor } from '../project/run.js';

/** A worker can report only its own part, once. It cannot choose the next worker's settings. */
export async function projectReport(ctx: Ctx, req: http.IncomingMessage, res: http.ServerResponse, url: URL) {
  if (req.method !== 'POST') return send(res, 405, { error: 'POST a report' });
  const id = url.searchParams.get('worker') ?? '';
  const token = (req.headers.authorization ?? '').replace(/^Bearer\s+/i, '');
  const report = await readBody(req, 20_000).catch(() => '');
  const floor = ctx.workerFloor(id);
  if (!floor?.workers.authenticate(id, token)) return send(res, 401, { error: 'Run office-project inside your own worker terminal.' });
  const error = projectFor(ctx, floor).report(id, report);
  return error ? send(res, 400, { error }) : send(res, 200, { ok: true });
}
