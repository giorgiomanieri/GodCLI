import { createEffect, createSignal, on, onCleanup } from 'solid-js';

import { api } from '@/api';
import { useEvent } from '@/events';
import type { Session, SubagentInfo } from '@/types';

const isAgentTool = (name: string | undefined) => /^(task|agent)$/i.test(name ?? '');

/** The subagents of a Claude session, kept up to date while its messages arrive. */
export function useSubagents(session: () => Session) {
  const [list, setList] = createSignal<SubagentInfo[]>([]);
  let timer: ReturnType<typeof setTimeout> | undefined;

  const load = async () => {
    const s = session();
    if (s.provider !== 'claude' || !s.id) return setList([]);
    try {
      const got = await api<SubagentInfo[]>('/sessions/claude/' + encodeURIComponent(s.id) + '/subagents');
      if (session().id === s.id) setList(got ?? []);
    } catch {
      // none, or not available: the list stays as it is
    }
  };

  createEffect(
    on(
      () => session().id,
      () => {
        setList([]);
        void load();
      },
    ),
  );
  useEvent('messages', (e) => {
    if (e.sessionId !== session().id || !e.messages.some((m) => m.agentId || isAgentTool(m.toolName))) return;
    clearTimeout(timer);
    timer = setTimeout(() => void load(), 800);
  });
  onCleanup(() => clearTimeout(timer));

  return list;
}
