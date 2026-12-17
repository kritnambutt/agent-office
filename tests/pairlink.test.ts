// Where a phone opens the office, for the Pair a phone window's QR code (src/client/ui/pairlink.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { isLocalHost, pairLink, phoneBase } from '../src/client/ui/pairlink.js';

test('a page on this computer only is no address for a phone', () => {
  for (const h of ['localhost', '127.0.0.1', '127.1.2.3', '[::1]', 'app.localhost']) assert.equal(isLocalHost(h), true, h);
  for (const h of ['mac.tail1234.ts.net', '192.168.1.20', '100.101.102.103']) assert.equal(isLocalHost(h), false, h);
});

test('the phone opens the tailnet address once the office is there, else the page’s own if a phone can reach it', () => {
  assert.equal(phoneBase({ state: 'on', url: 'https://mac.tail1.ts.net/' }, 'http://localhost:61431'), 'https://mac.tail1.ts.net');
  assert.equal(phoneBase({ state: 'server', url: 'https://office.tail1.ts.net' }, 'https://office.tail1.ts.net'), 'https://office.tail1.ts.net');
  assert.equal(phoneBase({ state: 'off', host: 'mac.tail1.ts.net' }, 'http://localhost:61431'), '');
  assert.equal(phoneBase(null, 'http://127.0.0.1:4600'), '');
  assert.equal(phoneBase({ state: 'missing' }, 'https://office.example.com'), 'https://office.example.com');
});

test('the QR link lands on pairing for the 2D view, with the code after the #', () => {
  assert.equal(pairLink('https://mac.tail1.ts.net', '012345'), 'https://mac.tail1.ts.net/login?next=/lite&pair#code=012345');
  assert.equal(pairLink('https://mac.tail1.ts.net'), 'https://mac.tail1.ts.net/login?next=/lite&pair');
  assert.equal(pairLink('https://mac.tail1.ts.net', 'abc'), 'https://mac.tail1.ts.net/login?next=/lite&pair');
});
