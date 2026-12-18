// The desktop app's window lets its pages use the microphone without WebKit asking (desktop/main.go),
// and macOS asks for Hive Deck once, but WebKit's Permissions API still answers 'prompt' each time
// the app starts. So a page remembers that the microphone worked, and Setup believes that in the app.

const KEY = 'hive-deck.mic.allowed';

/** Remembers whether the microphone just worked. */
export function micWorked(ok: boolean): void {
  try {
    if (ok) localStorage.setItem(KEY, '1');
    else localStorage.removeItem(KEY);
  } catch {
    // Storage off: Setup asks again, as before.
  }
}

/** Whether the microphone has worked in this app before. */
export function micWorkedBefore(): boolean {
  try {
    return localStorage.getItem(KEY) === '1';
  } catch {
    return false;
  }
}
