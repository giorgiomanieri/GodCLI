import { createMemo, createSignal, For, Match, Show, Switch } from 'solid-js';

import { clip, stringify } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { renderMarkdown } from '@/markdown';
import { UsageLine } from '@/SessionMeters';
import { MessageImages } from '@/MessageImages';
import { SubagentThread } from '@/SubagentThread';
import { toolLabel } from '@/tools';
import type { Message } from '@/types';
import { SpeakButton } from '@/ComposerExtras';

/** Where the messages belong: the folder for short paths, the session for its subagents. */
export type ListContext = { cwd: string; sessionId?: string; onOpenSubagent?: (agentId: string) => void };

/** A message on its own, or a run of work (tool calls, results, reasoning) shown as one group. */
type Item = { kind: 'message'; key: string; message: Message } | { kind: 'work'; key: string; messages: Message[] };

const isWork = (m: Message) => m.kind === 'tool_use' || m.kind === 'tool_result' || m.kind === 'thinking';

function group(list: Message[]): Item[] {
  const out: Item[] = [];
  for (const m of list) {
    const last = out[out.length - 1];
    if (!isWork(m)) out.push({ kind: 'message', key: m.id, message: m });
    else if (last?.kind === 'work') last.messages.push(m);
    else out.push({ kind: 'work', key: 'w:' + m.id, messages: [m] });
  }
  return out;
}

function same(a: Item, b: Item): boolean {
  if (a.kind === 'message' && b.kind === 'message') return a.message === b.message;
  if (a.kind === 'work' && b.kind === 'work') return a.messages.length === b.messages.length && a.messages.every((m, i) => m === b.messages[i]);
  return false;
}

type Toggle = { isOpen: (key: string) => boolean; toggle: (key: string) => void };

const hasError = (m: Message) => !!m.isError || !!m.toolResult?.isError;

/** One line of work: icon, tool and target; a click shows input and result. */
function WorkRow(props: { message: Message; ctx: ListContext; open: Toggle }) {
  const m = () => props.message;
  const key = () => 'r:' + m().id;
  const label = () => {
    if (m().kind === 'thinking') return { name: t('work.thinking'), target: clip(m().content ?? '', 90), icon: 'sparkle' as const };
    if (m().kind === 'tool_result') return { name: t('work.result'), target: clip(stringify(m().content), 90), icon: 'check' as const };
    return toolLabel(m(), props.ctx.cwd);
  };
  const agentId = () => (m().kind === 'tool_use' && props.ctx.sessionId ? m().agentId : undefined);
  const threadKey = () => 'sa:' + m().id;
  const result = () => m().toolResult;
  return (
    <div class="work-row" classList={{ error: hasError(m()) }}>
      <button type="button" class="work-line" aria-expanded={props.open.isOpen(key())} onClick={() => props.open.toggle(key())}>
        <Icon name={hasError(m()) ? 'alert' : label().icon} size={14} />
        <span class="work-name">{label().name}</span>
        <Show when={label().target}>
          <span class="work-target">{label().target}</span>
        </Show>
        <Show when={hasError(m())}>
          <span class="work-flag">{t('work.error')}</span>
        </Show>
        <Show when={agentId()}>
          <span class="work-chip">{t('work.subagent')}</span>
        </Show>
        <Icon name="chevron" size={14} class="chev" />
      </button>
      <Show when={props.open.isOpen(key())}>
        <div class="work-body">
          <Switch>
            <Match when={m().kind === 'thinking'}>
              {/* sanitized by DOMPurify in renderMarkdown */}
              <div class="markdown thinking" innerHTML={renderMarkdown(m().content ?? '')} />
            </Match>
            <Match when={m().kind === 'tool_result'}>
              <pre class="code-block" classList={{ error: hasError(m()) }}>{stringify(m().content).slice(0, 4000)}</pre>
            </Match>
            <Match when={m().kind === 'tool_use'}>
              <pre class="code-block">{stringify(m().toolInput)}</pre>
              <Show when={agentId()}>
                {(aid) => (
                  <div class="subagent-actions">
                    <button type="button" class="btn sm" aria-expanded={props.open.isOpen(threadKey())} onClick={() => props.open.toggle(threadKey())}>
                      <Icon name="bot" size={14} />
                      {props.open.isOpen(threadKey()) ? t('work.hideSub') : t('work.showSub')}
                    </button>
                    <Show when={props.ctx.onOpenSubagent}>
                      {(openPanel) => (
                        <button type="button" class="btn ghost sm" onClick={() => openPanel()(aid())}>
                          <Icon name="panel" size={14} /> {t('work.openPanel')}
                        </button>
                      )}
                    </Show>
                  </div>
                )}
              </Show>
              <Show when={agentId() && props.open.isOpen(threadKey())}>
                <SubagentThread sessionId={props.ctx.sessionId ?? ''} agentId={agentId() ?? ''} cwd={props.ctx.cwd} />
              </Show>
              <Show when={result()}>
                <pre class="code-block" classList={{ error: !!result()?.isError }}>{stringify(result()?.content).slice(0, 20000)}</pre>
              </Show>
            </Match>
          </Switch>
        </div>
      </Show>
    </div>
  );
}

const FOLD = 3;

/** A run of work: up to three rows shown, a longer run folded into one summary line. */
function WorkGroup(props: { item: Extract<Item, { kind: 'work' }>; ctx: ListContext; open: Toggle }) {
  const list = () => props.item.messages;
  const summary = () => {
    const counts = new Map<string, number>();
    for (const m of list()) {
      const name = m.kind === 'thinking' ? t('work.thinking') : m.kind === 'tool_result' ? t('work.result') : m.toolName || t('common.tool');
      counts.set(name, (counts.get(name) ?? 0) + 1);
    }
    return Array.from(counts, ([n, c]) => (c > 1 ? n + ' ×' + c : n)).join(' · ');
  };
  const errors = () => list().filter(hasError).length;
  const folded = () => list().length > FOLD && !props.open.isOpen(props.item.key);
  return (
    <div class="work">
      <Show
        when={!folded()}
        fallback={
          <button type="button" class="work-line work-summary" aria-expanded="false" onClick={() => props.open.toggle(props.item.key)}>
            <Icon name="tool" size={14} />
            <span class="work-name">{t('work.steps', { count: list().length })}</span>
            <span class="work-target">{summary()}</span>
            <Show when={errors()}>
              <span class="work-flag">{t('work.errors', { count: errors() })}</span>
            </Show>
            <Icon name="chevron" size={14} class="chev" />
          </button>
        }
      >
        <Show when={list().length > FOLD}>
          <button type="button" class="work-fold" onClick={() => props.open.toggle(props.item.key)}>
            {t('work.fold')}
          </button>
        </Show>
        <For each={list()}>{(m) => <WorkRow message={m} ctx={props.ctx} open={props.open} />}</For>
      </Show>
    </div>
  );
}

function MessageView(props: { message: Message }) {
  const m = () => props.message;
  return (
    <Switch fallback={<div class="msg note">{m().summary || m().content || m().kind}</div>}>
      <Match when={m().kind === 'text' && m().role === 'user'}>
        <MessageImages images={m().images} align="end" />
        <Show when={m().content}>
          <div class="msg user">{m().content}</div>
        </Show>
      </Match>
      <Match when={m().kind === 'text'}>
        {/* sanitized by DOMPurify in renderMarkdown */}
        <div class="msg assistant markdown" classList={{ error: !!m().isError }} innerHTML={renderMarkdown(m().content ?? '')} />
        <MessageImages images={m().images} />
        <div class="msg-tools">
          <SpeakButton id={m().id} text={m().content ?? ''} />
          <UsageLine usage={m().responseUsage} />
        </div>
      </Match>
    </Switch>
  );
}

/** The conversation's messages, with runs of tool calls grouped and folded. */
export function MessageList(props: { messages: Message[]; cwd: string; sessionId?: string; onOpenSubagent?: (agentId: string) => void }) {
  const ctx: ListContext = {
    get cwd() {
      return props.cwd;
    },
    get sessionId() {
      return props.sessionId;
    },
    get onOpenSubagent() {
      return props.onOpenSubagent;
    },
  };
  const [opened, setOpened] = createSignal<ReadonlySet<string>>(new Set());
  const open: Toggle = {
    isOpen: (key) => opened().has(key),
    toggle: (key) => {
      const next = new Set(opened());
      if (next.has(key)) next.delete(key);
      else next.add(key);
      setOpened(next);
    },
  };
  // Items that did not change keep their object, so their rows are not rebuilt.
  let cache = new Map<string, Item>();
  const items = createMemo(() => {
    const next = new Map<string, Item>();
    const out = group(props.messages).map((it) => {
      const prev = cache.get(it.key);
      const kept = prev && same(prev, it) ? prev : it;
      next.set(it.key, kept);
      return kept;
    });
    cache = next;
    return out;
  });
  return (
    <For each={items()}>
      {(it) => (it.kind === 'work' ? <WorkGroup item={it} ctx={ctx} open={open} /> : <MessageView message={it.message} />)}
    </For>
  );
}
