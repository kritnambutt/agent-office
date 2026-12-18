// Plan from published releases, not the last commit or an unshipped tag.
import { execFileSync } from 'node:child_process';
import { appendFileSync, readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const tagPattern = /^(office-)?v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;
function parse(tag) {
  const match = tagPattern.exec(tag);
  if (!match) throw new Error('Expected vX.Y.Z or office-vX.Y.Z');
  return { tag, target: match[1] ? 'web' : 'desktop', numbers: match.slice(2).map(BigInt) };
}

function newer(a, b) {
  for (let i = 0; i < 3; i++) {
    if (a.numbers[i] !== b.numbers[i]) return a.numbers[i] > b.numbers[i];
  }
  return false;
}

export function baseline(tag, releases, version) {
  const next = parse(tag);
  const latest = {};
  for (const release of releases) {
    if (release.draft || !tagPattern.test(release.tag_name)) continue;
    const item = parse(release.tag_name);
    if (item.target === 'desktop' && release.prerelease) continue;
    if (!latest[item.target] || newer(item, latest[item.target])) latest[item.target] = item;
  }
  const prev = latest[next.target];
  if (prev && !newer(next, prev)) throw new Error('Version must be newer than ' + prev.tag);
  // The release sets package.json to the tag itself, but never back below a version main already has.
  if (next.target === 'desktop' && newer(parse('v' + version), next)) throw new Error('Version must not be older than package.json (' + version + ')');
  // The desktop bundle contains the web view too. Never count an office-only release
  // as the desktop baseline or those changes would be lost from the next desktop.
  return { target: next.target, base: prev?.tag ?? latest.desktop?.tag };
}

export function scope(files, packageChanged) {
  const parts = new Set();
  for (const f of files) {
    if (f === 'package.json' && !packageChanged) continue;
    if (/^docs\/knowledge\/[^/]+\.md$/.test(f)) parts.add('harness');
    // The installers and the Homebrew cask fetch a release; they aren't part of one.
    else if (/^(docs\/|tests\/|deploy\/|blender\/|\.github\/|Casks\/|[^/]+\.md$|install-app\.sh$|scripts\/update-cask\.sh$)|_test\.go$/.test(f)) continue;
    else if (/^src\/client\/(features\/|world\/|player\/|models\/|input\/|core\/|styles\/|index\.html$|main\.ts$|style\.css$|dnb\.ts$|framerate\.ts$|interaction\.ts$)/.test(f)) parts.add('3d');
    else if (/^src\/client\/(harness|lite|replay)/.test(f)) parts.add('harness');
    else if (/^(desktop\/|scripts\/desktop-release\.sh$)/.test(f)) parts.add('desktop');
    else if (/^(cmd|internal)\//.test(f)) parts.add('backend');
    else if (!/^(scripts\/(release-plan|set-version)\.mjs|\.gitignore|LICENSE)$/.test(f)) parts.add('shared');
  }
  return [...parts].sort();
}

export function shouldBuild(target, parts) {
  return target === 'web' ? parts.includes('3d') : parts.some(p => p !== '3d');
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const git = (...args) => execFileSync('git', args, { encoding: 'utf8' });
  const pkg = JSON.parse(readFileSync('package.json', 'utf8'));
  const tag = process.env.RELEASE_TAG;
  const releases = JSON.parse(readFileSync(process.argv[2], 'utf8')).flat();
  const { target, base } = baseline(tag, releases, pkg.version);
  if (git('tag', '--list', tag).trim()) throw new Error('Tag already exists');
  if (!base) throw new Error('No published desktop baseline');
  // Compare deletions and additions separately so moves across components count on both sides.
  git('merge-base', '--is-ancestor', 'refs/tags/' + base, 'HEAD');
  const files = git('diff', '--no-renames', '--name-only', '-z', 'refs/tags/' + base, 'HEAD').split('\0').filter(Boolean);
  const old = JSON.parse(git('show', 'refs/tags/' + base + ':package.json'));
  delete old.version;
  delete pkg.version;
  const parts = scope(files, JSON.stringify(old) !== JSON.stringify(pkg));
  const build = shouldBuild(target, parts);
  const summary = [tag, 'compared with ' + base, 'changes in ' + (parts.join(', ') || 'no packaged component'),
    build ? (process.env.PUBLISH === 'true' ? 'publish ' : 'preview ') + target : 'skip build'].join(' · ');
  console.log(summary);
  appendFileSync(process.env.GITHUB_STEP_SUMMARY, summary + '\n');
  appendFileSync(process.env.GITHUB_OUTPUT, 'target=' + (build && process.env.PUBLISH === 'true' ? target : 'none') + '\n');
}
