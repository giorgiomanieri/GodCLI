import { createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';

import { isSpoken, KEEP_LAST, readOlder } from '@/chatWindow';
import { api, ApiError } from '@/api';
import { unwatch, useEvent, useReconnect, watch } from '@/events';
import { errorText } from '@/format';
import { lang, t } from '@/i18n';
import { sessionCreated } from '@/store';
import { attentionFor, attentionForNew, clearAttention, clearAttentionForNew, rememberTerminal } from '@/terminals';
import { providerLabel, type ActivityState, type Asset, type CacheInfo, type ContextInfo, type Message, type Page, type PermissionAnswer, type PermissionRequest, type SendResult, type Session, type AnsweredQuestion } from '@/types';
import { codeModeForNewSession, setCodeModeForNewSession } from '@/agentcfg';
import { editFor, editSent, type EditResult } from '@/messageEdit';

const PAGE = 50;
/** Steps of the work fill the pages: how many larger ones are read, at most, to reach the messages. */
const FILL_PAGE = 200;
const FILL_PAGES = 10;

/** What the newest page says about the session: context fill and prompt cache, with when it arrived (to correct the clock by serverNow). */
export type PageMeta = { context?: ContextInfo; cache?: CacheInfo; serverNow?: number; at: number };

/** What a send may add: model and effort for a CLI it starts, and a pending handoff. */
export type SendExtras = { model?: string; effort?: string; effortAuto?: boolean; handoffId?: string; switchModel?: boolean; switchEffort?: boolean };

export type Activity = { state: ActivityState; tool?: string };

/** Whether two values read from JSON are the same. */
function sameJson(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (!a || !b || typeof a !== 'object' || typeof b !== 'object' || Array.isArray(a) !== Array.isArray(b)) return false;
  const x = a as Record<string, unknown>;
  const y = b as Record<string, unknown>;
  const keys = Object.keys(x);
  return keys.length === Object.keys(y).length && keys.every((k) => k in y && sameJson(x[k], y[k]));
}

/**
 * Merges messages by id. One read again with nothing new keeps its object (and the list, when all
 * do), so its row is not built again: its pictures would load again and move the chat.
 * A changed one replaces its old copy in place, new ones go after (or before, for older pages).
 */
export function mergeMessages(current: Message[], incoming: Message[], where: 'append' | 'prepend'): Message[] {
  const index = new Map(current.map((m, i) => [m.id, i]));
  const next = current.slice();
  const fresh: Message[] = [];
  let changed = false;
  for (const m of incoming) {
    const at = index.get(m.id);
    if (at !== undefined) {
      const old = at < 0 ? undefined : next[at];
      if (!old || sameJson(old, m)) continue;
      next[at] = m;
      changed = true;
    } else {
      index.set(m.id, -1);
      fresh.push(m);
    }
  }
  if (!changed && !fresh.length) return current;
  return where === 'append' ? [...next, ...fresh] : [...fresh, ...next];
}

/** Merges the newest page: a message the live updates missed goes before the one it precedes in the page. */
export function mergeInPlace(current: Message[], page: Message[]): Message[] {
  const known = new Set(current.map((m) => m.id));
  if (page.every((m) => known.has(m.id))) return mergeMessages(current, page, 'append');
  let next = mergeMessages(current, page.filter((m) => known.has(m.id)), 'append');
  for (let i = page.length - 1; i >= 0; i--) {
    const m = page[i];
    if (known.has(m.id)) continue;
    const after = page.slice(i + 1).find((x) => known.has(x.id));
    const at = after ? next.findIndex((x) => x.id === after.id) : -1;
    next = at < 0 ? [...next, m] : [...next.slice(0, at), m, ...next.slice(at)];
    known.add(m.id);
  }
  return next;
}

/**
 * A session's conversation, older pages on request, kept live through
 * /api/events. A session with an empty id is a new one for session.cwd: its
 * first message creates it, and its tab gets the new id. Only the active tab
 * watches its session; a tab shown again catches up.
 */
/** How long a message sent into a running turn waits before it goes, so it can be taken back. */
export const STEER_HOLD_MS = 3000;

/** `side`: a chat beside a tab's, not one of the tabs; `onCreated` gets the id of its new session. */
export function useConversation(session: () => Session, active: () => boolean, tabKey: string, opts: { side?: boolean; onCreated?: (id: string) => void } = {}) {
  const [messages, setMessages] = createSignal<Message[]>([]);
  const [pending, setPending] = createSignal<Message[]>([]);
  // Messages sent into a running turn, held a few seconds so they can be taken back (cancelSteer).
  const [holding, setHolding] = createSignal<Record<string, () => void>>({});
  const [permissions, setPermissions] = createSignal<PermissionRequest[]>([]);
  /** The questions answered in this session, oldest first. */
  const [answered, setAnswered] = createSignal<AnsweredQuestion[]>([]);
  const [activity, setActivity] = createSignal<Activity>({ state: 'idle' });
  const [hasMore, setHasMore] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  const [error, setError] = createSignal('');
  const [meta, setMeta] = createSignal<PageMeta>();

  // A memo: the tab's session object is replaced on every tab change, the id only when the session changes.
  const id = createMemo(() => session().id);
  const provider = () => session().provider;
  const isMine = (p: string | undefined, sessionId: string) => !!id() && sessionId === id() && (p === undefined || p === provider());

  /** One page before the newest `offset` messages; limit -1 reads every one of them. */
  const loadPage = (sessionId: string, offset: number, limit = PAGE) =>
    api<Page>('/sessions/' + provider() + '/' + sessionId + '/messages?limit=' + limit + '&offset=' + offset);

  /** Received messages: replace their old copies, and drop the local echo of a user message the server now has. */
  const receive = (incoming: Message[], where: 'append' | 'prepend' | 'place') => {
    setMessages((current) => (where === 'place' ? mergeInPlace(current, incoming) : mergeMessages(current, incoming, where)));
    const sent = incoming.filter((m) => m.role === 'user' && m.kind === 'text').map((m) => (m.content ?? '').trim());
    // The first message after a switch comes back with the handoff before it ("handoff\n\n---\n\ntext").
    const isSent = (echo: Message) => {
      const text = (echo.content ?? '').trim();
      return sent.some((s) => s === text || (text !== '' && s.endsWith('\n---\n\n' + text)));
    };
    if (sent.length) setPending((list) => list.filter((m) => !isSent(m)));
  };

  const readMeta = (page: Page) => setMeta({ context: page.context, cache: page.cache, serverNow: page.serverNow, at: Date.now() });

  /** After a new answer: asks for the newest message alone, which brings the current context and cache. */
  let metaTimer: ReturnType<typeof setTimeout> | undefined;
  const refreshMeta = (sessionId: string) => {
    clearTimeout(metaTimer);
    metaTimer = setTimeout(() => {
      api<Page>('/sessions/' + provider() + '/' + sessionId + '/messages?limit=1&offset=0')
        .then((page) => id() === sessionId && readMeta(page))
        .catch(() => undefined);
    }, 900);
  };
  onCleanup(() => clearTimeout(metaTimer));

  /** Reads older pages until the chat has its KEEP_LAST messages, or none are left. */
  const fill = async (sessionId: string) => {
    for (let i = 0; i < FILL_PAGES && hasMore() && messages().filter(isSpoken).length < KEEP_LAST; i++) {
      const page = await loadPage(sessionId, messages().length, FILL_PAGE);
      if (id() !== sessionId) return;
      receive(page.messages, 'prepend');
      setHasMore(page.hasMore);
    }
  };

  /** A request read again keeps the object shown: a new one would draw its card again and lose what is filled in. */
  const keepShown = (list: PermissionRequest[], p: PermissionRequest) => {
    const shown = list.find((x) => x.id === p.id);
    return shown ? Object.assign(shown, { later: p.later, delegated: p.delegated }) : p;
  };

  /** Goes up with every live permission event: an answer read before one of them is old. */
  let permissionEvents = 0;
  /**
   * The open permission requests, read apart from the messages: a long conversation takes seconds
   * to load, and a request that came meanwhile would be wiped by the list read before it.
   */
  const refreshPermissions = async (sessionId: string) => {
    for (let i = 0; i < 5; i++) {
      const before = permissionEvents;
      const open = await api<PermissionRequest[]>('/chat/permissions?provider=' + provider() + '&sessionId=' + encodeURIComponent(sessionId));
      if (id() !== sessionId) return;
      if (before === permissionEvents) {
        setPermissions((list) => (open ?? []).map((p) => keepShown(list, p)));
        return;
      }
    }
  };

  /**
   * What the session does when the view opens: the events tell only the changes, and a Codex turn
   * tells its start and its end alone, hours apart.
   */
  let activityEvents = 0;
  const refreshActivity = async (sessionId: string) => {
    const before = activityEvents;
    const live = await api<{ sessions: { provider: string; sessionId: string; state: ActivityState }[] }>('/sidebar/live').catch(() => undefined);
    const mine = live?.sessions?.find((s) => s.provider === provider() && s.sessionId === sessionId);
    if (id() !== sessionId || before !== activityEvents || !mine) return;
    if (activity().state === 'idle' && mine.state !== 'idle') setActivity({ state: mine.state });
  };

  /** The newest page and the open permission requests, merged with what is already shown. */
  const refresh = async (sessionId: string) => {
    setLoading(true);
    void refreshActivity(sessionId);
    try {
      const [page] = await Promise.all([
        loadPage(sessionId, 0).catch((e: unknown) => {
          // A session just started may have no transcript yet.
          if (e instanceof ApiError && e.status === 404) return undefined;
          throw e;
        }),
        refreshPermissions(sessionId),
      ]);
      if (id() !== sessionId) return;
      // The questions answered before: shown again in the chat where they were asked.
      api<AnsweredQuestion[]>('/sessions/' + provider() + '/' + encodeURIComponent(sessionId) + '/questions')
        .then((list) => id() === sessionId && setAnswered((old) => (sameJson(old, list ?? []) ? old : (list ?? []))))
        .catch(() => undefined);
      if (page) {
        // The newest page: what the live updates missed goes where it belongs, not above what is shown.
        receive(page.messages, 'place');
        setHasMore(page.hasMore);
        readMeta(page);
      }
      if (page) await fill(sessionId);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setLoading(false);
    }
  };

  createEffect(
    on(id, (current, previous) => {
      // A new session that just got its id keeps what it shows; any other change starts over.
      if (previous !== '') {
        setMessages([]);
        setPending([]);
        setPermissions([]);
        setAnswered([]);
        setActivity({ state: 'idle' });
        setHasMore(false);
        setError('');
        setMeta(undefined);
      }
      // Watch first, then load: whatever arrives in between is merged by id.
      if (active()) watch(provider(), current || undefined, opts.side);
      if (current) void refresh(current);
    }),
  );
  createEffect(
    on(
      active,
      (now) => {
        if (!now) return;
        watch(provider(), id() || undefined, opts.side);
        if (id()) void refresh(id());
      },
      { defer: true },
    ),
  );
  onCleanup(() => id() && unwatch(provider(), id(), opts.side));

  useEvent('messages', (e) => {
    if (!isMine(e.provider, e.sessionId)) return;
    receive(e.messages, 'place');
    if (e.messages.some((m) => m.role === 'assistant')) refreshMeta(e.sessionId);
    catchUpSoon(e.sessionId);
  });
  useEvent('permission', (e) => {
    if (!isMine(e.request.provider, e.request.sessionId)) return;
    permissionEvents++;
    setPermissions((list) => {
      // What holds the session comes before the questions it no longer waits on.
      const rest = list.filter((p) => p.id !== e.request.id);
      return [...rest.filter((p) => !p.later), keepShown(list, e.request), ...rest.filter((p) => p.later)];
    });
  });
  useEvent('permission_later', (e) => {
    if (!isMine(e.provider, e.sessionId)) return;
    permissionEvents++;
    // Same objects: a new one would draw the card again and lose what is being typed in it.
    setPermissions((list) => {
      for (const p of list) if (p.toolName === 'AskUserQuestion') p.later = true;
      return [...list];
    });
  });
  useEvent('permission_resolved', (e) => {
    permissionEvents++;
    setPermissions((list) => list.filter((p) => p.id !== e.id));
  });
  let idleTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(idleTimer));
  // Shortly after live messages: the newest page, so a row the live updates skipped shows up
  // in its place even when the agent's state is not known here (a turn started in the terminal).
  let catchUpTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(catchUpTimer));
  const catchUpSoon = (sid: string) => {
    if (catchUpTimer) return;
    catchUpTimer = setTimeout(() => {
      catchUpTimer = undefined;
      if (id() !== sid || !active()) return;
      loadPage(sid, 0)
        .then((page) => id() === sid && receive(page.messages, 'place'))
        .catch(() => undefined);
    }, 1500);
  };
  // While the agent works, the newest page every few seconds: a live update that did not
  // arrive (seen with Claude's progress lines) shows up without reloading the page.
  let workTimer: ReturnType<typeof setInterval> | undefined;
  const stopWorkTimer = () => {
    clearInterval(workTimer);
    workTimer = undefined;
  };
  onCleanup(stopWorkTimer);
  createEffect(() => {
    const sid = id();
    if (!sid || !active() || activity().state === 'idle') return stopWorkTimer();
    if (workTimer) return;
    workTimer = setInterval(() => {
      if (id() !== sid || !active()) return stopWorkTimer();
      loadPage(sid, 0)
        .then((page) => id() === sid && receive(page.messages, 'place'))
        .catch(() => undefined);
    }, 5000);
  });
  useEvent('activity', (e) => {
    if (!isMine(e.provider, e.sessionId)) return;
    activityEvents++;
    setActivity({ state: e.state, tool: e.tool });
    // A turn ended: the newest page brings what the live updates may have missed (a sent message
    // that reached the transcript before this view watched it, an answer written while the server
    // restarted or the socket dropped), merged by id with what is shown.
    if (e.state === 'idle') {
      clearTimeout(idleTimer);
      const sid = e.sessionId;
      idleTimer = setTimeout(() => id() === sid && void refresh(sid), 600);
    }
    if (e.error) setError(t('more.turnError', { agent: providerLabel[e.provider], error: e.error }));
  });
  useReconnect(() => id() && void refresh(id()));

  /** The next older messages (readOlder); `all` reads every older message at once (find in chat, a quote's source). */
  const older = async (all = false) => {
    if (all && !hasMore()) return;
    setLoading(true);
    try {
      const sid = id();
      const page = all ? await loadPage(sid, messages().length, -1) : await readOlder((limit, offset) => loadPage(sid, offset, limit), messages().length);
      if (id() !== sid) return;
      receive(page.messages, 'prepend');
      setHasMore(page.hasMore);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setLoading(false);
    }
  };

  let localCount = 0;
  const send = async (text: string, images: Asset[] = [], extras: SendExtras = {}): Promise<boolean> => {
    setError('');
    const echo: Message = {
      id: 'local:' + ++localCount,
      timestamp: new Date().toISOString(),
      provider: provider(),
      kind: 'text',
      role: 'user',
      content: text,
      images: images.map((a) => ({ url: a.url, mediaType: a.mediaType })),
      // Sent into a running turn: the agent reads it at its next tool call.
      steer: activity().state !== 'idle' && !!id(),
    };
    setPending((list) => [...list, echo]);
    if (echo.steer) {
      // Held for STEER_HOLD_MS: "Annulla" under the bubble takes it back before the agent sees it.
      const kept = await new Promise<boolean>((resolve) => {
        const timer = setTimeout(() => resolve(true), STEER_HOLD_MS);
        setHolding((h) => ({ ...h, [echo.id]: () => (clearTimeout(timer), resolve(false)) }));
      });
      setHolding(({ [echo.id]: _, ...rest }) => rest);
      if (!kept) {
        setPending((list) => list.filter((m) => m.id !== echo.id));
        return false;
      }
    }
    setActivity({ state: 'working' });
    // A message being edited: the server replaces it and what followed (see messageEdit).
    const edit = editFor(provider(), id());
    try {
      const res = await api<SendResult & Partial<EditResult>>(edit ? '/chat/edit' : '/chat/send', {
        method: 'POST',
        json: {
          anchorId: edit?.anchorId,
          provider: provider(),
          sessionId: id() || undefined,
          cwd: session().cwd,
          text,
          images: images.length ? images.map((a) => a.path) : undefined,
          model: extras.model || undefined,
          effort: extras.effort || undefined,
          effortAuto: extras.effortAuto || undefined,
          lang: lang(),
          handoffId: extras.handoffId || undefined,
          switchModel: extras.switchModel || undefined,
          switchEffort: extras.switchEffort || undefined,
          codeMode: provider() === 'claude' && !id() ? codeModeForNewSession() : undefined,
        },
      });
      rememberTerminal(res.provider, res.sessionId, res.terminalId);
      if (edit) editSent(edit, res as EditResult);
      clearAttentionForNew(provider(), session().cwd);
      if (!id()) {
        setCodeModeForNewSession(undefined);
        if (opts.onCreated) opts.onCreated(res.sessionId);
        else sessionCreated(tabKey, res.sessionId);
      }
      return true;
    } catch (e) {
      setPending((list) => list.filter((m) => m.id !== echo.id));
      setActivity({ state: 'idle' });
      if (!id()) clearAttentionForNew(provider(), session().cwd);
      setError(errorText(e));
      return false;
    }
  };

  const stop = async () => {
    try {
      await api('/chat/interrupt', { method: 'POST', json: { provider: provider(), sessionId: id() } });
    } catch (e) {
      setError(errorText(e));
    }
  };

  const answer = async (request: PermissionRequest, body: PermissionAnswer) => {
    await api('/chat/permissions/' + encodeURIComponent(request.id), { method: 'POST', json: body });
    setPermissions((list) => list.filter((p) => p.id !== request.id));
    // An answered question stays in the chat, with its answer (the server keeps it too).
    const answers = (body.updatedInput as { answers?: Record<string, string> } | undefined)?.answers;
    if (request.toolName === 'AskUserQuestion' && body.allow && answers) {
      const input = request.input as { questions?: unknown };
      const q: AnsweredQuestion = { id: request.id, questions: input.questions ?? [], answers, askedAt: request.later ? new Date().toISOString() : request.createdAt, answeredAt: new Date().toISOString() };
      setAnswered((list) => (list.some((x) => x.id === q.id) ? list : [...list, q]));
    }
  };

  /** A question waiting in the terminal; for a new session, only while its first send waits. */
  const attention = () => {
    if (id()) return attentionFor(provider(), id());
    return pending().length ? attentionForNew(provider(), session().cwd) : undefined;
  };
  const dismissAttention = () => (id() ? clearAttention(provider(), id()) : clearAttentionForNew(provider(), session().cwd));
  /** The user has something to answer: a request, a question in the terminal, or the CLI says it waits. */
  const needsYou = () => permissions().length > 0 || !!attention() || activity().state === 'waiting';

  /**
   * The error every turn now ends with: the server shows such a session as waiting (codexfail.go),
   * with nothing to answer. It still takes messages.
   */
  const stuck = () => {
    if (activity().state !== 'waiting' || permissions().length) return undefined;
    const last = messages().at(-1) as (Message & { status?: string }) | undefined;
    return last?.kind === 'task_notification' && last.status === 'error' ? last.summary : undefined;
  };

  const isHeld = (id: string) => !!holding()[id];
  const cancelSteer = (id: string) => holding()[id]?.();
  return { answered, isHeld, cancelSteer, meta, messages, pending, permissions, activity, hasMore, loading, error, setError, attention, dismissAttention, needsYou, stuck, send, stop, answer, older };
}

export type ConversationState = ReturnType<typeof useConversation>;
