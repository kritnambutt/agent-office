// Records what the TypeScript office makes of a doc's first few KB for its title on the bookshelf,
// for the Go port's tests (internal/docs/testdata/titles.json).
//
//   node --import tsx scripts/go-docs-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { docTitle } from '../src/server/docs.js';
import { isDocPath } from '../src/shared/docs.js';

const heads = [
  '# Hello world\n\ntext',
  '\ufeff#   Spaced   title  ##  \n',
  '---\ntitle: "From front matter"\nauthor: x\n---\n# Heading',
  "---\ntitle: 'single'\n---\n",
  '---\nauthor: x\n---\n\nSetext title\n============\n',
  'Setext two\n---\n',
  '- a list item\n---\n# Real',
  '```\n# not a heading\n```\n## After the fence',
  '~~~md\n# no\n~~~\n<h1 align="center">  <img src="x.png"> Logo **Name** </h1>',
  '<h2>Second</h2>',
  '<h1><img src="only.png"></h1>\n# Fallback',
  '# [Link text](https://x.y) and ![img](a.png) and `code` and _em_',
  '#NoSpace\nplain text\n',
  '    # indented four\n',
  '   ### three spaces ok ###',
  `# ${'long '.repeat(40)}`,
  '',
  'just text\nmore text',
  '# 日本語のタイトル 🎉',
  '\r\n# CRLF title\r\n',
  'Title\r\n=====\r\n',
  '> quote\n===\n',
  '| table |\n---\n',
];
const paths = ['README.md', 'docs/a.MARKDOWN', 'x.txt', '../up.md', 'a/./b.md', '.hidden.md', 'a/.git/x.md', 'a/b.mdx', 'notes.Md'];
const out = path.join(import.meta.dirname, '..', 'internal', 'docs', 'testdata');
mkdirSync(out, { recursive: true });
writeFileSync(path.join(out, 'titles.json'), JSON.stringify({ titles: heads.map((h) => [h, docTitle(h) ?? null]), paths: paths.map((p) => [p, isDocPath(p)]) }, null, 1) + '\n');
