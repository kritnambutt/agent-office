# ใช้กับทีม เปิดให้คนอื่นเข้า และเรื่องความปลอดภัย

[← กลับสารบัญ](README.md)

## เรื่องแรกที่ต้องรู้

ใครก็ตามที่ sign in เข้า office ได้ สามารถสั่ง agent ให้รันคำสั่งในเครื่องนั้นได้ ในฐานะผู้ใช้ที่รัน office
ให้มองรหัสผ่าน บัญชี และลิงก์เชิญ **เหมือนสิทธิ์ SSH เข้าเครื่อง**

## ค่าตั้งต้นปลอดภัยไว้ก่อน

- office ฟังที่ `127.0.0.1` เท่านั้น เครื่องอื่นเข้าไม่ได้จนกว่าคุณจะเปิดเอง
- hook server ฟัง loopback อย่างเดียวและต้องมี token ประจำ worker
- worker ไม่ได้รับรหัสผ่านของ office
- ลิงก์ sign in ที่ terminal พิมพ์ให้ใช้ได้ครั้งเดียว

## เปิดให้คนอื่นเข้า

| ทาง | ใช้เมื่อ |
| --- | --- |
| Tailscale | เข้าจากมือถือหรือเครื่องตัวเองนอกบ้าน ง่ายที่สุด |
| `deploy/provision.sh` บน Ubuntu/Debian | มี server ของตัวเอง (อยู่หลัง SSH, Caddy หรือ Tailscale Serve) |
| `deploy/railway.sh`, `fly.sh`, `dokploy.sh`, `coolify.sh` | ใช้บริการ PaaS |
| `deploy/aws.sh`, `deploy/azure.sh` | cloud ใหญ่ |

ทุกทางควรใช้ HTTPS และรหัสผ่านที่แข็งแรง ถ้าอยู่หลัง proxy ให้ใช้ `--trust-proxy`

`agent-office tunnel` บนเครื่องของคุณ เปิด dev server ที่ worker รันบน server ให้เข้าได้ที่ `localhost`
port เดียวกันบนเครื่องคุณ

## บัญชีของแต่ละคน

- **☰ › 🔑 Accounts** หรือ `agent-office accounts invite <ชื่อ>` เชิญคนเข้ามาพร้อมบัญชีของตัวเอง
- แต่ละคน sign in Claude และ GitHub ของตัวเอง worker ที่เขาจ้างใช้บัญชีของเขา commit และ PR เป็นชื่อเขา
- ข้อควรรู้: worker ทุกตัวรันเป็น OS user เดียวกัน คนหนึ่งจึงอาจอ่านโฟลเดอร์ของอีกคนได้
  บัญชีแยกช่วยแยกงานและโควตา แต่ไม่ได้กันความลับระหว่างเพื่อนร่วมทีม

## API และงานตั้งเวลา

ตั้ง `AGENT_OFFICE_API_TOKEN` แล้ว script อื่นเรียก `/api/v1/` ได้: ดูชั้นและ worker, จ้าง worker พร้อมงาน,
ส่งข้อความหา worker และตั้ง cron ให้จ้าง worker ตามเวลา เช่น "คัด issue ใหม่ทุก 9 โมงวันทำงาน"

```sh
curl -H "Authorization: Bearer $AGENT_OFFICE_API_TOKEN" http://localhost:4600/api/v1/workers
```

token นี้มีสิทธิ์เท่ากับ office ทั้งตัว เก็บให้ดีเหมือนรหัสผ่าน รายละเอียดใน [office-api.md](../office-api.md)

## แจ้งเตือน

- `--webhook <url>` ส่งไป Slack หรือ Discord เมื่อ worker ถูกจ้าง เสร็จ รอคุณ หรือออก
- push notification บนมือถือ เมื่อเปิด 🔔 ใน `/lite`

[← กลับสารบัญ](README.md)
