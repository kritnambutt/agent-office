# หลักการทำงานภาพรวม

[← กลับสารบัญ](README.md)

## ภาพใหญ่

```
 เบราว์เซอร์ / แอปเดสก์ท็อป / มือถือ
   (harness, ออฟฟิศ 3D, /lite, /replay)
            │  HTTPS + WebSocket
            ▼
 ┌──────────────────────────── agent-office (Go binary ตัวเดียว) ─────────────────────────┐
 │  เว็บและ WebSocket     ผู้จัดการ worker     hook server (127.0.0.1)    event log        │
 │  (หน้าเว็บฝังในตัว)    floors, queue,       รับข่าวจาก agent ทุกตัว     events/*.jsonl   │
 │                        teams, board                                                    │
 └───────────────┬──────────────────────────────────────▲──────────────────────────────────┘
                 │ Unix socket                          │ hook (curl / helper / plugin)
                 ▼                                      │
        PTY host (process แยก) ──▶ claude / codex / agy / ... (หนึ่ง terminal ต่อ worker)
                                         │
                                         ▼
                              โฟลเดอร์โปรเจกต์ หรือ git worktree ของ worker
```

## ชิ้นส่วนหลักและเหตุผลที่มี

**Go binary ตัวเดียว** ทั้ง server หน้าเว็บ (build แล้วฝังอยู่ในไฟล์) และคำสั่งช่วยทั้งหมดอยู่ในไฟล์เดียว
ติดตั้งง่าย ไม่ต้องมี Node ตอนรัน และ copy ไป server ได้ทันที

**PTY host แยก process** terminal ของ worker ไม่ได้อยู่ใน office โดยตรง แต่อยู่ใน process เล็กๆ
ต่อหนึ่งชั้นที่คุยกับ office ผ่าน Unix socket ข้อดีคือ restart หรืออัปเกรด office ได้โดยที่ agent ยังทำงานต่อ
office ตัวใหม่มาเชื่อมกลับพร้อมภาพหน้าจอเดิม ถ้าไม่มี office กลับมาภายใน 30 นาที terminal จะถูกปิด

**Hook server** agent แต่ละตัวถูกตั้งให้ส่ง "ข่าว" กลับมาทุกครั้งที่เกิดอะไรขึ้น เช่น เริ่มใช้ tool, ขออนุญาต,
จบเทิร์น, สร้าง subagent ข่าวพวกนี้วิ่งไปที่ server ที่ฟังเฉพาะ `127.0.0.1` และต้องมี token ประจำ worker
นี่คือที่มาของสถานะ working / needs input / done และ feed ของแต่ละ worker แต่ละ CLI ส่งข่าวต่างกัน
(Claude Code ใช้ hooks, OpenCode ใช้ plugin, DeepSeek Harness ใช้ ACP) office มี adapter ต่อ CLI
แปลงทุกอย่างเป็นภาษาเดียวกัน

**Event log** ข่าวทุกชิ้นที่แปลงแล้วถูกต่อท้ายไฟล์ของ worker นั้น (`events/<worker>.jsonl` บรรทัดละเหตุการณ์)
เป็นแหล่งข้อมูลของหน้า replay, Agents, Spend, งบของทีม และ feed หลัง restart ความลับ (token, password,
API key) ถูกตัดออกก่อนเขียน และไม่เคยเก็บสิ่งที่พิมพ์ใน terminal

**WebSocket** ทุกหน้าที่เปิดอยู่รับการเปลี่ยนแปลงแบบ real-time จาก office ตัวเดียวกัน
คนหลายคนจึงเห็น worker ตัวเดียวกัน terminal เดียวกันได้พร้อมกัน

## ข้อมูลเก็บไว้ที่ไหน

```
~/agent-office/                          ← ที่ clone โปรเจกต์ใหม่ (<owner>/<repo>)
└── .agent-office/                       ← ข้อมูลของทั้ง office
    ├── floors.json                      ← รายชื่อชั้น
    ├── accounts.json, config.json       ← บัญชีและรหัสผ่าน
    ├── usage.json                       ← ค่าใช้จ่ายรายวันและงบ
    ├── chat.jsonl                       ← แชตในออฟฟิศ
    ├── workflows.json, schedules.json   ← workflow ของคุณ, งานตั้งเวลา
    ├── custom/                          ← rules/skills/MCP/plugins ของทั้งเครื่อง
    ├── learn/skills/                    ← skill ทุกเวอร์ชันที่ถูกเขียนใหม่
    ├── swarms/                          ← board ของทีม
    └── floors/<floor>/                  ← ข้อมูลของแต่ละชั้น
        ├── workers.json                 ← worker ที่จ้างไว้ (ฟื้นคืนหลัง restart)
        ├── events/<worker>.jsonl        ← event log
        ├── worktrees/                   ← git worktree ของ worker
        ├── queue.json, project-command.json
        ├── learn/cases.json             ← ความผิดพลาดที่จำไว้
        ├── guard.json, custom/          ← กฎและการปรับแต่งเฉพาะชั้น
        └── ...
```

ย้ายที่เก็บได้ด้วย `--home` ชั้นที่เพิ่มไว้นานแล้ว (ก่อนข้อมูลย้ายออกจากโปรเจกต์) ยังเก็บใน `.agent-office/`
ของโปรเจกต์นั้นเอง ข้อสำคัญคือ **office ไม่เขียนอะไรลงโปรเจกต์ของคุณ** นอกจากไฟล์ที่ worker แก้เอง
และไฟล์ทำงานของทีมที่ถูกใส่ใน git exclude ไว้แล้ว

## หนึ่งงานเดินทางยังไง

```
คุณพิมพ์งาน ──▶ office จ้าง worker ──▶ PTY host เปิด CLI ใน worktree ของ worker
                                              │
         ┌────────────── hook: prompt, tool.start, tool.end, permission ... ◀──┘
         ▼
 office อัปเดตสถานะ + เขียน event log + ส่งให้ทุกหน้าจอ
         │
         ├─ ถ้ารอคุณ ──▶ ไฟแดง / แบนเนอร์ / webhook / push มือถือ
         └─ ถ้าจบ ──▶ Changes window: diff, commit, เปิด PR
```

ต่อไป: [Worker หนึ่งตัวทำงานยังไง](04-workers.md)
