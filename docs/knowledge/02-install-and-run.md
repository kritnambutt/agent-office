# ติดตั้ง รัน และอัปเดต

[← กลับสารบัญ](README.md)

Hive Deck ใช้ข้อมูลเดิมใน `.agent-office` และตัวแปร `AGENT_OFFICE_*` ได้เลย โดยไม่ต้องย้ายไฟล์

## สิ่งที่ต้องมี

- **agent CLI อย่างน้อยหนึ่งตัว** ในบัญชีผู้ใช้เดียวกับที่รัน office เช่น `claude`, `codex`, `agy` แล้ว sign in จาก **Settings › Sign-ins** ในแอป (กดปุ่ม Sign in ของแต่ละตัว มันเปิดหน้า login ของเจ้านั้นใน browser แล้วเด้งกลับมาแอปเอง)
- **git** และ **GitHub CLI** (`gh auth login`) ถ้าจะ clone repo หรือดู issue/PR
- ถ้ารันจาก source: **Go 1.26+**, **Node.js 20+** (ใช้แค่ build หน้าเว็บ ไม่ได้ใช้รัน office) และ **make**
  ส่วน pnpm นั้น `make setup` ติดตั้งให้เอง

แอปเดสก์ท็อปมีทั้ง **macOS, Windows และ Linux** ส่วน office แบบรันใน terminal (`install.sh`) มีบน macOS และ Linux

## ทางที่ 1: ดาวน์โหลดแอปเดสก์ท็อป (ง่ายที่สุด)

| | ดาวน์โหลด |
| --- | --- |
| **macOS** | [Apple silicon (.dmg)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-darwin-arm64.dmg) · [Intel (.dmg)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-darwin-amd64.dmg) |
| **Windows** | [x64 ตัวติดตั้ง (.exe)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-Setup-windows-amd64.exe) · [Arm ตัวติดตั้ง (.exe)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-Setup-windows-arm64.exe) |
| **Linux** | [x64 (.tar.gz)](https://github.com/kritnambutt/hive-deck/releases/latest/download/hive-deck-desktop-linux-amd64.tar.gz) · [Arm (.tar.gz)](https://github.com/kritnambutt/hive-deck/releases/latest/download/hive-deck-desktop-linux-arm64.tar.gz) |

ลิงก์พวกนี้ชี้ไปที่ release ล่าสุดเสมอ แต่ละไฟล์คือแอปทั้งตัวที่มี office อยู่ข้างใน ไม่ต้องลง Go, Node หรือพิมพ์คำสั่งอะไร

- **macOS:** เปิดไฟล์ `.dmg` แล้วลาก **Hive Deck** ไปที่ Applications ยังไม่ได้ notarize เลยครั้งแรก macOS จะบอกว่าตรวจไม่ได้
  ให้เปิดจาก **System Settings › Privacy & Security › Open Anyway** หรือติดตั้งผ่าน Terminal แทนแล้วจะไม่เจอคำเตือนนี้:

  ```bash
  # curl: ลงแอปตัวล่าสุดใน /Applications ตรวจกับ SHA256SUMS แล้วเปิดให้
  curl -fsSL https://raw.githubusercontent.com/kritnambutt/hive-deck/main/install-app.sh | bash

  # หรือ Homebrew (repo นี้เป็น tap ของตัวเอง)
  brew tap kritnambutt/hive-deck https://github.com/kritnambutt/hive-deck
  brew install --cask kritnambutt/hive-deck/hive-deck
  ```

  ที่เปิดได้เลยเพราะ macOS ตรวจกับ Apple เฉพาะไฟล์ที่ติดป้าย quarantine ซึ่งเบราว์เซอร์ติดให้ทุกไฟล์ที่โหลด
  curl ไม่ติดป้ายนี้ ส่วน cask ลบป้ายให้หลังติดตั้ง ถ้าลงจาก `.dmg` ไปแล้วเปิดไม่ได้ ให้รัน
  `xattr -dr com.apple.quarantine "/Applications/Hive Deck.app"`
- **Windows:** ดับเบิลคลิกตัวติดตั้ง (ไม่ต้องใช้สิทธิ์ admin) ยังไม่ได้ sign เลย SmartScreen อาจถามก่อน ให้กด **More info › Run anyway**
  ตัว Windows เพิ่งทำใหม่ ทดสอบน้อยกว่า macOS กับ Linux
- **Linux:** แตกไฟล์แล้วรัน `hive-deck-desktop` ต้องมี GTK 4 และ WebKitGTK 6 (`sudo apt install libgtk-4-1 libwebkitgtk-6.0-4` บน Ubuntu 24.04)

แอปเปิด harness ในหน้าต่างและรัน office ให้ข้างหลัง มันอ่าน `PATH` จาก shell ของคุณ (จึงหา `claude`, `gh` ฯลฯ เจอ
แม้เปิดจาก Dock) ถ้า office ล้มมันเปิดใหม่ให้ และปิดแอปคือหยุด office ด้วย

## ทางที่ 2: รันจาก source

```bash
git clone https://github.com/kritnambutt/hive-deck && cd hive-deck
make setup    # ครั้งแรก: เช็ก Node, Go, git, gh และ agent CLI แล้วติดตั้งและ build
make start    # เปิด office และเปิดเบราว์เซอร์ให้ sign in อัตโนมัติ
make desktop  # หรือ build แอปเดสก์ท็อปเอง: dist/go/hive-deck-desktop
```

ตัวเลือกที่ใช้บ่อย

```bash
make start ARGS="~/code/my-project"     # ใช้โปรเจกต์นี้เป็นชั้นแรก
make start ARGS="--agent codex"         # CLI ตั้งต้นของ worker
make start ARGS="--port 4700 --no-open" # เปลี่ยน port และไม่เปิดเบราว์เซอร์ให้
```

`make start` build ใหม่ให้เองเมื่อโค้ดเปลี่ยน ดังนั้นการอัปเดตคือ `git pull` แล้ว `make start`
แอปที่ build เองจาก source ไม่อัปเดตตัวเอง ให้ `git pull` แล้ว `make desktop` ใหม่

## ทางที่ 3: install.sh (office อย่างเดียว สำหรับ server หรือ terminal)

ติดตั้ง office เป็น binary ตัวเดียวบน macOS หรือ Linux ด้วยบรรทัดเดียว ไม่ต้องลง Go หรือ Node

```bash
curl -fsSL https://raw.githubusercontent.com/kritnambutt/hive-deck/main/install.sh | bash
```

มันวาง binary ไว้ใน `~/.local/share/agent-office` และติดตั้งทั้งคำสั่ง `hive-deck` กับ `agent-office` ใน `~/.local/bin`
อัปเดตด้วยการรันบรรทัดเดิมอีกครั้ง

## เริ่มใช้งานครั้งแรก

ถ้ายังขาดของที่ฟีเจอร์ต้องใช้ (Whisper สำหรับพูดแทนพิมพ์, yt-dlp, gallery-dl, ffmpeg สำหรับดาวน์โหลด, สิทธิ์ของ macOS)
harness จะเปิดหน้า **Setup** ให้เอง กด **Install everything missing** แล้วรอดูแถบ progress ได้เลย ไม่ต้องเปิด terminal
เปิดดูทีหลังได้ที่ **Settings › Setup** หรือใช้ `agent-office deps` จาก terminal ก็ได้

1. ครั้งแรกที่ยังไม่มีโปรเจกต์ office เปิดในออฟฟิศ 3D ที่ลิฟต์ (ใน harness กดลิงก์ **Agent Office (3D)** ด้านล่างซ้าย) กด **📂 Choose folders** แล้วติ๊กโปรเจกต์ที่มีอยู่ในเครื่อง (กี่อันก็ได้)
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
| แอปเดสก์ท็อปที่ดาวน์โหลดมา | อัปเดตตัวเอง: เช็ก release ใหม่ตอนเปิดแอปและทุก 6 ชั่วโมง (หรือกด **Check for Updates…** ในเมนู) ถ้ามี จะขึ้นหน้าต่างอัปเดต ดาวน์โหลด ตรวจกับ `SHA256SUMS` แล้วให้กด restart เข้ารุ่นใหม่ worker ทำงานต่อได้ |
| แอปเดสก์ท็อปที่ build เอง | `git pull` แล้ว `make desktop` ใหม่ |

**release เกิดขึ้นเมื่อไร** การ push ขึ้น `main` ไม่ได้สร้าง release สิ่งเดียวที่สร้าง release คือการ push tag
`v*` ที่ตรงกับเวอร์ชันใน `package.json` (ตอนนี้ใช้เลข `0.0.x` แล้วค่อยเป็น `0.1` เมื่อพร้อม) แล้ว GitHub Actions
รัน check ทั้งหมด build office สำหรับ macOS/Linux และ build แอปเดสก์ท็อปทั้ง macOS, Windows, Linux
บนเครื่องของแต่ละระบบ แล้วเผยแพร่ทุกไฟล์พร้อม `SHA256SUMS` เป็น GitHub release

```
push tag v0.0.1 ──▶ GitHub Actions: typecheck, test, Go checks, make release
                        ├─▶ office tarballs (macOS/Linux) ──▶ install.sh
                        ├─▶ แอปเดสก์ท็อป: .dmg (macOS), Setup.exe (Windows), .tar.gz (Linux) ──▶ ลิงก์ดาวน์โหลด
                        └─▶ SHA256SUMS ──▶ แอปที่ติดตั้งแล้วใช้ตรวจตอนอัปเดตตัวเอง
```

ต่อไป: [หลักการทำงานภาพรวม](03-how-it-works.md)
