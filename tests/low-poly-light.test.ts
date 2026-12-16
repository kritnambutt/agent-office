import test from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from 'three';
import { lightRamp, toon } from '../src/client/world/toon.js';

// The office is lit like a low-poly model, not a cartoon (world/toon.ts): every face takes its own
// shade from a smooth ramp, where the old one had three hard bands that flattened the facets.

test('the light ramp is dark facing away, full facing the light, and never gets darker as a face turns toward it', () => {
  assert.equal(lightRamp(0), 0);
  assert.equal(lightRamp(0.3), 0);
  assert.equal(lightRamp(1), 1);
  let last = 0;
  for (let i = 0; i <= 100; i++) {
    const v = lightRamp(i / 100);
    assert.ok(v >= last - 1e-12, `darker at ${i / 100}`);
    assert.ok(v >= 0 && v <= 1);
    last = v;
  }
  // Side-on (0.5) is in between: lit, but well short of facing the light.
  assert.ok(lightRamp(0.5) > 0.15 && lightRamp(0.5) < 0.5);
});

test('toon materials read a smooth ramp of many shades, not three bands', () => {
  const map = (toon('#ffffff') as THREE.MeshToonMaterial).gradientMap as THREE.DataTexture;
  const data = map.image.data as Uint8Array;
  const shades = new Set<number>();
  for (let i = 0; i < data.length; i += 4) shades.add(data[i]);
  assert.ok(shades.size >= 32, `only ${shades.size} shades`);
  assert.equal(map.magFilter, THREE.LinearFilter);
});
