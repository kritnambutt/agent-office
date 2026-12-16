#!/usr/bin/env node
// Pass a plan or work report to the office without putting it on the command line.
import { readFileSync } from 'node:fs';

try {
  const { AGENT_OFFICE_HOOK_URL: base, AGENT_OFFICE_WORKER_ID: id, AGENT_OFFICE_HOOK_TOKEN: token } = process.env;
  if (!base || !id || !token) throw new Error('Run this inside an Agent Office worker.');
  if (process.stdin.isTTY) throw new Error('Pipe your handoff to office-project on stdin.');
  const body = readFileSync(0, 'utf8').trim();
  if (!body || body.length > 4000) throw new Error('Send a plan of up to 4000 characters or a report of up to 2000.');
  const url = new URL('/office/project', base);
  url.searchParams.set('worker', id);
  const response = await fetch(url, {
    method: 'POST',
    headers: { authorization: 'Bearer ' + token, 'content-type': 'text/plain' },
    body, signal: AbortSignal.timeout(15000),
  });
  if (!response.ok) throw new Error((await response.json()).error || 'Handoff refused.');
  console.log('Handoff received. The office will coordinate the remaining work.');
} catch (error) {
  console.error('office-project: ' + error.message);
  process.exitCode = 1;
}
