# ปรับแต่ง worker: rules, skills, MCP, plugins และตัวช่วยประหยัด token

[← กลับสารบัญ](README.md)

## ใส่ของให้ worker ทุกตัว

วางไฟล์ในโฟลเดอร์ `custom/` แล้ว worker ทุกตัวที่จ้างหลังจากนั้นได้รับ หรือแก้ใน **Settings** ของ harness

| วางที่ | มีผลกับ |
| --- | --- |
| `~/agent-office/.agent-office/custom/` | ทุกโปรเจกต์ในเครื่องนี้ |
| `custom/` ในข้อมูลของชั้น | โปรเจกต์นั้นอย่างเดียว (ชื่อซ้ำ ชั้นชนะ) |

ข้างในมี

- `rules.md` หรือ `rules/*.md`: คำสั่งที่ worker ทุกตัวต้องอ่าน
- `skills/<ชื่อ>/SKILL.md`: skill พร้อมไฟล์ประกอบ
- `mcp.json`: MCP server แบบเดียวกับที่ Claude Code ใช้
- `hooks.json`: hooks ของ Claude Code
- `plugins/<ชื่อ>/`: รวมทุกอย่างข้างบนเป็นชุด พร้อมธีมสีผนังและพื้น เปิดปิดได้ใน **Settings › Plugins**

**นำเข้าของที่มีอยู่แล้ว**: Settings › Plugins อ่านการตั้งค่าของ Claude Code, Codex, Cursor และ Gemini CLI
บนเครื่อง ให้ดูก่อนว่ามีอะไร แล้วสร้างเป็น plugin เดียว

**ทำไมไม่เขียนลงโปรเจกต์** office ประกอบชุดของแต่ละ worker ไว้ในข้อมูลของ office แล้วส่งให้ CLI ทาง flag หรือ
config ของ session นั้น โปรเจกต์ของคุณจึงสะอาด ไม่มีไฟล์แปลกๆ ติดไปใน commit CLI ที่ไม่มี flag ให้ใส่ rules
จะได้ rules แนบไปกับข้อความแรกแทน

office มี skill ของตัวเองให้ทุกคนด้วย เช่น `agent-office` (คำสั่งของ office), `team-board` และ `swarm`
(วิธีทำงานในทีม), `github` และ `agent-office-guide` (ตอบคำถามว่า office ทำงานยังไง)

## Guard: กฎก่อน tool ทำงาน

`guard.json` (ระดับชั้นก่อน แล้วระดับ office) ตรวจทุกครั้งที่ agent จะใช้ tool กฎแรกที่ตรงเป็นตัวตัดสิน

```json
{"rules": [
  {"tool": "Bash", "match": "\\brm -rf /(\\s|$)", "action": "deny", "reason": "Not on this machine"},
  {"tool": "Bash", "match": "^npm ", "replace": "pnpm ", "action": "allow"}
]}
```

ทำได้ทั้ง `allow` (ไม่ต้องถาม), `ask` (ถามคนก่อน), `deny` (ห้าม) และแก้คำสั่งก่อนรัน
รองรับเต็มที่ใน Claude Code และ Antigravity, Codex ทำได้บางส่วน, CLI อื่นยังไม่รองรับ

## Squeeze: ย่อ output ก่อนเข้า context

output ของ test, build, install, type-check, `git`, `grep` มักยาวแต่ agent ต้องการแค่ส่วนเดียว
squeeze ตัดให้เหลือเท่าที่จำเป็น เช่น `go test` ที่ผ่านเหลือบรรทัดเดียว error ของ `tsc` จัดกลุ่มตามไฟล์
แต่ยังเก็บ exit code และ output เต็มไว้ เรียกดูได้ด้วย `agent-office recall <id>`

- Claude Code: hook แก้คำสั่งให้วิ่งผ่าน squeeze
- CLI อื่น: office วางคำสั่งชื่อเดียวกันไว้หน้า `PATH`
- รันเองได้: `agent-office run -- <คำสั่ง>` ปิดได้ด้วย `AGENT_OFFICE_SQUEEZE=off`

## office-code: อ่านโค้ดโดยไม่ต้องอ่านทั้งไฟล์

แทนที่ agent จะเปิดไฟล์ทั้งไฟล์เพื่อหาฟังก์ชันเดียว office-code ใช้ language server (gopls, TypeScript, pyright)
ตอบคำถามแคบๆ: โครงของไฟล์, โค้ดของ symbol เดียว, ใครเรียกใช้, error ของไฟล์, เปลี่ยนชื่อทั้งโปรเจกต์
และค้นหาที่เคารพ `.gitignore` ถ้า Claude Code อ่านไฟล์ติดกัน 3 ครั้ง office จะสะกิดให้ใช้เครื่องมือนี้
ปิดได้ใน Settings › MCP servers

token ที่ squeeze และ office-code ประหยัดได้ แสดงในแท็บ 💰 Spend

ต่อไป: [ดูย้อนหลังว่า agent ทำอะไรไปบ้าง](07-watch-and-replay.md)
