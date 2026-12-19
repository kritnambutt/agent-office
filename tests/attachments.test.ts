import test from 'node:test';
import assert from 'node:assert/strict';
import { fileUrlPaths, folderOf, kindLabel, nameOf, previewKind, promptWithFiles, shortName, sizeLabel } from '../src/client/harness/attach-shape.js';

test('a chip says a file’s type from its name, else from its MIME type', () => {
  assert.equal(kindLabel('Kling 4.5 Preview [kePXEj5mfl0].mp4'), 'MP4');
  assert.equal(kindLabel('/Users/me/shot.png'), 'PNG');
  assert.equal(kindLabel('image', 'image/jpeg'), 'JPG');
  assert.equal(kindLabel('Makefile'), 'FILE');
  assert.equal(kindLabel('notes.backup-of-the-old-one'), 'FILE');
});

test('pictures and videos get a preview, anything else its type', () => {
  assert.equal(previewKind('clip.MOV'), 'video');
  assert.equal(previewKind('x', 'video/mp4'), 'video');
  assert.equal(previewKind('shot.png'), 'image');
  assert.equal(previewKind('Pasted picture', 'image/png'), 'image');
  assert.equal(previewKind('song.mp3'), 'audio');
  assert.equal(previewKind('report.pdf', 'application/pdf'), 'file');
});

test('where a file is is said short, with the home folder as ~', () => {
  assert.equal(folderOf('/Users/kritnambutt-m4/Downloads/Kling 4.5.mp4'), '~/Downloads');
  assert.equal(folderOf('/home/sam/a.txt'), '~');
  assert.equal(folderOf('/tmp/a.txt'), '/tmp');
  assert.equal(folderOf('C:\\Users\\Sam\\Desktop\\a.png'), '~\\Desktop');
  assert.equal(nameOf('/Users/me/Downloads/clip.mp4'), 'clip.mp4');
});

test('sizes and long names are said short', () => {
  assert.equal(sizeLabel(512), '512 B');
  assert.equal(sizeLabel(820 * 1024), '820 KB');
  assert.equal(sizeLabel(12.4 * 1024 * 1024), '12.4 MB');
  assert.equal(sizeLabel(3 * 1024 ** 3), '3.0 GB');
  const cut = shortName('Kling 4.5 Preview for AI Animation [kePXEj5mfl0].mp4');
  assert.equal(Array.from(cut).length, 28);
  assert.ok(cut.endsWith('fl0].mp4'), cut);
  assert.equal(shortName('short.png'), 'short.png');
});

test('a drop from Finder gives its files’ paths', () => {
  assert.deepEqual(fileUrlPaths('file:///Users/me/Downloads/Kling%204.5%20%5Bx%5D.mp4\r\nfile:///Users/me/a.png\n'), ['/Users/me/Downloads/Kling 4.5 [x].mp4', '/Users/me/a.png']);
  assert.deepEqual(fileUrlPaths('# comment\nhttps://example.com/a.png\nfile://server/share/a.txt'), []);
  assert.deepEqual(fileUrlPaths('file:///C:/Users/Sam/a.png'), ['C:\\Users\\Sam\\a.png']);
});

test('the prompt lists every attached file’s path after what was typed', () => {
  assert.equal(promptWithFiles('  fix it  ', []), 'fix it');
  assert.equal(promptWithFiles('Make a short from this', ['/Users/me/Downloads/clip.mp4']), 'Make a short from this\n\nAttached file (open it from this path):\n- /Users/me/Downloads/clip.mp4');
  assert.equal(promptWithFiles('', ['/a.png', '/b c.png']), 'Have a look at the attached files.\n\nAttached files (open them from these paths):\n- /a.png\n- /b c.png');
});
