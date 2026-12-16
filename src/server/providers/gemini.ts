import type { ProviderAdapter } from './types.js';

// Start an interactive terminal with the first task. Keep the CLI's normal permission prompts.
export const gemini: ProviderAdapter = {
  id: 'gemini',
  launch({ h: { info }, args, prompt }) {
    if (info.model) args.push('--model', info.model);
    if (prompt) args.push('--prompt-interactive', prompt);
    return { args, rotateToken: true };
  },
  titleNoise: /^gemini( cli)?$/i,
};
