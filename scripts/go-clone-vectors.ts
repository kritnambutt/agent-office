// Writes internal/clone/testdata/clone.json and internal/office/testdata/labels.json: what src/server/clone.ts makes of git's output (how far a
// clone has got, and why one failed), and what the floor plan keeps of a sign. The Go office's tests
// check internal/clone does the same. Run again only if the Node side changes:
//   node --import tsx scripts/go-clone-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { parseProgress, whyCloneFailed } from '../src/server/clone.js';
import { cleanLabel } from '../src/shared/floorplan.js';

const outputs = [
  '',
  "Cloning into '/x/app'...\n",
  "Cloning into '/x/app'...\nremote: Enumerating objects: 1234, done.\nremote: Counting objects:  45% (5/11)\r",
  "remote: Compressing objects: 100% (8/8), done.\nReceiving objects:  12% (100/833), 1.20 MiB | 600.00 KiB/s\r",
  'Receiving objects: 100% (833/833), 231.40 MiB | 1.50 MiB/s, done.\nResolving deltas:  64% (64/100)\r',
  'Resolving deltas: 100% (100/100), done.\nUpdating files:  33% (1/3)\r',
  'Checking connectivity: 1234, done.\n',
  'Filtering content:  50% (1/2), 10.00 MiB | 2.00 MiB/s\r',
  'Receiving objects: 999% (1/1)\n',
  'Something else: 12%\n',
  "Cloning into 'app'...\nHost key verification failed.\nfatal: Could not read from remote repository.\n",
  "Cloning into 'app'...\nEnter passphrase for key '/home/x/.ssh/id_ed25519':\n",
  'git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.\n',
  "fatal: could not read Username for 'https://github.com': terminal prompts disabled\n",
  'remote: Repository not found.\nfatal: repository not found\nfailed to run git: exit status 128\n',
  'Receiving objects:  12% (100/833)\r',
];

const labels: unknown[] = ['  Code  cleanup ', 'a\u0000b\u2028c', 'x'.repeat(40), '😀'.repeat(40), 42, '', ' ', 'Ops\n\tteam', 'ab' + ' '.repeat(31) + 'cd'];

const write = (rel: string, data: unknown) => {
  const file = path.join(import.meta.dirname, '..', rel);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, JSON.stringify(data, null, 2) + '\n');
  console.log(`wrote ${file}`);
};
write('internal/clone/testdata/clone.json', outputs.map((o) => ({ output: o, progress: parseProgress(o) ?? null, why: whyCloneFailed(o) })));
write('internal/office/testdata/labels.json', labels.map((l) => ({ text: l, clean: cleanLabel(l) })));
