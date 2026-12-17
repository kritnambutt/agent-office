import test from 'node:test';
import assert from 'node:assert/strict';
import { changedImageType } from '../src/shared/protocol.js';

test('only pictures have a preview type, picked by extension', () => {
  assert.equal(changedImageType('assets/showcase/hero.webp'), 'image/webp');
  assert.equal(changedImageType('a/b/PHOTO.JPG'), 'image/jpeg');
  assert.equal(changedImageType('x.jpeg'), 'image/jpeg');
  assert.equal(changedImageType('icon.svg'), 'image/svg+xml');
  assert.equal(changedImageType('favicon.ico'), 'image/x-icon');
  for (const p of ['README.md', 'archive.zip', 'png', '.png', 'dir.png/file', 'x.constructor', 'x.__proto__', 'x.']) assert.equal(changedImageType(p), undefined, p);
});
