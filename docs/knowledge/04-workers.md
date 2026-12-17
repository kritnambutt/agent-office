# Worker หนึ่งตัวทำงานยังไง

[← กลับสารบัญ](README.md)

## จ้าง (hire)

เมื่อคุณสั่งงาน office ทำตามนี้

1. **เช็ก CLI** ว่าติดตั้งและ sign in แล้ว ถ้า CLI บอกว่ายังไม่ sign in จะไม่จ้างและบอกคำสั่งที่ต้องรัน
   (ปิดการเช็กได้ด้วย `AGENT_OFFICE_LOGIN_CHECK=off`)
2. **เตรียมที่ทำงาน** ถ้าเลือก worktree ของตัวเอง office `git fetch` branch ล่าสุดจาก origin แล้วสร้าง
   worktree บน branch `office/<ชื่อ>` จึงได้โค้ดที่รวม PR ล่าสุดแล้วเสมอ และไม่ไปยุ่งกับ checkout หลักของคุณ
3. **ประกอบชุดของ worker** รวม rules, skills, MCP server และ hooks (ของ office เอง + ของเครื่อง + ของชั้น)
   ไว้ในโฟลเดอร์ชั่วคราว แล้วส่งให้ CLI ในรูปที่ CLI นั้นรับได้ เฉพาะ session นี้
4. **เปิด CLI ใน PTY host** พร้อมตั้ง hook ให้ส่งข่าวกลับ office และใส่คำสั่งช่วยของ office ไว้หน้าสุดใน `PATH`
5. **บันทึก** worker ลง `workers.json` และเขียน `hire` เป็นเหตุการณ์แรกใน event log

## ระหว่างทำงาน

สถานะของ worker มาจากข่าวที่ CLI ส่ง ไม่ได้มาจากการเดา

| สถานะ | มาจาก |
| --- | --- |
| working | มี prompt เข้าไปหรือมี tool กำลังรัน |
| needs input | CLI ขออนุญาต หรือถามคำถาม |
| done / ready | จบเทิร์นแล้ว |
| asleep | session จบแล้ว ปลุกต่อได้ด้วย resume |

ข้อจำกัดที่ควรรู้: CLI บางตัวไม่มี hook ตอนขออนุญาต (Antigravity, Cursor) ช่วงที่มันรอคุณตอบใน terminal
office จะยังเห็นเป็น working

**subagent** เมื่อ agent แตกงานย่อย (เช่น `Explore`, `Plan`) office เห็นจากข่าว subagent start/stop
แสดงเป็นคนตัวเล็กยืนหลังเก้าอี้ในออฟฟิศ 3D และใน feed ของ worker

**ค่าใช้จ่าย** สำหรับ Claude Code office อ่าน transcript ของ session (ซึ่งมี token usage ทุกข้อความ)
แล้วคิดราคาจากตารางของตัวเอง Codex อ่านจาก rollout CLI อื่นบางตัวรายงานเอง Antigravity ยังไม่มีข้อมูลนี้

## คำสั่งช่วยที่ worker ใช้ได้

office วางคำสั่งพวกนี้ไว้ใน `PATH` ของ worker ทุกตัว (และเป็น MCP server สำหรับ CLI ที่รองรับ)

| คำสั่ง | ใช้ทำอะไร |
| --- | --- |
| `office-workers` | ดู จ้าง ส่งข้อความ และส่งกลับบ้าน worker ตัวอื่นในชั้นเดียวกัน |
| `office-project` | ส่งแผนหรือรายงาน (handoff) ในงานทีม |
| `office-board` | อ่าน โพสต์ และรอ `@mention` บน board ของทีม |
| `office-code` | อ่านโค้ดแบบประหยัด: outline, ฟังก์ชันเดียว, references, rename |
| `squeeze` | ย่อ output ของ test/build/git ก่อนเข้า context |

## จบงาน

- **Changes** (ปุ่ม C หรือในหน้า session): ดู diff, commit, ทิ้งการแก้ หรือเปิด PR
- **ส่งกลับบ้าน**: เลือกว่าจะเก็บ worktree และ branch ไว้ ลบ worktree หรือลบทั้งคู่ office เตือนก่อน
  ถ้ามีงานที่ยังไม่ commit หรือ commit ที่ยังไม่ push
- **กลับบ้านเองเมื่อ PR merge**: เปิดได้ใน Settings แล้ว worker ที่ PR merge แล้วจะออกเอง
- `agent-office prune` เก็บกวาด worktree ที่ไม่มีใครใช้แล้ว โดยไม่แตะอันที่ยังมีงานค้าง

## Restart แล้วเกิดอะไรขึ้น

terminal ยังรันอยู่ใน PTY host office ตัวใหม่อ่าน `workers.json` เชื่อม terminal กลับ และสร้าง feed ใหม่จาก
event log ถ้า worktree ของ worker หายไป office จะทำเครื่องหมาย lost และสร้างคืนจาก branch ได้

ต่อไป: [ทีม swarm และ workflow](05-teams-and-swarms.md)
