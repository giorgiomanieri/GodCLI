import { createEffect, createMemo, createSignal, onCleanup } from 'solid-js';

import { api } from '@/api';
import { useEvent, useReconnect } from '@/events';
import { descendantsOf, keyOf, parentOf } from '@/sidebarState';
import type { Provider } from '@/types';

/** The states a session may give a task in its file. */
export type CodaTaskState = 'inCorso' | 'inCoda' | 'inPausa';
export type CodaTask = { id: string; text: string; state: CodaTaskState };
/** One session's file (<project>/.godcli/coda/<session id>.json), with the session as the catalog knows it. */
export type CodaEntry = {
  sessionId: string;
  name: string;
  updatedAt: string;
  tasks: CodaTask[];
  waiting: string[];
  error?: string;
  provider: Provider | '';
  title: string;
  archived: boolean;
  /** What a running session asks the person: the tool of each request, "" for a question in its terminal. */
  asks?: string[];
};
/** What GET /api/coda answers: one project's queue (empty lists when it has none). */
export type CodaSnapshot = {
  projectPath: string;
  updatedAt: string;
  /** What the coordinator (progetto.json) says waits for the person. */
  user: string[];
  /** The coordinator's waiting list, by session name. */
  later: Record<string, string[]>;
  entries: CodaEntry[];
  error?: string;
};

/** The source of the coordinator's items among the hidden ones, as the server names it. */
export const USER_SOURCE = 'utente';

/** A change reaches the panel as a "coda" event; the timers only catch up after a missed one. */
const OPEN_POLL_MS = 15_000;
const CLOSED_POLL_MS = 45_000;

/**
 * The part of a project's queue that is a session's own: its file and those of the sessions
 * nested under it. The coordinator's lists are the project's, so a nested session has none.
 */
export function scopeCoda(snapshot: CodaSnapshot, session: { provider: string; id: string }): CodaSnapshot {
  const key = keyOf(session);
  const under = descendantsOf(key);
  // A session with nothing to tell has no row.
  const entries = snapshot.entries.filter(
    (e) => (e.sessionId === session.id || under.has(keyOf({ provider: e.provider, id: e.sessionId }))) && (e.tasks.length || e.waiting.length || e.asks?.length || e.error),
  );
  return parentOf().has(key) ? { ...snapshot, entries, user: [], later: {} } : { ...snapshot, entries };
}

/**
 * Used by SessionView: the queue of the session and of those nested under it, read again when the
 * server says it changed, and how many items wait for the person (the count on
 * the header's button). Nothing is read while the tab is not shown.
 */
export function useCoda(session: () => { provider: string; id: string; cwd: string }, open: () => boolean, enabled: () => boolean) {
  const project = createMemo(() => session().cwd);
  const [read, setRead] = createSignal<{ project: string; snapshot: CodaSnapshot }>();
  const [failed, setFailed] = createSignal(false);
  let seq = 0;

  const load = async () => {
    const p = project();
    if (!p || !enabled()) return;
    const n = ++seq;
    try {
      const snapshot = await api<CodaSnapshot>('/coda?project=' + encodeURIComponent(p));
      if (n !== seq || p !== project()) return;
      setRead({ project: p, snapshot });
      setFailed(false);
    } catch {
      if (n === seq) setFailed(true);
    }
  };

  createEffect(() => {
    const p = project();
    if (!p || !enabled()) return;
    const ms = open() ? OPEN_POLL_MS : CLOSED_POLL_MS;
    void load();
    const timer = setInterval(() => void load(), ms);
    onCleanup(() => clearInterval(timer));
  });
  useEvent('coda', (e) => {
    if (e.project === project() && enabled()) void load();
  });
  // What the sessions do now GodCLI tells with their activity: read again, not at every tool.
  let soon: ReturnType<typeof setTimeout> | undefined;
  useEvent('activity', () => {
    if (!soon && enabled() && open()) soon = setTimeout(() => ((soon = undefined), void load()), 1500);
  });
  onCleanup(() => clearTimeout(soon));
  useReconnect(() => void load());

  /** The last queue read, only while it is the current project's. */
  const snapshot = createMemo(() => {
    const r = read();
    return r && r.project === project() ? scopeCoda(r.snapshot, session()) : undefined;
  });
  const waitingCount = () => {
    const s = snapshot();
    return s ? s.entries.reduce((n, e) => n + e.waiting.length + (e.asks?.length ?? 0), 0) + s.user.length : 0;
  };
  return { snapshot, failed, waitingCount, refresh: load };
}

// The panel's place beside the chat: open or not, and its width, kept on this device.
const OPEN_KEY = 'godcli.coda.open';
const WIDTH_KEY = 'godcli.coda.width';

const readStored = (key: string) => {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
};
const store = (key: string, value: string) => {
  try {
    localStorage.setItem(key, value);
  } catch {
    // storage refused (private mode): kept for this page only
  }
};

const [codaPanelOpen, setOpen] = createSignal(readStored(OPEN_KEY) === '1');
/** Whether the panel stands beside the chat on a wide screen (one choice for every tab). */
export { codaPanelOpen };
export function setCodaPanelOpen(open: boolean) {
  setOpen(open);
  store(OPEN_KEY, open ? '1' : '0');
}

export const CODA_DEFAULT_WIDTH = 320;
export const CODA_MIN_WIDTH = 220;
/** Room the chat beside the panel always keeps, however wide the panel is dragged. */
export const CODA_CHAT_MIN_WIDTH = 280;

/** The width within bounds: at least CODA_MIN_WIDTH, and never so wide that the chat gets less than CODA_CHAT_MIN_WIDTH. */
export function clampCodaWidth(value: unknown, rowWidth?: number): number {
  const width = typeof value === 'number' && Number.isFinite(value) ? value : CODA_DEFAULT_WIDTH;
  const max = rowWidth && rowWidth > 0 ? Math.max(CODA_MIN_WIDTH, rowWidth - CODA_CHAT_MIN_WIDTH) : Number.POSITIVE_INFINITY;
  return Math.round(Math.min(max, Math.max(CODA_MIN_WIDTH, width)));
}
export const readCodaWidth = () => clampCodaWidth(Number(readStored(WIDTH_KEY) ?? NaN));
export const storeCodaWidth = (width: number) => store(WIDTH_KEY, String(Math.round(width)));

/** Asks the session that owns a task to pause or resume it; the answer is the message sent. */
export const requestCodaTask = (projectPath: string, sessionId: string, taskId: string, action: 'pause' | 'resume') =>
  api<{ ok: boolean; message: string }>('/coda/task', { method: 'POST', json: { projectPath, sessionId, taskId, action } });

/** Hides one "waiting for you" item of a session (source = its id) or of the coordinator (USER_SOURCE). */
export const hideCodaItem = (projectPath: string, source: string, item: string) =>
  api<{ ok: boolean }>('/extras/coda/hide', { method: 'POST', json: { projectPath, source, item } });
