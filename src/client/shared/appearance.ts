// Light or dark for the office's own pages (the 3D office's windows and HUD, the 2D view, replay,
// sign-in): the harness's Appearance (Settings › Appearance, harness/theme.ts), read from the same
// key, so the Agent Office open in a browser tab matches the app. A change in another tab, or in
// the computer's own light or dark, comes through at once.

const KEY = 'agent-office.harness-appearance';
const dark = matchMedia('(prefers-color-scheme: dark)');

function apply() {
  let pick: string | null = null;
  try {
    pick = localStorage.getItem(KEY);
  } catch {
    // storage blocked: the computer's own
  }
  document.documentElement.dataset.theme = pick === 'light' || pick === 'dark' ? pick : dark.matches ? 'dark' : 'light';
}

apply();
dark.addEventListener('change', apply);
addEventListener('storage', (e) => {
  if (e.key === KEY) apply();
});
