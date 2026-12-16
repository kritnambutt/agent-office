#!/usr/bin/env node
// Turns the wire protocol's TypeScript types (src/shared/protocol.ts) into Go, by way of JSON Schema,
// and writes a sample of every message for a round-trip check. A spike for PR 3: it shows every
// message maps, and which shapes need a hand-written Go type.
//
//   node gen.mjs ClientMsg.schema.json ServerMsg.schema.json > ../typegen-out/protocol.go
//   (samples go to ../typegen-out/samples.json)
import { readFileSync, writeFileSync } from 'node:fs';

const [clientFile, serverFile, samplesFile] = process.argv.slice(2);
const schemas = { Client: JSON.parse(readFileSync(clientFile, 'utf8')), Server: JSON.parse(readFileSync(serverFile, 'utf8')) };
const defs = { ...schemas.Client.definitions, ...schemas.Server.definitions };
const out = [];
const emitted = new Map(); // Go type name -> source
const raw = []; // where a union became json.RawMessage
const pascal = (s) => s.replace(/(^|[^A-Za-z0-9]+)([A-Za-z0-9])/g, (_, __, c) => c.toUpperCase());
const sane = (n) => /^[A-Za-z][A-Za-z0-9]*$/.test(n);
const defOf = (ref) => decodeURIComponent(ref.split('/').pop());
const get = (s) => (s.$ref ? defs[defOf(s.$ref)] : s);
const comment = (s, ind = '') => (s?.description ? s.description.split('\n').map((l) => `${ind}// ${l}`).join('\n') + '\n' : '');

function isStringEnum(s) {
  if (s.enum && s.enum.every((v) => typeof v === 'string')) return s.enum;
  if (s.anyOf && s.anyOf.every((x) => typeof get(x).const === 'string')) return s.anyOf.map((x) => get(x).const);
  if (typeof s.const === 'string') return [s.const];
  return null;
}

function nullable(s) {
  if (Array.isArray(s.type) && s.type.includes('null')) return { ...s, type: s.type.filter((t) => t !== 'null').length === 1 ? s.type.find((t) => t !== 'null') : s.type.filter((t) => t !== 'null') };
  if (s.anyOf && s.anyOf.some((x) => x.type === 'null')) {
    const rest = s.anyOf.filter((x) => x.type !== 'null');
    return rest.length === 1 ? rest[0] : { anyOf: rest };
  }
  return null;
}

/** The Go type for schema s; hint names a struct that has to be made for it. */
function goType(s, hint, where) {
  if (s.$ref) {
    const n = defOf(s.$ref);
    if (sane(n)) {
      named(n, defs[n]);
      return n;
    }
    return goType(defs[n], hint, where);
  }
  const nn = nullable(s);
  if (nn) {
    const t = goType(nn, hint, where);
    return t.startsWith('[]') || t.startsWith('map[') || t === 'json.RawMessage' || t === 'any' ? t : `*${t}`;
  }
  if (isStringEnum(s)) return 'string';
  if (s.anyOf) {
    raw.push(`${where}: ${s.anyOf.map((x) => (x.$ref ? defOf(x.$ref) : x.type || 'const')).join(' | ')}`);
    return 'json.RawMessage';
  }
  if (Array.isArray(s.type)) {
    raw.push(`${where}: ${s.type.join(' | ')}`);
    return 'json.RawMessage';
  }
  switch (s.type) {
    case 'string':
      return 'string';
    case 'number':
      return 'float64';
    case 'integer':
      return 'int64';
    case 'boolean':
      return 'bool';
    case 'null':
      return 'any';
    case 'array':
      if (Array.isArray(s.items) || s.prefixItems) {
        raw.push(`${where}: tuple`);
        return 'json.RawMessage';
      }
      return s.items ? `[]${goType(s.items, `${hint}Item`, `${where}[]`)}` : '[]any';
    case 'object':
      if (s.properties) {
        named(hint, s);
        return hint;
      }
      if (s.additionalProperties && typeof s.additionalProperties === 'object') return `map[string]${goType(s.additionalProperties, `${hint}Value`, `${where}{}`)}`;
      return 'map[string]any';
  }
  return 'any';
}

function field(name, s, required, owner) {
  let t = goType(s, `${owner}${pascal(name)}`, `${owner}.${name}`);
  const ref = t.startsWith('[]') || t.startsWith('map[') || t === 'json.RawMessage' || t === 'any' || t.startsWith('*');
  if (!required && !ref) t = `*${t}`; // absent and zero are different on the wire
  // omitzero (Go 1.24+), not omitempty: an empty list the server sends stays [] instead of vanishing.
  const tag = required ? name : `${name},omitzero`;
  return `${comment(s, '\t')}\t${pascal(name) || 'X'} ${t} \`json:"${tag}"\``;
}

function named(name, s) {
  if (emitted.has(name)) return;
  emitted.set(name, true);
  const enumVals = isStringEnum(s);
  if (enumVals && !s.properties) {
    const seen = new Set();
    const id = (v, i) => {
      let n = pascal(v);
      if (!n || !sane(n) || seen.has(n)) n = `Value${i}`;
      seen.add(n);
      return n;
    };
    out.push(`${comment(s)}type ${name} string\n\nconst (\n${enumVals.map((v, i) => `\t${name}${id(v, i)} ${name} = ${JSON.stringify(v)}`).join('\n')}\n)\n`);
    return;
  }
  if (s.type === 'object' && s.properties) {
    const req = new Set(s.required ?? []);
    const body = Object.entries(s.properties).map(([k, v]) => field(k, v, req.has(k), name));
    out.push(`${comment(s)}type ${name} struct {\n${body.join('\n')}\n}\n`);
    return;
  }
  out.push(`${comment(s)}type ${name} = ${goType(s, `${name}Value`, name)}\n`);
}

function sample(s, full, depth = 0) {
  s = get(s);
  const nn = nullable(s);
  if (nn) return full ? sample(nn, full, depth) : null;
  const e = isStringEnum(s);
  if (e) return e[0];
  if (s.anyOf) return sample(s.anyOf[0], full, depth);
  if (Array.isArray(s.type)) return sample({ ...s, type: s.type[0] }, full, depth);
  switch (s.type) {
    case 'string':
      return 'x';
    case 'number':
    case 'integer':
      return 7;
    case 'boolean':
      return true;
    case 'array':
      if (Array.isArray(s.items)) return s.items.map((i) => sample(i, full, depth + 1));
      return full && depth < 4 && s.items ? [sample(s.items, full, depth + 1)] : [];
    case 'object': {
      const o = {};
      for (const [k, v] of Object.entries(s.properties ?? {})) if (full || (s.required ?? []).includes(k)) o[k] = sample(v, full, depth + 1);
      if (!s.properties && full && typeof s.additionalProperties === 'object' && depth < 4) o.k = sample(s.additionalProperties, full, depth + 1);
      return o;
    }
  }
  return null;
}

const msgs = {};
const samples = [];
for (const side of ['Client', 'Server']) {
  const flat = (v) => {
    const r = get(v);
    return r.anyOf ? r.anyOf.flatMap(flat) : [r];
  };
  msgs[side] = flat(defs[`${side}Msg`]).map((m) => ({ t: m.properties.t.const, m }));
}
const both = new Set(msgs.Client.map((x) => x.t).filter((t) => msgs.Server.some((y) => y.t === t)));
for (const side of ['Client', 'Server']) {
  for (const x of msgs[side]) {
    x.name = `${both.has(x.t) ? side : ''}${pascal(x.t)}Msg`;
    named(x.name, x.m);
    samples.push({ side, t: x.t, min: sample(x.m, false), full: sample(x.m, true) });
  }
}
const reg = (side) => `// ${side}Msgs makes the Go value for each message type a ${side === 'Client' ? 'browser sends' : 'server sends'}, by its t.
var ${side}Msgs = map[string]func() any{
${msgs[side].map((x) => `\t${JSON.stringify(x.t)}: func() any { return new(${x.name}) },`).join('\n')}
}
`;
process.stdout.write(`// Code generated by spike/go-port/typegen/gen.mjs from src/shared/protocol.ts. DO NOT EDIT.

package protocol

import "encoding/json"

var _ json.RawMessage

${out.join('\n')}
${reg('Client')}
${reg('Server')}`);
writeFileSync(samplesFile, JSON.stringify(samples, null, 1));
console.error(`messages: ${msgs.Client.length} client, ${msgs.Server.length} server; types: ${emitted.size}; unions left as json.RawMessage: ${raw.length}`);
for (const r of [...new Set(raw)]) console.error(`  ${r}`);
