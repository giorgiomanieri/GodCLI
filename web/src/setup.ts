import { createSignal } from 'solid-js';

import { loadAgents } from '@/agents';
import { api } from '@/api';
import { subscribe } from '@/events';

/** A tool this computer lacked at GodCLI's start, which GodCLI installs by itself. */
export type SetupItem = { id: 'git' | 'claude' | 'codex'; name: string; state: 'waiting' | 'installing' | 'done' | 'failed'; error?: string };
type Setup = { running: boolean; items: SetupItem[] };

const [setup, setSetup] = createSignal<Setup>({ running: false, items: [] });
export { setup };

/** Whether a tool is being installed, or is about to be. */
export const settingUp = (id: string): boolean => setup().running && setup().items.some((i) => i.id === id && (i.state === 'waiting' || i.state === 'installing'));
/** How many were installed: what depends on them reads itself again when it changes. */
export const setupDone = (): number => setup().items.filter((i) => i.state === 'done').length;

export async function loadSetup(): Promise<void> {
  try {
    const before = setupDone();
    setSetup(await api<Setup>('/setup'));
    if (setupDone() !== before) void loadAgents(true);
  } catch {
    // an older GodCLI, or a connection lost: the next event asks again
  }
}

export const retrySetup = () => api('/setup/retry', { method: 'POST' }).then(loadSetup);

subscribe('setup', () => void loadSetup());
