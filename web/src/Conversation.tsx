import { createEffect, createSignal, For, Match, on, onCleanup, Show, Switch } from 'solid-js';

import { api, ApiError } from '@/api';
import { Composer } from '@/Composer';
import { unwatch, useEvent, useReconnect, watch } from '@/events';
import { renderMarkdown } from '@/markdown';
import { PermissionCard, type PermissionAnswer } from '@/PermissionCard';
import {
  providerLabel,
  type ActivityState,
  type Message,
  type Page,
  type PermissionRequest,
  type Provider,
  type SendResult,
  type Session,
} from '@/types';

const PAGE = 50;

function stringify(value: unknown): string {
  if (value === undefined || value === null) return '';
  if (typeof value === 'string') return value;
  return JSON.stringify(value, null, 2);
}

function ToolCard(props: { message: Message }) {
  const result = () => props.message.toolResult;
  return (
    <details class="tool" classList={{ error: !!result()?.isError }}>
      <summary>
        <span class="tool-name">{props.message.toolName}</span>
        <span class="muted"> {summaryOf(props.message)}</span>
      </summary>
      <pre>{stringify(props.message.toolInput)}</pre>
      <Show when={result()}>
        <pre class="tool-result">{stringify(result()!.content).slice(0, 20000)}</pre>
      </Show>
    </details>
  );
}

function summaryOf(m: Message): string {
  const input = typeof m.toolInput === 'string' ? safeParse(m.toolInput) : m.toolInput;
  if (input && typeof input === 'object') {
    const o = input as Record<string, unknown>;
    const v = o.file_path ?? o.command ?? o.pattern ?? o.description ?? o.url ?? o.query;
    if (typeof v === 'string') return v.length > 90 ? v.slice(0, 90) + '…' : v;
  }
  return '';
}

function safeParse(s: string): unknown {
  try {
    return JSON.parse(s);
  } catch {
    return s;
  }
}

function MessageView(props: { message: Message }) {
  const m = () => props.message;
  return (
    <Switch fallback={<div class="msg muted small">{m().kind}</div>}>
      <Match when={m().kind === 'text' && m().role === 'user'}>
        <div class="msg user">{m().content}</div>
      </Match>
      <Match when={m().kind === 'text'}>
        {/* eslint-disable-next-line solid/no-innerhtml -- sanitized by DOMPurify */}
        <div class="msg assistant markdown" innerHTML={renderMarkdown(m().content ?? '')} />
      </Match>
      <Match when={m().kind === 'thinking'}>
        <details class="msg thinking">
          <summary class="muted">Ragionamento</summary>
          <div class="markdown" innerHTML={renderMarkdown(m().content ?? '')} />
        </details>
      </Match>
      <Match when={m().kind === 'tool_use'}>
        <ToolCard message={m()} />
      </Match>
      <Match when={m().kind === 'tool_result'}>
        <pre class="msg tool-result" classList={{ error: !!m().isError }}>{stringify(m().content).slice(0, 4000)}</pre>
      </Match>
    </Switch>
  );
}

/** Merges messages by id: a known id replaces its old copy in place, new ones go after (or before, for older pages). */
function mergeMessages(current: Message[], incoming: Message[], where: 'append' | 'prepend'): Message[] {
  const index = new Map(current.map((m, i) => [m.id, i]));
  const next = current.slice();
  const fresh: Message[] = [];
  for (const m of incoming) {
    const at = index.get(m.id);
    if (at !== undefined) next[at] = m;
    else {
      index.set(m.id, -1);
      fresh.push(m);
    }
  }
  return where === 'append' ? [...next, ...fresh] : [...fresh, ...next];
}

type Activity = { state: ActivityState; tool?: string };

function ActivityLine(props: { provider: Provider; activity: Activity }) {
  const text = () => {
    const name = providerLabel[props.provider];
    if (props.activity.state === 'working') return `${name} sta lavorando…${props.activity.tool ? ` (${props.activity.tool})` : ''}`;
    if (props.activity.state === 'waiting') return `${name} aspetta una tua risposta`;
    return '';
  };
  return (
    <div class="activity small" role="status" aria-live="polite">
      <Show when={text()}>
        <span class="spinner" classList={{ paused: props.activity.state === 'waiting' }} aria-hidden="true" />
        {text()}
      </Show>
    </div>
  );
}

const errorText = (e: unknown) => (e instanceof Error ? e.message : 'Errore');

/**
 * A session's conversation, newest at the bottom, older pages on request, kept
 * live through /api/events. A session with an empty id is a new one for
 * session.cwd: its first message creates it and onCreated gets the new id.
 */
export function Conversation(props: { session: Session; onResume: () => void; onCreated: (id: string) => void }) {
  const [messages, setMessages] = createSignal<Message[]>([]);
  const [pending, setPending] = createSignal<Message[]>([]);
  const [permissions, setPermissions] = createSignal<PermissionRequest[]>([]);
  const [activity, setActivity] = createSignal<Activity>({ state: 'idle' });
  const [hasMore, setHasMore] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  const [error, setError] = createSignal('');
  let scroller!: HTMLDivElement;
  let pinned = true;

  const id = () => props.session.id;
  const provider = () => props.session.provider;
  const isMine = (p: string | undefined, sessionId: string) => !!id() && sessionId === id() && (p === undefined || p === provider());

  const scrollToBottom = () => queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight));

  const loadPage = (sessionId: string, offset: number) =>
    api<Page>(`/sessions/${provider()}/${sessionId}/messages?limit=${PAGE}&offset=${offset}`);

  /** Received messages: replace their old copies, and drop the local echo of a user message the server now has. */
  const receive = (incoming: Message[], where: 'append' | 'prepend') => {
    setMessages((current) => mergeMessages(current, incoming, where));
    const sent = new Set(incoming.filter((m) => m.role === 'user' && m.kind === 'text').map((m) => (m.content ?? '').trim()));
    if (sent.size) setPending((list) => list.filter((m) => !sent.has((m.content ?? '').trim())));
  };

  /** The newest page and the open permission requests, merged with what is already shown. */
  const refresh = async (sessionId: string) => {
    setLoading(true);
    try {
      const [page, open] = await Promise.all([
        loadPage(sessionId, 0).catch((e: unknown) => {
          // A session just started may have no transcript yet.
          if (e instanceof ApiError && e.status === 404) return undefined;
          throw e;
        }),
        api<PermissionRequest[]>(`/chat/permissions?provider=${provider()}&sessionId=${encodeURIComponent(sessionId)}`),
      ]);
      if (id() !== sessionId) return;
      if (page) {
        receive(page.messages, 'prepend');
        setHasMore(page.hasMore);
      }
      setPermissions(open ?? []);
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
        setActivity({ state: 'idle' });
        setHasMore(false);
        setError('');
        pinned = true;
      }
      // Watch first, then load: whatever arrives in between is merged by id.
      watch(provider(), current || undefined);
      if (current) void refresh(current).then(() => pinned && scrollToBottom());
    }),
  );
  onCleanup(() => id() && unwatch(provider(), id()));

  useEvent('messages', (e) => isMine(e.provider, e.sessionId) && receive(e.messages, 'append'));
  useEvent('permission', (e) => {
    if (!isMine(e.request.provider, e.request.sessionId)) return;
    setPermissions((list) => [...list.filter((p) => p.id !== e.request.id), e.request]);
  });
  useEvent('permission_resolved', (e) => setPermissions((list) => list.filter((p) => p.id !== e.id)));
  useEvent('activity', (e) => isMine(e.provider, e.sessionId) && setActivity({ state: e.state, tool: e.tool }));
  useReconnect(() => id() && void refresh(id()));

  // Stay at the bottom while the user is there.
  createEffect(
    on([messages, pending, permissions, activity], () => {
      if (pinned) scrollToBottom();
    }),
  );
  const onScroll = () => {
    pinned = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 48;
  };

  const older = async () => {
    const before = scroller.scrollHeight;
    setLoading(true);
    try {
      const page = await loadPage(id(), messages().length);
      receive(page.messages, 'prepend');
      setHasMore(page.hasMore);
      queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight - before));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setLoading(false);
    }
  };

  let localCount = 0;
  const send = async (text: string): Promise<boolean> => {
    setError('');
    const echo: Message = { id: `local:${++localCount}`, timestamp: new Date().toISOString(), provider: provider(), kind: 'text', role: 'user', content: text };
    setPending((list) => [...list, echo]);
    setActivity({ state: 'working' });
    pinned = true;
    try {
      const res = await api<SendResult>('/chat/send', {
        method: 'POST',
        json: { provider: provider(), sessionId: id() || undefined, cwd: props.session.cwd, text },
      });
      if (!id()) props.onCreated(res.sessionId);
      return true;
    } catch (e) {
      setPending((list) => list.filter((m) => m.id !== echo.id));
      setActivity({ state: 'idle' });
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
    await api(`/chat/permissions/${encodeURIComponent(request.id)}`, { method: 'POST', json: body });
    setPermissions((list) => list.filter((p) => p.id !== request.id));
  };

  return (
    <section class="conversation">
      <header class="conversation-head">
        <div>
          <strong>{props.session.title || (id() ? id() : `Nuova sessione ${providerLabel[provider()]}`)}</strong>
          <div class="muted small">
            {props.session.cwd} · {provider()}
            {props.session.model ? ` · ${props.session.model}` : ''}
          </div>
        </div>
        <Show when={id()}>
          <button class="primary" onClick={() => props.onResume()}>
            Riprendi nel terminale
          </button>
        </Show>
      </header>
      <div class="messages" ref={scroller} onScroll={onScroll}>
        <Show when={hasMore()}>
          <button class="older" disabled={loading()} onClick={older}>
            Messaggi precedenti
          </button>
        </Show>
        <Show when={!id() && !pending().length}>
          <p class="hint">Scrivi il primo messaggio per avviare la sessione.</p>
        </Show>
        <For each={messages()}>{(m) => <MessageView message={m} />}</For>
        <For each={pending()}>{(m) => <div class="msg user pending">{m.content}</div>}</For>
        <For each={permissions()}>{(p) => <PermissionCard request={p} onRespond={(body) => answer(p, body)} />}</For>
      </div>
      <Show when={error()}>
        <p class="error banner" role="alert">
          {error()}
        </p>
      </Show>
      <ActivityLine provider={provider()} activity={activity()} />
      <Composer provider={provider()} working={activity().state !== 'idle'} onSend={send} onStop={stop} />
    </section>
  );
}
