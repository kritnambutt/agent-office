// Writes internal/prompts/testdata/fill.json: what src/shared/prompts.ts's fillPrompt makes of every
// prompt the office ships, with its placeholders filled, left empty, or not given, and of a few
// made-up templates. The Go office's prompts.Fill is tested against it. Run again only if the Node
// side changes:
//   node --import tsx scripts/go-prompts-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { PROMPTS, fillPrompt, placeholders } from '../src/shared/prompts.js';

const cases: { template: string; vars: Record<string, string>; out: string }[] = [];
const add = (template: string, vars: Record<string, string>) => cases.push({ template, vars, out: fillPrompt(template, vars) });
for (const p of Object.values(PROMPTS)) {
  const names = placeholders(p.text);
  add(p.text, Object.fromEntries(names.map((n, i) => [n, `value ${i} {{title}}`])));
  add(p.text, Object.fromEntries(names.map((n) => [n, ' '])));
  add(p.text, {});
}
add('  a\r\n{{x}}\r\n\r\nb {{ y }} {{z}}\n {{x}} \n\n\nc  ', { x: '', y: 'Y' });
add('{{x}}\n{{x}}\n\nend', { x: '\t' });
add('{{1x}} {{x_1}} {{ x_1 }}', { x_1: 'ok' });
const file = path.join(import.meta.dirname, '../internal/prompts/testdata/fill.json');
mkdirSync(path.dirname(file), { recursive: true });
writeFileSync(file, JSON.stringify(cases, null, 1) + '\n');
