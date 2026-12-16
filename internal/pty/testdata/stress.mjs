#!/usr/bin/env node
// Writes the escape sequences agent CLIs lean on, one after another, so a terminal emulator can be
// compared with xterm.js on them: colours, styles, wide and combining text (Thai, CJK, emoji),
// scroll regions, insert/delete, insert mode, the alternate screen, titles, hyperlinks, OSC 9;4
// progress, mouse modes and more scrollback than the office keeps.
const w = (s) => process.stdout.write(s);
const E = '\x1b[';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

w('\x1b]0;stress test\x07');
w(`${E}1mbold${E}0m ${E}2mdim${E}0m ${E}3mitalic${E}0m ${E}4munder${E}0m ${E}7minverse${E}0m ${E}9mstrike${E}0m ${E}8mhidden${E}0m\r\n`);
for (let i = 0; i < 16; i++) w(`${E}${i < 8 ? 30 + i : 90 + i - 8}m fg${i} `);
w(`${E}0m\r\n`);
for (let i = 0; i < 16; i++) w(`${E}${i < 8 ? 40 + i : 100 + i - 8}m bg${i} `);
w(`${E}0m\r\n`);
for (let i = 16; i < 256; i += 12) w(`${E}38;5;${i}m${E}48;5;${255 - i}m c${i} `);
w(`${E}0m\r\n`);
for (let i = 0; i < 12; i++) w(`${E}38;2;${i * 20};${255 - i * 20};128m rgb${i} `);
w(`${E}0m\r\n`);
w(`${E}4:3mcurly${E}0m ${E}58;5;196m${E}4mred underline${E}0m ${E}53moverline${E}0m\r\n`);
w('Thai: สวัสดีครับ น้ำ ปั่น ที่นี่ ผู้ใหญ่\r\n');
w('CJK: 漢字かなカナ한국어 wide\r\n');
w('Emoji: 🙂 👍🏽 👨‍👩‍👧 🏳️‍🌈 ✅ ⚠️ done\r\n');
w('Tabs:\ta\tbb\tccc\tend\r\n');
w('\x1b]8;;https://example.com\x07a link\x1b]8;;\x07 after link\r\n');
w('\x1b]9;4;3\x07'); // OSC 9;4 busy (Claude's progress report)
for (let i = 0; i <= 20; i++) {
  w(`\rprogress [${'#'.repeat(i)}${'.'.repeat(20 - i)}] ${i * 5}%`);
  await sleep(5);
}
w('\r\n\x1b]9;4;0\x07');
// Line wrap exactly at the edge and past it.
const cols = process.stdout.columns || 120;
w(`${'x'.repeat(cols)}`);
w('wrapped\r\n');
w(`${'y'.repeat(cols - 1)}界next\r\n`);
// Insert/delete chars and lines, erase.
w(`abcdef${E}3D${E}2@XY${E}0m\r\n`);
w(`abcdef${E}4D${E}2P\r\n`);
w(`${E}4hINSERT${E}4l mode: ${E}6Dins \r\n`);
w(`erase this line${E}5D${E}K\r\n`);
w(`keep${E}1K left erased\r\n`);
// Scroll region in the middle of the screen.
w(`${E}s${E}5;10r${E}10;1H`);
for (let i = 0; i < 8; i++) w(`\r\nregion line ${i}`);
w(`${E}r${E}u\r\n`);
w(`${E}2Linserted two lines above${E}1M\r\n`);
// Lots of output so scrollback overflows the office's 3000 lines.
for (let i = 0; i < 3500; i++) w(`scroll ${i} ${E}3${i % 8}m${'='.repeat(i % 40)}${E}0m\r\n`);
// Cursor save/restore, absolute moves, reverse index.
w(`${E}5;5Habs(5,5)${E}10;40H${E}1;33mabs(10,40)${E}0m\x1b7${E}1;1H\x1b8 restored\r\n`);
w(`${E}1;1H\x1bMri at top\r\n`);
w(`${E}${(process.stdout.rows || 40)};1H`);
// Modes the office cares about: mouse + SGR encoding, bracketed paste, cursor hidden.
w(`${E}?1000h${E}?1002h${E}?1006h${E}?2004h${E}?25l`);
w('modes set\r\n');
// The alternate screen: draw, leave, draw again and stay.
w(`${E}?1049h${E}2J${E}1;1H${E}44m alt screen box ${E}0m\r\n${E}3;3Hinside alt`);
w(`${E}?1049l`);
w('back on main screen\r\n');
w(`${E}?1049h${E}H${E}2J`);
for (let y = 1; y <= 10; y++) w(`${E}${y};1H${E}48;5;${16 + y}m${' '.repeat(30)}${E}0m line ${y} ภาษาไทย`);
w(`${E}12;1H${E}1;32m❯${E}0m prompt in alt screen`);
w('\x1b]2;final title\x07');
await sleep(50);
