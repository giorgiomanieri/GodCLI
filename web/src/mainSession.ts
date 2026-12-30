import { createSignal } from 'solid-js';

import { api } from '@/api';
import { useEvent } from '@/events';

/** The session of each project that answers permission requests while the user is away (internal/server/main_session.go). */
type MainSession = { path: string; provider: string; sessionId: string };
const [list, setList] = createSignal<MainSession[]>([]);

export const isMainSession = (provider: string, id: string) => list().some((s) => s.provider === provider && s.sessionId === id);

async function load() {
  try {
    setList(await api<MainSession[]>('/main-session'));
  } catch {
    /* an older server */
  }
}

/** Keeps the list current; called once by the sidebar. */
export function useMainSessions() {
  void load();
  useEvent('main_session', () => void load());
  useEvent('session_replaced', () => void load());
  useEvent('session_started', () => void load());
}

export async function setMainSession(provider: string, sessionId: string, on: boolean) {
  await api('/main-session/set', { method: 'POST', json: { provider, sessionId, on } });
  await load();
}
