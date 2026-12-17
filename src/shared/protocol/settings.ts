// ⚙️ Settings and the building's services: notifications, the machine, upgrades, the sky, holidays, maps, prompts.

import type { CustomMap } from '../maps/index.js';
import type { PromptId } from '../prompts.js';
import type { AgentChoice } from './agents.js';

/**
 * The prompts the office writes for workers by itself (shared/prompts.ts) and the worker everyone
 * starts on, as set in ⚙️ Settings: the same on every floor.
 */
export interface PromptsState {
  /** Prompts someone rewrote, by id; the rest are the defaults. */
  custom: Partial<Record<PromptId, { text: string; by: string; at: number }>>;
  /**
   * What a worker starts on unless whoever starts it picks another. Unset: the agent the office was
   * started with (--agent), on its own default model.
   */
  agent?: AgentChoice & { by: string; at: number };
}

/** Where a team webhook posts: Slack and Discord get their own message format, anything else plain JSON. */
export type WebhookKind = 'slack' | 'discord' | 'other';

/** The office's Slack / Discord webhook, pinged when a worker needs input or finishes (see server/webhook.ts). */
export interface NotifyState {
  /** Never the URL itself (it lets anyone post to the channel): just where it goes. */
  webhook?: { kind: WebhookKind; hint: string; by: string; at: number };
  /** Why the last post failed, until one gets through. */
  error?: string;
  lastSentAt?: number;
}

/**
 * The office's machine (see server/machine.ts): how busy it is, for the wall monitor and a warning
 * before hiring, and the most workers the office runs at once, across every floor.
 */
export interface MachineState {
  /** Percent of every core busy, 0-100, over the last few seconds. */
  cpu: number;
  cores: number;
  /** Memory in use and in all, bytes. */
  memUsed: number;
  memTotal: number;
  /** The last few minutes, oldest first: [cpu %, memory %] a few seconds apart. */
  history: [number, number][];
  /** What makes another worker a strain right now, e.g. "memory is 93% used"; missing when nothing does. */
  pressure?: string;
  /** Workers in the office now: every floor's, shells and board agents too. */
  workers: number;
  /** The most workers the office takes; missing when there's no limit. */
  limit?: number;
  /** --max-workers: the limit can't be set any higher from the office. */
  ceiling?: number;
  /** The limit someone set in ⚙️ Settings, when there is one. */
  set?: { limit: number; by: string; at: number };
}

/** A web server a worker started (a dev server, a preview), found by the ports it listens on. */
export interface ServiceInfo {
  port: number;
  /** The address the office reaches it on, on its own machine. */
  host: string;
  pid: number;
  /** Its command line, shortened, e.g. "vite --port 5173". */
  command: string;
  /** The worker whose terminal started it. */
  workerId: string;
  /** Its working directory relative to its floor's checkout ('' is the project root). */
  cwd?: string;
  /** The <title> of its front page. */
  title?: string;
  since: number;
}

export interface ServicesState {
  items: ServiceInfo[];
  /** The office's port on its machine. Service tunnels end there and the office relays them. */
  port: number;
  /** How to run the script that deployed the office, as in TeamState. */
  deploy?: string;
  /** Where teammates tunnel to (offices deployed with deploy/aws.sh, deploy/railway.sh, deploy/fly.sh, deploy/dokploy.sh or deploy/coolify.sh), as in TeamState */
  ssh?: string;
  /** The office's name on its Tailscale network: each server is also on https://<it>:<port> there. */
  tailnet?: string;
}

export interface VersionInfo {
  sha: string;
  subject: string;
  /** ISO commit date */
  date: string;
}

/** Self-upgrade of an office installed from git by deploy/aws.sh (see server/upgrade.ts). */
export interface UpgradeState {
  /** False when the office can't upgrade itself (not installed by deploy/aws.sh). */
  available: boolean;
  current?: VersionInfo;
  /** Newest commit upstream, when it differs from current. */
  latest?: VersionInfo;
  /** New commits since current, newest first (at most 15). */
  changes?: { sha: string; subject: string }[];
  /** How many new commits there are in all ("50" means 50 or more). */
  behind?: number;
  checking?: boolean;
  checkedAt?: number;
  phase: 'idle' | 'building' | 'restarting' | 'failed';
  /** Who started the upgrade. */
  by?: string;
  error?: string;
}

export type Weather = 'clear' | 'cloudy' | 'rain' | 'storm' | 'snow' | 'fog';
export const WEATHERS: readonly Weather[] = ['clear', 'cloudy', 'rain', 'storm', 'snow', 'fog'];

/** What it's like outside the windows. The server decides it, so everyone sees the same sky. */
export interface SkyState {
  /** Where the office is, for the sun: a configured city, or a guess from the host's time zone. */
  lat: number;
  lon: number;
  /** The office's clock, in minutes east of UTC. */
  utcOffset: number;
  weather: Weather;
  /** 0–1: a drizzle to a downpour, a few flakes to a blizzard, haze to pea soup. */
  intensity: number;
  /** The city whose live forecast this is. Unset when the weather is made up or pinned. */
  city?: string;
  /** °C, from the forecast. */
  temp?: number;
  /** The sky keeps the office's real clock (--real-time-sky), instead of a whole day going by every hour. */
  realTime?: boolean;
}

/** A holiday the whole building dresses up for (see shared/theme.ts). */
export type Theme = 'halloween' | 'christmas';
/** What someone picked in ⚙️ Settings: a holiday, none, or whichever the calendar says. */
export type ThemePick = Theme | 'auto' | 'off';

/** The building's holiday theme: the same on every floor, for everyone. */
export interface ThemeState {
  pick: ThemePick;
  /** What's up right now: the pick, or for 'auto' the holiday it is at the office. Null for none. */
  active: Theme | null;
  /** Who picked it, and when. Unset for the default (auto). */
  by?: string;
  at?: number;
}

/**
 * The building's map: what every floor looks like inside (the office, the castle, or one of your
 * own), the same for everyone (see shared/maps). Custom maps come from the office's
 * .agent-office/maps/ folder, each with its whole config, or why it won't load.
 */
export interface MapState {
  pick: string;
  custom: CustomMap[];
  /** Who picked it, and when. Unset for the default (the office). */
  by?: string;
  at?: number;
}

/**
 * Whether a worker whose pull request merged goes home by itself (⚙️ Settings), for every floor:
 * once it's at rest and nobody has its terminal open, it leaves and its worktree and branch are deleted.
 */
export interface LeaveOnMergeState {
  on: boolean;
  /** Who set it, and when. Unset for the default (off). */
  by?: string;
  at?: number;
}

/** A skill a session gets: its folder's name, and when to use it (its SKILL.md's frontmatter). */
export interface CustomSkillInfo {
  name: string;
  description: string;
}

/** The rules, skills and MCP servers in one place: the whole machine's, or one floor's. */
export interface CustomScope {
  /** The folder they're in, for skills (skills/<name>/SKILL.md) and rules/*.md. */
  dir: string;
  /** Its rules.md, '' when there's none. */
  rules: string;
  /** Its mcp.json as written, '' when there's none. */
  mcp: string;
  skills: CustomSkillInfo[];
  /** Its plugins (plugins/<name>/plugin.json), in name order. */
  plugins: CustomPluginInfo[];
  /** What in it is left out, and why (a skill with no description, a server with no command). */
  problems: string[];
  /**
   * The office's code tools (office-code) for new sessions: 'on', 'off', or '' to go by the machine's
   * (on when neither says).
   */
  codeTools: '' | 'on' | 'off';
}

/** How a plugin colours the office: CSS colours like #3a5f7d, each optional. */
export interface FloorColours {
  wall?: string;
  floor?: string;
  /** The trim. */
  accent?: string;
}

/**
 * A plugin: rules, skills, MCP servers, hooks and a theme in one folder, on until it's turned off.
 * Its folder's own rules, skills and servers come after it.
 */
export interface CustomPluginInfo {
  name: string;
  description?: string;
  version?: string;
  theme?: FloorColours;
  enabled: boolean;
  /** What's in it: rules, skills, mcp, hooks, theme. */
  has: string[];
  /** Why it can't be used, when it can't. */
  problem?: string;
}

/**
 * What every session gets on top of the project (Go office): the machine's, then the floor's, on top
 * of the office's own skills. Each CLI gets them as it takes them when the session starts.
 */
export interface CustomState {
  machine: CustomScope;
  /** The floor you're on; null on the roof. */
  floor: CustomScope | null;
  builtin: CustomSkillInfo[];
}

/** One agent CLI's setup an import found on the office's machine (Settings › Plugins › Import). */
export interface CustomImportSource {
  /** Claude Code, Codex, Cursor or Gemini CLI. */
  cli: string;
  /** The files and folders it came from, as ~/… paths. */
  files: string[];
  skills: string[];
  /** MCP servers: what each runs (a command line or a url) and the names of its env, never their values. */
  mcp: CustomImportServer[];
  hooks: CustomImportHook[];
}

export interface CustomImportServer {
  name: string;
  run: string;
  env: string[];
}

export interface CustomImportHook {
  event: string;
  command: string;
}

/** What an import would write, shown before anything is written. */
export interface CustomImportPreview {
  /** The plugin name it suggests, free in the scope asked for. */
  name: string;
  sources: CustomImportSource[];
  /** The rules it would bring in, cut short past 4,000 characters. */
  rules: string;
  /** What it found but leaves out, and why. */
  skipped: string[];
}

export type SettingsClientMsg =
  /** Set the office's Slack / Discord webhook; '' removes it. */
  | { t: 'notify.webhook'; url: string }
  /** Post a test message through the webhook; the outcome comes back as a toast. */
  | { t: 'notify.test' }
  /** Admins: the most workers the office runs at once, across every floor; null takes the limit off. */
  | { t: 'machine.limit'; limit: number | null }
  | { t: 'upgrade.check' }
  | { t: 'upgrade.start' }
  /** Dress the building up for a holiday, take the decorations down ('off'), or follow the calendar ('auto'). */
  | { t: 'theme.set'; pick: ThemePick }
  /** The sky on the real clock (true), or a whole day and night every hour (false), for everyone. */
  | { t: 'sky.clock'; real: boolean }
  /** Change the building's map (see MapState), or with no map, read the custom maps' folder again. */
  | { t: 'map.set'; map?: string }
  /** Workers whose pull request merged go home by themselves (true), or wait to be sent home. */
  | { t: 'leaveOnMerge.set'; on: boolean }
  /** Rewrite one of the office's prompts (admins only); null puts the default back. */
  | { t: 'prompts.set'; id: PromptId; text: string | null }
  /** Pick the worker everyone starts on (admins only); null goes back to the office's --agent. */
  | { t: 'prompts.agent'; choice: AgentChoice | null }
  /** What every session gets (CustomState); it comes back to you alone. */
  | { t: 'custom.get' }
  /** Admins: the machine's or this floor's rules.md or mcp.json; '' takes the file away. */
  | { t: 'custom.set'; scope: 'machine' | 'floor'; rules?: string; mcp?: string; codeTools?: '' | 'on' | 'off' }
  /** Admins: turn one of the machine's or this floor's plugins on or off. */
  | { t: 'custom.plugin'; scope: 'machine' | 'floor'; name: string; on: boolean }
  /** Admins: read the office machine's Claude Code, Codex, Cursor and Gemini CLI setup; a custom.import.preview comes back. */
  | { t: 'custom.import.preview'; scope: 'machine' | 'floor' }
  /** Admins: write that setup as the plugin `name` in the machine's or this floor's folder. */
  | { t: 'custom.import'; scope: 'machine' | 'floor'; name: string };

export type SettingsServerMsg =
  | { t: 'upgrade'; state: UpgradeState }
  | { t: 'services'; state: ServicesState }
  | { t: 'notify'; state: NotifyState }
  | { t: 'machine'; state: MachineState }
  | { t: 'sky'; state: SkyState }
  | { t: 'theme'; state: ThemeState }
  | { t: 'map'; state: MapState }
  | { t: 'prompts'; state: PromptsState }
  | { t: 'custom'; state: CustomState }
  | { t: 'custom.import.preview'; preview: CustomImportPreview }
  | { t: 'leaveOnMerge'; state: LeaveOnMergeState };
