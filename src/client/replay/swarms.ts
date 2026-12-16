// The 🐝 tab's data (the replay page): Antigravity's swarms as /api/agy-swarms gives them, and a
// post's text cut into what it says, the agents it names and the posts it points to. Pure.

export interface SwarmMember {
  name: string;
  conversationId?: string;
  role?: string;
  phase?: string;
  model?: string;
  wakeMode?: string;
  lastReadSeq: number;
  killed?: boolean;
  task?: string;
  posts: number;
}

export interface Swarm {
  id: string;
  app: string;
  title: string;
  goal?: string;
  goalLine?: string;
  backend?: string;
  createdAt?: number;
  lastAt: number;
  posts: number;
  agents: number;
  running: number;
  members?: SwarmMember[];
  threads?: { id: string; title: string; goal?: string; tasks?: string[] }[];
}

export interface SwarmPost {
  seq: number;
  agent: string;
  kind?: string;
  at: number;
  text: string;
  textCut?: number;
  mentions?: string[];
  refs?: number[];
}

export interface SwarmBoard {
  swarm: Swarm;
  posts: SwarmPost[];
  more: boolean;
}

export type Segment = { t: 'text'; v: string } | { t: 'mention'; v: string } | { t: 'ref'; v: number };

/** text as what it says, with @names and #n references picked out. */
export function segments(text: string): Segment[] {
  const out: Segment[] = [];
  const re = /@([A-Za-z0-9][\w-]*)|(^|[\s(])#(\d{1,6})\b/g;
  let last = 0;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    let start = m.index;
    if (m[3] !== undefined) start += m[2].length;
    if (start > last) out.push({ t: 'text', v: text.slice(last, start) });
    if (m[1] !== undefined) out.push({ t: 'mention', v: m[1] });
    else out.push({ t: 'ref', v: Number(m[3]) });
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push({ t: 'text', v: text.slice(last) });
  return out;
}

/** How many posts a member hasn't read yet, of a board whose last post is lastSeq. */
export function unread(m: Pick<SwarmMember, 'lastReadSeq'>, lastSeq: number): number {
  return Math.max(0, lastSeq - (m.lastReadSeq || 0));
}

/** Whether a member is still in the swarm. */
export function running(m: Pick<SwarmMember, 'killed' | 'phase'>): boolean {
  return !m.killed && m.phase !== 'KILLED';
}
