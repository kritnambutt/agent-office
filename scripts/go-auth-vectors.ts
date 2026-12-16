// Writes internal/auth/testdata/node.json: a password, its scrypt verifier and session cookies made
// by the Node office's own code, which the Go office's tests check it reads the same way. Run again
// only if the Node side's sign-in changes:  node --import tsx scripts/go-auth-vectors.ts
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { Accounts } from '../src/server/accounts.js';
import { Auth } from '../src/server/auth.js';
import { loadConfig } from '../src/server/config.js';

const home = mkdtempSync(path.join(tmpdir(), 'ao-vectors-'));
try {
  const password = 'correct horse ✓ ม้า';
  const cfg = loadConfig(['--home', home, '--password', password]);
  const accounts = new Accounts(cfg.dataDir);
  const invite = accounts.invite('Ada', 'admin', 'Grace');
  if (typeof invite === 'string') throw new Error(invite);
  const account = await accounts.join(invite.token, '', 'grace-password');
  if (typeof account === 'string') throw new Error(account);
  const auth = new Auth(cfg.verifier, cfg.salt, cfg.secret, accounts);
  // Made to expire in 2100, so the test keeps passing.
  const now = Date.now;
  Date.now = () => Date.UTC(2100, 0, 1) - 14 * 24 * 3600 * 1000;
  const shared = auth.issue();
  const own = auth.issue(account.id);
  Date.now = now;
  const out = {
    password,
    config: JSON.parse(readFileSync(path.join(cfg.dataDir, 'config.json'), 'utf8')),
    accounts: JSON.parse(readFileSync(path.join(cfg.dataDir, 'accounts.json'), 'utf8')),
    accountPassword: 'grace-password',
    sharedCookie: shared,
    accountCookie: own,
    accountId: account.id,
  };
  writeFileSync(path.join(import.meta.dirname, '..', 'internal', 'auth', 'testdata', 'node.json'), `${JSON.stringify(out, null, 2)}\n`);
} finally {
  rmSync(home, { recursive: true, force: true });
}
