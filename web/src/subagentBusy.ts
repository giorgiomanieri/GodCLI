import { createSignal } from 'solid-js';

import { api } from '@/api';
import { loadSidebarState, runningSessions } from '@/sidebarState';
import { isSubagentAtWork } from '@/subagents';
import type { SubagentInfo } from '@/types';

/** The running Claude sessions with a subagent at work, by sidebar key ("claude:<id>"). */
const [busy, setBusy] = createSignal<Set<string>>(new Set());

const EVERY_MS = 5_000;
let users = 0;
let timer: ReturnType<typeof setInterval> | undefined;

async function check() {
  if (document.visibilityState !== 'visible') return;
  const keys = runningSessions()
    .map((r) => r.key)
    .filter((k) => k.startsWith('claude:'));
  const now = Date.now();
  const found = new Set<string>();
  let fresh = false;
  await Promise.all(
    keys.map(async (k) => {
      try {
        const list = await api<SubagentInfo[]>('/sessions/claude/' + encodeURIComponent(k.slice(7)) + '/subagents');
        for (const a of list ?? []) {
          if (!isSubagentAtWork(a, true, now)) continue;
          found.add(k);
          // One with a session of its own is marked on its row too, and may have just gone under this one.
          if (!a.sessionId) continue;
          const own = (a.provider ?? 'codex') + ':' + a.sessionId;
          found.add(own);
          if (!busy().has(own)) fresh = true;
        }
      } catch {
        // not available: no mark
      }
    }),
  );
  const was = busy();
  if (was.size !== found.size || [...found].some((k) => !was.has(k))) setBusy(found);
  if (fresh) void loadSidebarState();
}

/** Starts watching while a sidebar is shown; the returned function stops it. */
export function watchSubagents() {
  if (users++ === 0) {
    void check();
    timer = setInterval(() => void check(), EVERY_MS);
  }
  return () => {
    if (--users === 0) {
      clearInterval(timer);
      timer = undefined;
    }
  };
}

/** Whether a session has a subagent at work (only running sessions are checked). */
export const hasSubagentAtWork = (key: string) => busy().has(key);
