// Plain labels: the office's windows and HUD are written with an emoji in front of most buttons and
// titles ("🛗 Add floor", "Enter the office 🚪"). Outside the 3D scene the look is a plain work
// tool's, so under the roots given here those go without the emoji in front or behind. An emoji on
// its own (an icon button) stays.

const EMOJI = /^(\p{Extended_Pictographic}|[\u2300-\u23ff\u2600-\u27bf])[\uFE0F\u200D\p{Extended_Pictographic}]*\s+(?=\S)/u;
const TRAILING = /(?<=\S)\s+(\p{Extended_Pictographic}|[\u2300-\u23ff\u2600-\u27bf])[\uFE0F\u200D\p{Extended_Pictographic}]*$/u;
const LABELS = 'button, .btn, header h2, h2, h3, h4, label, summary, .menu-sec, [class*="title"], [class*="-name"], th';

function strip(el: Element) {
  const first = el.firstChild;
  if (first?.nodeType === Node.TEXT_NODE && EMOJI.test(first.textContent ?? '')) first.textContent = first.textContent!.replace(EMOJI, '');
  const last = el.lastChild;
  if (last?.nodeType === Node.TEXT_NODE && TRAILING.test(last.textContent ?? '')) last.textContent = last.textContent!.replace(TRAILING, '');
}

function plain(root: Node) {
  if (!(root instanceof Element)) return;
  if (root.matches(LABELS)) strip(root);
  for (const el of root.querySelectorAll(LABELS)) strip(el);
}

/** Keeps every label under these roots plain, now and as windows open and change. */
export function plainLabels(...roots: (Element | null)[]) {
  for (const root of roots) {
    if (!root) continue;
    plain(root);
    new MutationObserver((list) => {
      for (const m of list) {
        if (m.type === 'characterData') {
          const el = m.target.parentElement;
          if (el?.matches(LABELS)) strip(el);
        } else m.addedNodes.forEach(plain);
        if (m.type === 'childList' && m.target instanceof Element && m.target.matches(LABELS)) strip(m.target);
      }
    }).observe(root, { childList: true, subtree: true, characterData: true });
  }
}
