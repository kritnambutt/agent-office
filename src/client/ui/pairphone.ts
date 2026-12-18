import './pairphone.css';
import { renderSVG } from 'uqr';
import { h, openModal } from './dom';
import { pairLink, phoneBase, type PhoneStatus } from './pairlink';

// Pair a phone: a QR code the phone's camera opens, which signs the phone in as you and lands on the
// 2D view, ready to add to the Home Screen. It carries a 6-digit code, good once for 2 minutes
// (internal/auth/pair.go), and the office's https address on this computer's Tailscale network
// (internal/phone): the window puts the office there with one button when it isn't yet.

const TAILSCALE_DOWNLOAD = 'https://tailscale.com/download';

export function openPairPhone() {
  const qr = h('div.pair-qr', { 'aria-label': 'QR code for the phone' });
  const code = h('div.pair-code', {}, '······');
  const left = h('div.pair-left', {}, 'Making a code…');
  const where = h('div.pair-where');
  const steps = h('ol.pair-steps');
  const again = h('button.btn', { type: 'button' }, 'New code');
  const done = h('button.btn.primary', { type: 'button' }, 'Done');
  const el = h(
    'div.modal.pairphone',
    { role: 'dialog', 'aria-label': 'Pair a phone' },
    h('header', {}, h('h2', {}, '📱 Pair a phone')),
    h('div.body', {}, qr, code, left, where, steps),
    h('footer', {}, h('span.grow'), again, done),
  );

  let status: PhoneStatus | null = null;
  let current = '';
  let until = 0;
  let timer = 0;
  let busy = false;

  const base = () => phoneBase(status, location.origin);

  // The QR code and the steps, for where the office is now.
  const draw = () => {
    const at = base();
    qr.replaceChildren();
    qr.hidden = !at || !current;
    if (at && current) qr.innerHTML = renderSVG(pairLink(at, current), { ecc: 'M', border: 2, pixelSize: 6 });
    drawWhere(at);
    const link = pairLink(at || location.origin);
    steps.replaceChildren(
      ...(at
        ? [
            h('li', {}, 'Point the iPhone camera at the code and tap the link. It signs the phone in as you, once, within 2 minutes.'),
            h('li', {}, 'In Safari: Share → ', h('b', {}, 'Add to Home Screen'), '. Open Hive Deck from there, and tap 🔔 to get a notification when an agent needs you.'),
            h('li', {}, 'No camera? Open ', h('code', {}, link), ' and type the code.'),
          ]
        : [h('li', {}, 'The QR code shows here once the office is on your Tailscale network. Scanning it signs the iPhone in and opens Hive Deck.')]),
    );
  };

  // Where the office is for a phone, and the button that puts it on Tailscale.
  const drawWhere = (at: string) => {
    const s = status;
    const items: (HTMLElement | string)[] = [];
    const button = (label: string, on: boolean) => {
      const b = h('button.btn', { type: 'button' }, label);
      b.disabled = busy;
      b.addEventListener('click', () => void setServe(on));
      return b;
    };
    const check = () => {
      const b = h('button.btn', { type: 'button' }, 'Check again');
      b.addEventListener('click', () => void loadStatus());
      return b;
    };
    if (!s) items.push('Looking for Tailscale…');
    else if (s.state === 'server') items.push(`On your Tailscale network at ${s.host}. The phone needs the Tailscale app, signed in to the same network.`);
    else if (s.state === 'on') items.push(`On your Tailscale network at ${s.host}. Keep the Tailscale app on, on the iPhone. `, button('Take it off', false));
    else if (s.state === 'missing')
      items.push(
        'To reach this computer from anywhere, install Tailscale (free) on it and on the iPhone, and sign in to both with the same account: ',
        h('a', { href: TAILSCALE_DOWNLOAD, target: '_blank', rel: 'noopener' }, 'tailscale.com/download'),
        ' ',
        check(),
      );
    else if (s.state === 'stopped') items.push('Tailscale is installed but not connected. Open it on this computer and connect. ', check());
    else items.push(`Put the office on your Tailscale network at https://${s.host}, so the iPhone can open it from anywhere with the Tailscale app on. `, button(busy ? 'Working…' : 'Put it on Tailscale', true));
    if (s?.enable)
      items.push(
        h('p.pair-note', {}, 'Tailscale needs HTTPS turned on for your network, once: ', h('a', { href: s.enable, target: '_blank', rel: 'noopener' }, 'turn it on'), ', then press the button again.'),
      );
    if (s?.error) items.push(h('p.pair-note.error', {}, s.error));
    where.replaceChildren(...items);
  };

  const loadStatus = async () => {
    try {
      const res = await fetch('/api/phone', { cache: 'no-store', signal: AbortSignal.timeout(30_000) });
      status = res.ok ? ((await res.json()) as PhoneStatus) : null;
    } catch {
      status = null;
    }
    draw();
  };

  const setServe = async (on: boolean) => {
    busy = true;
    draw();
    try {
      // Never wait forever: the office gives up on Tailscale well before this.
      const res = await fetch('/api/phone', {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ on }),
        signal: AbortSignal.timeout(45_000),
      });
      const body = (await res.json().catch(() => ({}))) as PhoneStatus & { error?: string };
      status = res.ok ? body : { ...(status ?? { state: 'off' }), error: body.error ?? 'Could not change Tailscale' };
    } catch (e) {
      const late = (e as Error).name === 'TimeoutError';
      status = { ...(status ?? { state: 'off' }), error: late ? 'Tailscale didn’t answer. Check the Tailscale app on this computer is connected, then try again.' : 'Server unreachable' };
    } finally {
      busy = false;
      draw();
    }
  };

  const tick = () => {
    const s = Math.max(0, Math.round((until - Date.now()) / 1000));
    left.textContent = s > 0 ? `Works for ${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')} more` : 'This code has run out: make a new one.';
    const gone = s <= 0;
    code.style.opacity = gone ? '.35' : '';
    qr.style.opacity = gone ? '.15' : '';
  };

  const make = async () => {
    again.disabled = true;
    try {
      const res = await fetch('/api/pair', { method: 'POST' });
      const body = (await res.json().catch(() => ({}))) as { code?: string; until?: number; error?: string };
      if (!res.ok || !body.code) throw new Error(body.error ?? 'Could not make a code');
      current = body.code;
      code.textContent = body.code;
      until = body.until ?? Date.now() + 120_000;
      tick();
      draw();
    } catch (e) {
      left.textContent = (e as Error).message;
    } finally {
      again.disabled = false;
    }
  };

  const modal = openModal(el, { onClose: () => clearInterval(timer) });
  timer = window.setInterval(tick, 1000);
  again.addEventListener('click', () => void make());
  done.addEventListener('click', () => modal.close());
  draw();
  void loadStatus();
  void make();
}
