import { createEffect, createSignal, on } from 'solid-js';

import { api } from '@/api';
import { useEvent, useReconnect } from '@/events';
import type { Session, SessionLink, SessionLinks } from '@/types';

const EMPTY: SessionLinks = { previous: [], next: [] };

/** The conversations a session continues from and continues in (/clear, agent switch). */
export function useLinks(session: () => Session) {
  const [links, setLinks] = createSignal<SessionLinks>(EMPTY);
  // What a session_started event said, in case the server's list is not written yet.
  const [hint, setHint] = createSignal<{ forId: string; link: SessionLink }>();

  const load = async (id: string) => {
    if (!id) return setLinks(EMPTY);
    try {
      const got = await api<SessionLinks>('/sessions/' + session().provider + '/' + encodeURIComponent(id) + '/links');
      if (session().id === id) setLinks({ previous: got?.previous ?? [], next: got?.next ?? [] });
    } catch {
      // no links (or an older server): nothing to show
      if (session().id === id) setLinks(EMPTY);
    }
  };

  createEffect(
    on(
      () => session().id,
      (id) => {
        setLinks(EMPTY);
        void load(id);
      },
    ),
  );
  useEvent('session_started', (e) => {
    const id = session().id;
    if (!id || !e.previousSessionId) return;
    const reason = e.reason === 'switch' ? 'switch' : 'clear';
    if (e.previousSessionId === id || e.sessionId === id) void load(id);
    // The tab moves to the new id right after this event.
    if (e.provider === session().provider && (e.previousSessionId === id || e.sessionId === id))
      setHint({ forId: e.sessionId, link: { provider: e.provider, sessionId: e.previousSessionId, reason, at: new Date().toISOString() } });
  });
  useReconnect(() => void load(session().id));

  /** The links, with the event's hint while the server's list lacks it. */
  return (): SessionLinks => {
    const l = links();
    const h = hint();
    if (!h || h.forId !== session().id || l.previous.some((p) => p.sessionId === h.link.sessionId)) return l;
    return { previous: [...l.previous, h.link], next: l.next };
  };
}
