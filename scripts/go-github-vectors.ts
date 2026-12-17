// Writes internal/github/testdata/node.json: what the Node office's GitHub boards (src/server/github.ts)
// make of what gh prints, for the Go office's internal/github. A fake gh answers by rule: the first
// rule whose words all appear in the arguments. Run again only if the Node side changes:
//   node --import tsx scripts/go-github-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import { GitHub, friendlyGhError } from '../src/server/github.js';

interface Rule {
  has: string[];
  out?: string;
  err?: string;
}

const long = 'é'.repeat(3990) + '😀'.repeat(10);
const issues = [
  { number: 1, title: 'Fix login', state: 'OPEN', url: 'https://github.com/o/r/issues/1', author: { login: 'ada' }, labels: [{ name: 'bug', color: 'd73a4a' }, { name: 'nocolor' }], assignees: [{ login: 'bob' }], createdAt: '2026-12-01T00:00:00Z', updatedAt: '2026-12-02T00:00:00Z', body: 'It fails', comments: [{}, {}] },
  { number: 2, title: 'Long body', state: 'OPEN', url: 'u2', author: null, labels: null, assignees: [], createdAt: 'c', updatedAt: 'u', body: long, comments: 3 },
  { number: 3, title: 'No body', state: 'OPEN', url: 'u3', author: { login: 'cy' }, labels: [], assignees: [], createdAt: 'c', updatedAt: 'u', body: null },
];
const closedIssues = [{ number: 9, title: 'Old', state: 'CLOSED', url: 'u9', author: { login: 'ada' }, labels: [], assignees: [], createdAt: 'c', updatedAt: 'u', body: 'done', comments: [] }];
const open = [
  {
    number: 10, title: 'Add health check', state: 'OPEN', isDraft: false, url: 'https://github.com/o/r/pull/10', author: { login: 'ada' }, labels: [{ name: 'feat', color: '00ff00' }], reviewDecision: 'APPROVED',
    headRefName: 'health', headRefOid: 'abc123', baseRefName: 'main', createdAt: '2026-12-03T00:00:00Z', updatedAt: '2026-12-04T00:00:00Z', additions: 12, deletions: 3,
    statusCheckRollup: [{ conclusion: 'SUCCESS', status: 'COMPLETED' }, { state: 'SUCCESS' }], body: 'Closes #1', closingIssuesReferences: [{ number: 1 }, { number: 'x' }, { number: 0 }],
  },
  { number: 11, title: 'Draft', state: 'OPEN', isDraft: true, url: '', author: { login: 'bob' }, labels: [], reviewDecision: null, headRefName: 'draft', baseRefName: 'main', createdAt: 'c', additions: null, statusCheckRollup: [{ status: 'IN_PROGRESS' }], body: null },
  { number: 12, title: 'Failing', state: 'OPEN', url: 'u12', author: {}, statusCheckRollup: [{ conclusion: 'success' }, { conclusion: 'TIMED_OUT' }] },
];
const merged = [{ number: 13, title: 'Merged', state: 'MERGED', url: 'u13', author: { login: 'ada' }, labels: [], headRefName: 'm', baseRefName: 'main', createdAt: 'c', updatedAt: 'u', statusCheckRollup: [{ conclusion: 'EXPECTED' }] }];
const closed = [merged[0], { number: 14, title: 'Closed', state: 'CLOSED', url: 'u14', author: { login: 'bob' }, statusCheckRollup: [] }];

const view = {
  number: 10, body: 'Closes #1', state: 'OPEN', isDraft: false, reviewDecision: 'APPROVED', headRefName: 'health', baseRefName: 'main', mergeable: 'MERGEABLE', mergeStateStatus: null,
  commits: [{}, {}, {}],
  comments: [{ id: 'IC_1', author: { login: 'bob' }, body: 'LGTM', createdAt: 't1', url: 'cu1' }, { id: 5, author: null, body: null }],
  reviews: [{ id: 'R1', author: { login: 'bob' }, body: '', submittedAt: 't2', state: 'COMMENTED' }, { id: 'R2', author: { login: 'cy' }, body: '', submittedAt: 't3', state: 'APPROVED' }, { id: 'R3', author: { login: 'cy' }, body: 'nit', submittedAt: 't4', state: 'COMMENTED' }],
  statusCheckRollup: [
    { name: 'test', workflowName: 'CI', conclusion: 'SUCCESS', status: 'COMPLETED', detailsUrl: 'd1' },
    { context: 'vercel', state: 'PENDING', targetUrl: 't' },
    { name: 'lint', conclusion: 'STARTUP_FAILURE', status: 'COMPLETED' },
    { name: 'skip', conclusion: 'NEUTRAL', status: 'COMPLETED' },
    { conclusion: '', status: 'COMPLETED' },
  ],
};
const lineComments = [
  { id: 101, in_reply_to_id: null, path: 'a.go', line: 4, side: 'RIGHT', body: 'why?', user: 'bob', created_at: 't5', html_url: 'h1' },
  { id: 102, in_reply_to_id: 101, path: 'a.go', line: null, side: 'LEFT', body: 'because', user: null, created_at: 't6', html_url: 'h2' },
].map((c) => JSON.stringify(c)).join('\n') + '\n';

const rules: Rule[] = [
  { has: ['repo', 'view'], out: JSON.stringify({ nameWithOwner: 'o/r', squashMergeAllowed: true, mergeCommitAllowed: false, rebaseMergeAllowed: true }) },
  { has: ['pulls/10/comments'], out: lineComments },
  { has: ['issue', 'list', 'open'], out: JSON.stringify(issues) },
  { has: ['issue', 'list', 'closed'], out: JSON.stringify(closedIssues) },
  // This gh doesn't know closingIssuesReferences: it's left out and asked again.
  { has: ['pr', 'list', 'merged', 'closingIssuesReferences'], err: 'Unknown JSON field: "closingIssuesReferences"\nAvailable fields: ...' },
  { has: ['pr', 'list', 'open'], out: JSON.stringify(open) },
  { has: ['pr', 'list', 'merged'], out: JSON.stringify(merged) },
  { has: ['pr', 'list', 'closed'], out: JSON.stringify(closed) },
  { has: ['pr', 'view', '10'], out: JSON.stringify(view) },
  { has: ['issue', 'view', '1'], out: JSON.stringify({ number: 1, state: 'OPEN', body: null, comments: [{ id: 'C1', author: { login: 'ada' }, body: 'me too', createdAt: 't7', url: 'cu7' }] }) },
  { has: ['labels?per_page=100', '--paginate'], out: [{ name: 'bug', color: 'd73a4a', description: 'Broken' }, { name: 'x', color: null, description: '' }].map((l) => JSON.stringify(l)).join('\n') + '\n' },
  { has: ['POST', 'issues/1/comments'], out: JSON.stringify({ id: 'IC_9', author: { login: 'office-bot' }, body: 'hi', createdAt: 't8', url: 'cu8' }) },
  { has: ['POST', 'issues/2/comments'], err: 'HTTP 403: Resource not accessible' },
  { has: ['POST', 'issues/1/labels'], out: JSON.stringify([{ name: 'bug', color: 'd73a4a' }, { name: 'p1', color: 'ff0000' }]) },
  { has: ['DELETE', 'issues/1/labels/gone'], err: 'HTTP 404: Label does not exist' },
  { has: ['DELETE', 'issues/10/labels/feat%20x'], out: JSON.stringify([]) },
  { has: ['issues/3/labels?per_page=100'], out: JSON.stringify([{ name: 'kept', color: 'aaaaaa' }]) },
  // Last: the comment calls' --jq has .user.login in it too.
  { has: ['api', 'user'], out: 'office-bot\n' },
];

const calls: string[][] = [];
const fake = async (args: string[]) => {
  calls.push(args);
  const r = rules.find((r) => r.has.every((w) => args.includes(w) || args.some((a) => a.includes(w))));
  if (!r) throw new Error(`no rule for gh ${args.join(' ')}`);
  if (r.err !== undefined) throw new Error(friendlyGhError(r.err));
  return r.out!;
};

const strip = (s: any) => ({ ...s, fetchedAt: 0 });
let lastIssues: any;
let lastPulls: any;
const g = new GitHub('/repo', (s) => (lastIssues = strip(s)), (s) => (lastPulls = strip(s)), fake);
await g.refresh();
const boards = { issues: lastIssues, pulls: lastPulls };
const pull = await g.pullDetail(10);
const pullAsMe = await g.pullDetail(10, 'ada');
const issue = await g.issueDetail(1);
const labels = await g.repoLabels();
const commented = await g.comment('issue', 1, 'hi');
const refused = await g.comment('issue', 2, 'hi');
const labeled = await g.setLabels('issue', 1, ['p1'], ['gone']);
const unlabeled = await g.setLabels('pull', 10, [], ['feat x']);
const onlyRead = await g.setLabels('issue', 3, [], []);
await new Promise((r) => setTimeout(r, 50));

const errors = [
  'Unknown JSON field: "foo"\nAvailable fields:\n  a',
  'no git remotes found',
  'fatal: not a git repository (or any of the parent directories): .git',
  'To get started with GitHub CLI, please run:  gh auth login',
  'GraphQL: Could not resolve to a Repository with the name',
  'line one\nline two\nline three',
  '   ',
];

mkdirSync('internal/github/testdata', { recursive: true });
writeFileSync(
  'internal/github/testdata/node.json',
  JSON.stringify(
    {
      rules,
      boards,
      pull,
      pullAsMe,
      issue,
      labels,
      commented,
      refused,
      labeled,
      unlabeled,
      onlyRead,
      friendly: errors.map((raw) => ({ raw, out: friendlyGhError(raw) })),
    },
    null,
    2,
  ) + '\n',
);
console.log('wrote internal/github/testdata/node.json', calls.length, 'gh calls');
