import { createEffect, createSignal, For, Match, on, Show, Switch } from 'solid-js';

import { api } from '@/api';
import { renderMarkdown } from '@/markdown';
import type { Message, Page, Session } from '@/types';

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

/** A session's conversation, newest at the bottom, older pages on request. */
export function Conversation(props: { session: Session; onResume: () => void }) {
  const [messages, setMessages] = createSignal<Message[]>([]);
  const [hasMore, setHasMore] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  let scroller!: HTMLDivElement;

  const load = async (offset: number) => {
    setLoading(true);
    try {
      const s = props.session;
      const page = await api<Page>(`/sessions/${s.provider}/${s.id}/messages?limit=${PAGE}&offset=${offset}`);
      return page;
    } finally {
      setLoading(false);
    }
  };

  createEffect(
    on(
      () => props.session.id,
      async () => {
        setMessages([]);
        const page = await load(0);
        setMessages(page.messages);
        setHasMore(page.hasMore);
        queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight));
      },
    ),
  );

  const older = async () => {
    const before = scroller.scrollHeight;
    const page = await load(messages().length);
    setMessages([...page.messages, ...messages()]);
    setHasMore(page.hasMore);
    queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight - before));
  };

  return (
    <section class="conversation">
      <header class="conversation-head">
        <div>
          <strong>{props.session.title || props.session.id}</strong>
          <div class="muted small">{props.session.cwd} · {props.session.provider}{props.session.model ? ` · ${props.session.model}` : ''}</div>
        </div>
        <button class="primary" onClick={props.onResume}>Riprendi nel terminale</button>
      </header>
      <div class="messages" ref={scroller}>
        <Show when={hasMore()}>
          <button class="older" disabled={loading()} onClick={older}>Messaggi precedenti</button>
        </Show>
        <For each={messages()}>{(m) => <MessageView message={m} />}</For>
      </div>
    </section>
  );
}
