// The guided tour in English (see steps.ts for what each step points at, and copy-th.ts for Thai).
// A key named here is a real one: change a control, and its step changes with it.

import type { TourCopy } from './steps';

export const EN: TourCopy = {
  ui: {
    name: 'Guided tour',
    back: 'Back',
    next: 'Next',
    done: 'Start working',
    skip: 'Skip the tour',
    count: (i, n) => `${i} of ${n}`,
    replay: 'Take the tour again any time: ☰ menu → 🧭 Guided tour',
    doing: '🧭 taking the tour',
  },
  steps: {
    welcome: {
      title: 'Welcome to Agent Office',
      body: [
        'This is where your coding agents work. Every agent you start here is a person at a desk, and you can see what it is doing while it does it.',
        '**You start the agents from here.** The office runs the real CLI on this machine (Claude Code, Codex or Antigravity), one terminal per worker, inside the project’s folder. You don’t need a terminal of your own.',
        'A session you start yourself, in your own terminal or in the Claude desktop app, doesn’t show up here. Only workers hired in the office do.',
        'The tour takes about two minutes. **→** goes on, **←** goes back and **Esc** closes it.',
      ],
    },
    move: {
      title: 'Getting around',
      body: ['Walk up to something and the bar at the bottom of the screen says what it is and which keys work there. When in doubt, read that bar.'],
      keys: [
        ['W A S D', 'Walk. Hold **Shift** to run, **Space** jumps'],
        ['Mouse', 'Look around. Click the office to capture the mouse, **Esc** lets it go'],
        ['E', 'Use whatever you are facing: a desk, a board, the elevator, a couch'],
        ['Click', 'The same as **E**, on the thing you click'],
      ],
    },
    floors: {
      title: 'Every project is a floor',
      body: ['The name in the top left corner is the project you are in. Each project is a floor of the building, with workers, boards and a chat of its own.'],
      keys: [
        ['Click the name', 'Lists the floors. Pick one to go there, or add another project'],
        ['🛗 then E', 'The elevator on the wall shows the same list. **📂 Choose folders** turns projects already on this machine into floors: nothing is cloned or moved'],
      ],
    },
    hire: {
      title: 'Hire a worker',
      body: ['An empty desk has a **+** floating over it. Hiring a worker there starts a real agent session in this project’s folder.'],
      keys: [
        ['E', 'Pick the agent: **Claude Code**, **Codex** or **Antigravity**, with a model and effort if you like. A person sits down and its terminal starts'],
        ['P', 'Write the task first, then hire. Tick **own git worktree** and the worker gets a branch of its own, so workers never get in each other’s way'],
        ['B', 'A plain shared shell instead of an agent, for a dev server, git or tests'],
      ],
      pin: { desk: 'An empty desk' },
    },
    talk: {
      title: 'Give it work',
      body: ['Walk up to a worker’s desk. The laptop on it shows the worker’s live terminal.'],
      keys: [
        ['E', 'Opens the worker’s real terminal. Type to it as you would in your own. **Esc** only hides the terminal: the worker keeps running'],
        ['P', 'Sends this worker a new task without opening its terminal'],
        ['Ctrl + Space', 'Dictate instead of typing, in a terminal or a prompt box. Pick **ไทย** next to the microphone to speak Thai'],
      ],
      pin: { worker: 'A worker', desk: 'A worker sits here once hired' },
    },
    watch: {
      title: 'See what they are doing',
      body: [
        'Each worker acts out its work: typing flat out while it edits, flipping through papers while it reads, sat back with folded arms while its tests run, waving when it needs you, asleep once its session has ended.',
        '**🤖 Workers**, top right, lists everyone on this floor. Under each name is its live feed: tool calls 🔧, the hooks that ran 🪝 and subagents coming and going 🤖. One that failed shows in red.',
      ],
    },
    overview: {
      title: 'The whole building at once',
      body: [
        'Press **I** to see the floor you’re on from high above, as it really is. Drag or use WASD to move, the wheel to zoom in on a desk, and right-drag or Q/E to turn.',
        '**🏢 All floors** shows every floor at once, with each agent and its subagents where they sit. Click a floor or an agent for what it is working on, the tools it called, its tokens and its cost.',
      ],
    },
    needsyou: {
      title: 'When a worker needs you',
      body: [
        'A worker that stops to ask a question or for a permission can’t go on until someone answers. It gets a red beacon over its desk, a banner at the top of the screen and an alarm.',
        'A worker that has finished jumps and dings, then waits for you to look at what it did.',
      ],
      keys: [
        ['N', 'Takes you to the worker that has waited longest. Press it again for the next one'],
        ['🔔', 'Allow notifications and the office tells you even while you are in another tab'],
      ],
    },
    swarm: {
      title: 'Subagents and swarms',
      body: ['There are two ways to put many agents on one job, both from inside the office.'],
      keys: [
        ['One worker, many subagents', 'Ask for it in the task, like “split this across subagents”. They stand behind the worker’s chair for as long as they run, each with its type and whether it is working or done'],
        ['Many workers', 'Hire several, each on its own worktree, or put tasks in the **📋 task queue** and a free desk takes each one'],
        ['🤝 Meeting room', 'Press **E** at the meeting table to seat several workers round one question or task, in rounds'],
      ],
      pin: { meeting: 'The meeting room' },
    },
    review: {
      title: 'Review and ship',
      body: ['When a worker is done, check its work without leaving its desk.'],
      keys: [
        ['C', 'What it changed: the files and their diff. Commit, discard or open a pull request from there'],
        ['O', 'Pushes its branch and opens a pull request (for a worker on its own worktree), or shows the one it has'],
        ['R', 'Wakes a sleeping worker and resumes its conversation'],
        ['X', 'Sends it home and frees the desk. A worker with a worktree asks what to do with it first'],
      ],
      pin: { worker: 'A worker', desk: 'A worker’s desk' },
    },
    boards: {
      title: 'The boards',
      body: ['This project’s GitHub boards hang on the walls. Press **E** at one to read it.'],
      keys: [
        ['📌 Issues', 'The open issues. Take an issue’s note off the board, carry it to a desk and press **E** to hand it to a worker'],
        ['🔀 Pull requests', 'The open pull requests, each tagged with the desk it came from. Read, review and merge. The gong rings when one merges'],
        ['📋 Task queue', 'Tasks waiting for a free desk. Add as many as you like and the office seats a worker for each'],
        ['🤖 Board agents', 'An agent stands by each board. Press **E** there and say what you want, like “queue the three oldest bugs”'],
      ],
      pin: { pulls: 'The pull requests board' },
    },
    menu: {
      title: 'Everything else is in the ☰ menu',
      keys: [
        ['Tab', 'Opens the **☰** menu: issues, pull requests, the queue, services, the whiteboard, search, voice and settings'],
        ['Show on screen', 'In the same menu: the panels to keep in view (workers, people, spend, Claude limits, chat)'],
        ['Pin', 'Pin what you use most and it stays on the top bar'],
        ['Ctrl + K', 'The command palette (**⌘K** on a Mac): type a few letters to find a worker, an issue, a pull request or an action'],
        ['H', 'Every key in one list'],
      ],
    },
    start: {
      title: 'Your first five minutes',
      keys: [
        ['1', 'Walk to an empty desk and press **E**. Pick Claude Code, Codex or Antigravity'],
        ['2', 'Press **P** at that desk and give it a small task'],
        ['3', 'Watch it work, and press **N** when it calls for you'],
        ['4', 'Press **C** to read what it changed, then **O** to open a pull request'],
        ['5', 'Press **X** to send it home when you are done'],
      ],
      foot: 'You can take this tour again any time: **☰** menu → **🧭 Guided tour**.',
    },
  },
};
