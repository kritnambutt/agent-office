import { execFileSync } from 'node:child_process';

// OpenCode v2 moved interactive model selection to "mini". Use a private server there
// so commands get this worker's hook token, PATH and configuration, even in a swarm.
const versions = new Map<string, boolean>();

export function openCodeArgs(command: string, args: string[]): string[] {
  if (args.includes('mini')) return args;
  if (!versions.has(command)) {
    try {
      const version = execFileSync(command, ['--version'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'], timeout: 2000 });
      versions.set(command, /^(?:opencode\s+)?v?2\./i.test(version.trim()));
    } catch {
      // Existing wrappers can run the terminal without implementing --version.
      versions.set(command, false);
    }
  }
  if (!versions.get(command)) return args;
  const server = args.some((arg) => arg === '--standalone' || arg === '--server' || arg.startsWith('--server='));
  return ['mini', ...(server ? [] : ['--standalone']), ...args];
}
