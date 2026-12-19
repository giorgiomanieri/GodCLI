import { createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';

import { api } from '@/api';
import { useEvent } from '@/events';
import type { Session, SubagentInfo } from '@/types';

const isAgentTool = (name: string | undefined) => /^(task|agent)$/i.test(name ?? '');

/** How long ago an agent may have written last and still count as at work. */
const GUESSED_WINDOW_MS = 15_000;
const QUIET_WINDOW_MS = 5 * 60_000;
const BUSY_WINDOW_MS = 30 * 60_000;
/** While an agent is at work the list is read again this often: it leaves when it ends. */
const TICK_MS = 5_000;

/**
 * Whether a subagent is at work. Its transcript says when it ended, but not
 * when it was killed, so a silent one is given up after a while: later while
 * its session is busy, since a long command writes nothing until it ends. An
 * older server does not say; then only a write just made in a busy session counts.
 */
export function isSubagentAtWork(a: SubagentInfo, sessionBusy: boolean, now: number): boolean {
  const age = now - Date.parse(a.lastTimestamp);
  if (!Number.isFinite(age)) return a.running === true && sessionBusy;
  if (a.running === undefined) return sessionBusy && age <= GUESSED_WINDOW_MS;
  return a.running && age <= (sessionBusy ? BUSY_WINDOW_MS : QUIET_WINDOW_MS);
}

/** The subagents of a Claude session, kept up to date while its messages arrive. */
export function useSubagents(session: () => Session, busy: () => boolean) {
  const [list, setList] = createSignal<SubagentInfo[]>([]);
  const [now, setNow] = createSignal(Date.now());
  let timer: ReturnType<typeof setTimeout> | undefined;

  const load = async () => {
    const s = session();
    if (s.provider !== 'claude' || !s.id) return setList([]);
    try {
      const got = await api<SubagentInfo[]>('/sessions/claude/' + encodeURIComponent(s.id) + '/subagents');
      if (session().id === s.id) setList(got ?? []);
    } catch {
      // none, or not available: the list stays as it is
    } finally {
      setNow(Date.now());
    }
  };

  createEffect(
    on(
      createMemo(() => session().id),
      () => {
        setList([]);
        void load();
      },
    ),
  );
  // The end of a turn is when background agents are most often found finished.
  createEffect(on(busy, (b, was) => was && !b && void load(), { defer: true }));
  useEvent('messages', (e) => {
    if (e.sessionId !== session().id || !e.messages.some((m) => m.agentId || isAgentTool(m.toolName))) return;
    clearTimeout(timer);
    timer = setTimeout(() => void load(), 800);
  });

  const running = createMemo(() =>
    list()
      .filter((a) => isSubagentAtWork(a, busy(), now()))
      .sort((a, b) => Date.parse(b.lastTimestamp) - Date.parse(a.lastTimestamp)),
  );
  const finished = createMemo(() => {
    const at = new Set(running().map((a) => a.agentId));
    return list().filter((a) => !at.has(a.agentId));
  });

  // Read again while some agent is at work, so one that ends (or goes silent) leaves the list.
  createEffect(() => {
    if (!running().length) return;
    const tick = setInterval(() => void load(), TICK_MS);
    onCleanup(() => clearInterval(tick));
  });
  onCleanup(() => clearTimeout(timer));

  return { all: list, running, finished };
}
