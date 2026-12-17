import './pairphone.css';
import { h, openModal } from './dom';

// Pair a phone: a 6-digit code, good once for 2 minutes, that signs the phone in as you at
// /login?pair (internal/auth/pair.go). Open the office's address over Tailscale on the phone, type
// the code, then add the 2D view to the Home Screen.

export function openPairPhone() {
  const code = h('div.pair-code', {}, '······');
  const left = h('div.pair-left', {}, 'Making a code…');
  const again = h('button.btn', { type: 'button' }, 'New code');
  const done = h('button.btn.primary', { type: 'button' }, 'Done');
  const link = `${location.origin}/login?next=/lite&pair`;
  const el = h(
    'div.modal.pairphone',
    { role: 'dialog', 'aria-label': 'Pair a phone' },
    h('header', {}, h('h2', {}, '📱 Pair a phone')),
    h(
      'div.body',
      {},
      code,
      left,
      h(
        'ol.pair-steps',
        {},
        h('li', {}, 'On the phone, open ', h('code', {}, link), '. From outside your network, use the address Tailscale gives this computer.'),
        h('li', {}, 'Type the code. It works once, within 2 minutes, and signs the phone in as you.'),
        h('li', {}, 'Add the page to the Home Screen to open the 2D view like an app.'),
      ),
    ),
    h('footer', {}, h('span.grow'), again, done),
  );
  let until = 0;
  let timer = 0;
  const tick = () => {
    const s = Math.max(0, Math.round((until - Date.now()) / 1000));
    left.textContent = s > 0 ? `Works for ${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')} more` : 'This code has run out: make a new one.';
    if (s <= 0) code.style.opacity = '.35';
  };
  const make = async () => {
    again.disabled = true;
    try {
      const res = await fetch('/api/pair', { method: 'POST' });
      const body = (await res.json().catch(() => ({}))) as { code?: string; until?: number; error?: string };
      if (!res.ok || !body.code) throw new Error(body.error ?? 'Could not make a code');
      code.textContent = body.code;
      code.style.opacity = '';
      until = body.until ?? Date.now() + 120_000;
      tick();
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
  void make();
}
