# ติดตั้ง รัน และอัปเดต

[← กลับสารบัญ](README.md)

## สิ่งที่ต้องมี

- **agent CLI อย่างน้อยหนึ่งตัว** ที่ sign in แล้ว ในบัญชีผู้ใช้เดียวกับที่รัน office เช่น `claude`, `codex`, `agy`
- **git** และ **GitHub CLI** (`gh auth login`) ถ้าจะ clone repo หรือดู issue/PR
- ถ้ารันจาก source: **Go 1.26+**, **Node.js 20+** (ใช้แค่ build หน้าเว็บ ไม่ได้ใช้รัน office) และ **make**
  ส่วน pnpm นั้น `make setup` ติดตั้งให้เอง

Office รันบน **macOS และ Linux** บน Windows ให้ใช้ผ่าน WSL

## ทางที่ 1: รันจาก source (ทางหลักตอนนี้)

```bash
git clone https://github.com/kritnambutt/agent-office && cd agent-office
make setup    # ครั้งแรก: เช็ก Node, Go, git, gh และ agent CLI แล้วติดตั้งและ build
make start    # เปิด office และเปิดเบราว์เซอร์ให้ sign in อัตโนมัติ
```

ตัวเลือกที่ใช้บ่อย

```bash
make start ARGS="~/code/my-project"     # ใช้โปรเจกต์นี้เป็นชั้นแรก
make start ARGS="--agent codex"         # CLI ตั้งต้นของ worker
make start ARGS="--port 4700 --no-open" # เปลี่ยน port และไม่เปิดเบราว์เซอร์ให้
```

`make start` build ใหม่ให้เองเมื่อโค้ดเปลี่ยน ดังนั้นการอัปเดตคือ `git pull` แล้ว `make start`

## ทางที่ 2: install.sh (เมื่อมี release แล้ว)

ยังไม่มี release ในตอนนี้ เมื่อมีการติด tag เวอร์ชัน (เช่น `v0.1.0`) ระบบ CI จะ build ไฟล์ binary ตัวเดียวให้
macOS และ Linux แล้วติดตั้งได้ด้วยบรรทัดเดียว ไม่ต้องลง Go หรือ Node

```bash
curl -fsSL https://raw.githubusercontent.com/kritnambutt/agent-office/main/install.sh | bash
```

มันวาง binary ไว้ใน `~/.local/share/agent-office` และคำสั่ง `agent-office` ใน `~/.local/bin`
อัปเดตด้วยการรันบรรทัดเดิมอีกครั้ง

## ทางที่ 3: แอปเดสก์ท็อป

```bash
make desktop
dist/go/agent-office-desktop
```

แอปคือหน้าต่างที่เปิด harness และรัน office ให้ข้างหลัง มันอ่าน `PATH` จาก shell ของคุณ (จึงหา `claude`,
`gh` ฯลฯ เจอ แม้เปิดจาก Dock) ถ้า office ล้มมันเปิดใหม่ให้ และปิดแอปคือหยุด office ด้วย

ตอนนี้ต้อง build บนเครื่องที่จะใช้เอง ยังไม่มีไฟล์ `.app` ที่ sign แล้ว ไม่มีตัวติดตั้งบน Windows
และแอปยังไม่อัปเดตตัวเอง (ดูหัวข้ออัปเดตด้านล่าง) บน Linux ต้องมี GTK 4 และ WebKitGTK 6

ตัวติดตั้งสำเร็จรูปสำหรับ **macOS และ Windows** (ไฟล์ `.dmg` และตัวติดตั้งที่ดับเบิลคลิกได้) ที่อัปเดตตัวเองได้
กำลังทำอยู่ เมื่อเสร็จหน้านี้จะบอกวิธีติดตั้งแบบนั้นแทน ระหว่างนี้บน Windows ให้รันจาก source ใน WSL แล้วเปิดในเบราว์เซอร์

## เริ่มใช้งานครั้งแรก

1. ครั้งแรกที่ยังไม่มีโปรเจกต์ office เปิดในออฟฟิศ 3D ที่ลิฟต์ (ใน harness กดลิงก์ **3D office** ด้านล่างซ้าย) กด **📂 Choose folders** แล้วติ๊กโปรเจกต์ที่มีอยู่ในเครื่อง (กี่อันก็ได้)
   แต่ละอันกลายเป็นหนึ่งชั้นโดยไม่ย้ายหรือ clone อะไร หรือเลือก repo จาก GitHub ให้ office clone ให้
2. ใน harness: พิมพ์งานในช่อง เลือก CLI แล้วกดเริ่ม
   ในออฟฟิศ 3D: เดินไปโต๊ะว่างแล้วกด **E**
3. ทุกครั้งที่ worker รอคุณ จะขึ้นเป็นอันดับแรกในรายการ

terminal ที่รัน office พิมพ์รหัสผ่านไว้ให้ ใช้ sign in จากเบราว์เซอร์อื่นหรือเครื่องอื่นได้

## มือถือ

เปิด `/lite` บนมือถือ (จากนอกบ้านใช้ที่อยู่ของ Tailscale) แล้วใช้ **🔑 Pair a phone** ในเครื่องคอมเพื่อได้รหัส 6 หลัก
ที่ใช้ได้ครั้งเดียวภายใน 2 นาที กด Add to Home Screen แล้วแตะ 🔔 เพื่อรับ push notification

## การอัปเดตทำงานยังไง

| ติดตั้งแบบไหน | อัปเดตยังไง |
| --- | --- |
| clone จาก source | `git pull` แล้ว `make start` (build ใหม่ให้เองเมื่อโค้ดเปลี่ยน) |
| `install.sh` | รันบรรทัด curl เดิมอีกครั้ง มันดึง release ล่าสุดมาวางคู่กับเวอร์ชันเก่า |
| server ที่ตั้งด้วย `deploy/provision.sh` หรือ `deploy/aws.sh` | office เช็ก upstream ทุก 15 นาที ถ้ามี commit ใหม่จะขึ้นปุ่มอัปเกรดใน UI กดแล้วมัน build เวอร์ชันใหม่ข้างๆ ตัวที่รันอยู่ สลับเข้าไป แล้ว restart โดย worker ทำงานต่อได้ |
| แอปเดสก์ท็อป | ยังไม่มีอัปเดตอัตโนมัติ build ใหม่เองด้วย `make desktop` |

**release เกิดขึ้นเมื่อไร** การ push ขึ้น `main` ไม่ได้สร้าง release สิ่งเดียวที่สร้าง release คือการ push tag
`v*` ที่ตรงกับเวอร์ชันใน `package.json` แล้ว GitHub Actions รัน check ทั้งหมด build ไฟล์ 4 ไฟล์ (macOS/Linux,
arm64/x86-64) พร้อม `SHA256SUMS` และเผยแพร่เป็น GitHub release ซึ่งเป็นสิ่งที่ `install.sh` ดาวน์โหลด

```
push tag v0.1.0 ──▶ GitHub Actions: typecheck, test, build, Go checks
                        └─▶ make release ──▶ GitHub Release (4 tarballs + SHA256SUMS)
                                                  └─▶ install.sh ดาวน์โหลดตัวที่ตรงกับเครื่อง
```

ต่อไป: [หลักการทำงานภาพรวม](03-how-it-works.md)
