export {}; // a module, so its names don't clash with the other pages' scripts

const form = document.getElementById('form') as HTMLFormElement;
const nameRow = document.getElementById('name-row') as HTMLLabelElement;
const nameInput = document.getElementById('name') as HTMLInputElement;
const nameNote = document.getElementById('name-note') as HTMLParagraphElement;
const sub = document.getElementById('sub') as HTMLParagraphElement;
const input = document.getElementById('password') as HTMLInputElement;
const error = document.getElementById('error') as HTMLParagraphElement;
const submit = document.getElementById('submit') as HTMLButtonElement;

const NAME_KEY = 'agent-office.login-name';
/**
 * Where to go once in: the 2D view or a replay if that's where you were headed (see loginUrl in
 * net.ts, and replay.ts), else the office. Only those pages of the office's own, never another site.
 */
const ASKED = new URLSearchParams(location.search).get('next') ?? '';
const NEXT = /^\/(lite|replay|harness)(\?[^#\\]*)?$/.test(ASKED) ? ASKED : '/';

// A sign-in link from the office's terminal (/login#key=…): it works once, so take it out of the
// address bar and trade it for a session. The key is after the #, so it never reaches a server log.
const linkKey = new URLSearchParams(location.hash.slice(1)).get('key');
if (linkKey) {
  history.replaceState(null, '', location.pathname + location.search);
  void fetch('/api/link', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ key: linkKey }) })
    .then(async (res) => {
      if (res.ok) return location.replace(NEXT);
      error.textContent = ((await res.json().catch(() => ({}))) as { error?: string }).error ?? 'Could not sign in';
    })
    .catch(() => void (error.textContent = 'Server unreachable'));
}

// Ask for a name once people have accounts; it's optional while the shared password still works.
void fetch('/api/login', { cache: 'no-store' })
  .then((r) => r.json())
  .then(({ accounts, shared }: { accounts: boolean; shared: boolean }) => {
    if (!accounts && shared) return;
    nameRow.hidden = false;
    nameInput.required = !shared;
    nameNote.hidden = !shared;
    sub.textContent = shared ? 'Knock knock. Who is it?' : 'Knock knock. Who is it? Sign in with your own account.';
    try {
      nameInput.value = localStorage.getItem(NAME_KEY) ?? '';
    } catch {
      // storage blocked
    }
    (nameInput.value ? input : nameInput).focus();
  })
  .catch(() => {});

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  error.textContent = '';
  submit.disabled = true;
  const name = nameRow.hidden ? '' : nameInput.value.trim();
  try {
    const res = await fetch('/api/login', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ name, password: input.value }),
    });
    if (res.ok) {
      try {
        localStorage.setItem(NAME_KEY, name);
      } catch {
        // storage blocked
      }
      location.href = NEXT;
      return;
    }
    const body = await res.json().catch(() => ({}));
    error.textContent = body.error ?? 'Could not sign in';
    input.select();
  } catch {
    error.textContent = 'Server unreachable';
  } finally {
    submit.disabled = false;
  }
});

// Pairing with a 6-digit code made on a computer that's signed in: it signs this device in as the
// same person, once, within 2 minutes. /login?pair opens straight onto it (the code's window links there).
const pairForm = document.getElementById('pair-form') as HTMLFormElement;
const pairRow = document.getElementById('pair-row') as HTMLDivElement;
const pairCode = document.getElementById('pair-code') as HTMLInputElement;
const pairError = document.getElementById('pair-error') as HTMLParagraphElement;
const pairSubmit = document.getElementById('pair-submit') as HTMLButtonElement;
const showPair = () => {
  pairRow.hidden = false;
  (document.getElementById('pair-open') as HTMLElement).hidden = true;
  pairCode.focus();
};
document.getElementById('pair-show')!.addEventListener('click', (e) => (e.preventDefault(), showPair()));
if (new URLSearchParams(location.search).has('pair')) showPair();
// The Pair a phone window's QR code carries the code too (/login?next=/lite&pair#code=…), so the
// camera alone signs the phone in. After the #, it never reaches a server log; it's taken out of the
// address bar before it's used, so it isn't kept in the history either.
const qrCode = (new URLSearchParams(location.hash.slice(1)).get('code') ?? '').replace(/\D/g, '');
if (qrCode.length === 6) {
  history.replaceState(null, '', location.pathname + location.search);
  showPair();
  pairCode.value = qrCode;
  queueMicrotask(() => pairForm.requestSubmit());
}
pairForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  pairError.textContent = '';
  pairSubmit.disabled = true;
  try {
    const res = await fetch('/api/pair/use', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ code: pairCode.value.replace(/\D/g, '') }) });
    if (res.ok) return location.replace(NEXT);
    pairError.textContent = ((await res.json().catch(() => ({}))) as { error?: string }).error ?? 'Could not pair';
    pairCode.select();
  } catch {
    pairError.textContent = 'Server unreachable';
  } finally {
    pairSubmit.disabled = false;
  }
});
