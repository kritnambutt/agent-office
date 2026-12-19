// The workflow editor's Ask AI panel: a chat beside the diagram. Say what to change ("add a design
// step after the spec, and let me approve it") or what a new workflow is for, and a model rewrites the
// diagram (claude -p --model sonnet on the office machine, no API credits). Nothing is saved until you
// save it, and Undo takes it back.

import { h } from '../../ui/dom';

export interface ChatHooks {
  /** Sends ask; fresh: write a new workflow rather than change the one open. */
  send(ask: string, fresh: boolean): void;
  readOnly: boolean;
}

type Line = { who: 'you' | 'ai' | 'error'; text: string };

const TRIES = [
  'Add a design step after the spec, and let me approve it',
  'Run the code review as three checks at the same time: performance, security, practice',
  'If the final check fails, go back to Build',
  'Write a new workflow for editing YouTube videos: script, rough cut, captions, music',
];

/** What was said lately, for a follow-up to make sense ("no, make it three"). */
export function history(lines: Line[], max = 1500): string {
  let out = '';
  for (const l of [...lines].reverse()) {
    if (l.who === 'error') continue;
    const next = `${l.who === 'you' ? 'Person' : 'You'}: ${l.text}\n` + out;
    if (next.length > max) break;
    out = next;
  }
  return out;
}

export function chatPanel(hooks: ChatHooks) {
  const lines: Line[] = [];
  const log = h('div.fe-chat-log', { 'aria-live': 'polite' });
  const box = h('textarea.fe-input.fe-chat-box', { rows: 3, maxlength: 2000, disabled: hooks.readOnly, 'aria-label': 'Ask AI to change the workflow',
    placeholder: 'Ask for a change… (Enter to send, Shift+Enter for a new line)' }) as HTMLTextAreaElement;
  const fresh = h('input', { type: 'checkbox', disabled: hooks.readOnly }) as HTMLInputElement;
  const sendBtn = h('button.btn.primary', { type: 'button', disabled: hooks.readOnly, onclick: () => send() }, 'Send');
  const thinking = h('div.fe-msg.ai.busy', { hidden: true }, h('span.fe-dots', {}, h('i'), h('i'), h('i')), ' Changing the diagram…');
  let busy = false;

  function paint() {
    const empty = !lines.length
      ? h('div.fe-chat-empty', {},
          h('p', {}, hooks.readOnly ? 'Only admins can change workflows.' : 'Tell me what to change and I’ll redraw the diagram. You can still move and edit everything after, and Undo takes it back.'),
          ...(hooks.readOnly ? [] : TRIES.map((t) => h('button.fe-try', { type: 'button', onclick: () => ((box.value = t), box.focus()) }, t))))
      : '';
    log.replaceChildren(empty, ...lines.map((l) => h('div.fe-msg', { class: l.who }, l.text)), thinking);
    log.scrollTop = log.scrollHeight;
  }

  function setBusy(on: boolean) {
    busy = on;
    thinking.hidden = !on;
    sendBtn.toggleAttribute('disabled', on || hooks.readOnly);
    paint();
  }

  function send() {
    const ask = box.value.trim();
    if (!ask || busy) return box.focus();
    lines.push({ who: 'you', text: ask });
    box.value = '';
    setBusy(true);
    hooks.send(ask, fresh.checked);
    fresh.checked = false;
  }

  box.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      send();
    }
  });

  paint();
  const element = h('div.fe-chat', {}, log,
    h('div.fe-chat-input', {}, box, h('div.fe-chat-row', {}, h('label.fe-tick', { title: 'Writes a whole new workflow in place of the one open' }, fresh, 'Make a new one'), sendBtn)));
  return {
    element,
    lines: () => lines,
    reply(text: string) {
      lines.push({ who: 'ai', text: text || 'Done. Have a look at the diagram.' });
      setBusy(false);
    },
    fail(text: string) {
      if (!busy) return false;
      lines.push({ who: 'error', text });
      setBusy(false);
      return true;
    },
    busy: () => busy,
    focus: () => box.focus(),
  };
}
