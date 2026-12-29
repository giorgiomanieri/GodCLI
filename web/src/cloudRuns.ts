import { createSignal } from 'solid-js';

import { api } from '@/api';
import type { ScreenPrompt } from '@/events';

/** What the user approved for a project's cloud session (docs/CLOUD-RUNS.md). */
export type CloudProject = { path: string; repo: string; files: string[]; setup: string; model: string; sessionId: string; uses: number };
export type CloudRunState = 'queued' | 'sending' | 'running' | 'done' | 'failed' | 'cancelled';
export type CloudRun = {
  id: string;
  command: string;
  changed: string[] | null;
  minutes: number;
  commit: string;
  provider?: string;
  session?: string;
  state: CloudRunState;
  created: number;
  started?: number;
  ended?: number;
  exitCode: number;
  seconds: number;
  output?: string;
  error?: string;
};
export type CloudInfo = { configured: boolean; config?: CloudProject; proposal?: Partial<CloudProject>; runs: CloudRun[]; terminalId?: string; question?: { id: string; prompt: ScreenPrompt }; trouble?: string };

const norm = (p: string) => p.replace(/[\\/]+$/, '').toLowerCase();
const [projects, setProjects] = createSignal<Record<string, number>>({});

/** How many runs of a project are not over; undefined where cloud runs are off. */
export const cloudRunsOf = (path: string): number | undefined => projects()[norm(path)];

export async function loadCloudProjects() {
  try {
    const list = await api<Record<string, number>>('/cloudruns/projects');
    setProjects(Object.fromEntries(Object.entries(list).map(([p, n]) => [norm(p), n])));
  } catch {
    /* an older server, or a phone that may not */
  }
}

export const loadCloudInfo = (project: string) => api<CloudInfo>('/cloudruns?project=' + encodeURIComponent(project));
export const loadCloudRun = (id: string) => api<CloudRun>('/cloudruns/run?id=' + encodeURIComponent(id));
export const cloudAction = <T = unknown>(action: 'config' | 'remove' | 'repo' | 'start' | 'cancel' | 'renew', json: Record<string, unknown>) =>
  api<{ ok: boolean; result?: T }>('/cloudruns/' + action, { method: 'POST', json });

const [cloudRunsShown, setShown] = createSignal<{ path: string; name: string }>();
export { cloudRunsShown };
/** Opens the cloud runs of a project. */
export const openCloudRuns = (path: string, name: string) => setShown({ path, name });
export const closeCloudRuns = () => setShown(undefined);
