import { createMemo, createSignal, For, Match, Show, Switch } from 'solid-js';

import { isSpoken, keepFrom } from '@/chatWindow';
import { clip, stringify } from '@/format';
import { effortLabel } from '@/agents';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { EditingNote, MessageActions, useLongPress } from '@/MessageActions';
import { isEditTool, MessageDiff } from '@/MessageDiff';
import { MessageMarkdown } from '@/MessageMarkdown';
import { UsageLine } from '@/SessionMeters';
import { MessageFiles, type MessageFile } from '@/AttachmentFiles';
import { MessageImages } from '@/MessageImages';
import { OutputFiles } from '@/OutputFiles';
import { turnLeftByMessage, useTurnLeftEvents } from '@/turnLeft';
import { fullPath } from '@/fsStat';
import { SubagentThread } from '@/SubagentThread';
import { toolLabel } from '@/tools';
import type { Message } from '@/types';
import { SpeakButton } from '@/ComposerExtras';
import { isTodoTool, isWorkflowTool } from '@/chatView';
import { AgentBadge } from '@/AgentBadge';
import { isLocalAgentTool, LocalAgentRow } from '@/LocalAgentUI';
import { ChatViewLazyRow } from '@/ChatViewRow';
import { ChatViewCitations, ChatViewTodoBody, ChatViewWorkflow, todoSummary } from '@/ChatViewTools';
import { isSessionTool, SessionLaunchCard } from '@/sessionLaunch';
import { AnsweredQuestionCard, readQuestions } from '@/AnsweredQuestion';
import { attachedFiles, mentionedMedia } from '@/mentionedFiles';
import type { AnsweredQuestion } from '@/types';

/** Where the messages belong: the folder for short paths, the session for its subagents. */
export type ListContext = { cwd: string; sessionId?: string; onOpenSubagent?: (agentId: string) => void };

/** A message on its own, or a run of work (tool calls, results, reasoning) shown as one group. */
type Item =
  | { kind: 'message'; key: string; message: Message }
  | { kind: 'session'; key: string; message: Message }
  | { kind: 'answered'; key: string; item: AnsweredQuestion }
  | { kind: 'work'; key: string; messages: Message[] };

/** The person's answer to a question the session went on without. */
const isLaterAnswer = (m: Message) => m.kind === 'task_notification' && (m as Message & { status?: string }).status === 'answer';

const isWork = (m: Message) => m.kind === 'tool_use' || m.kind === 'tool_result' || m.kind === 'thinking';

function group(list: Message[]): Item[] {
  const out: Item[] = [];
  for (const m of list) {
    const last = out[out.length - 1];
    // Another session opened or written to: its own card, between the steps around it.
    if (isSessionTool(m)) out.push({ kind: 'session', key: 's:' + m.id, message: m });
    else if (!isWork(m)) out.push({ kind: 'message', key: m.id, message: m });
    else if (last?.kind === 'work') last.messages.push(m);
    else out.push({ kind: 'work', key: 'w:' + m.id, messages: [m] });
  }
  return out;
}

function same(a: Item, b: Item): boolean {
  if ((a.kind === 'message' && b.kind === 'message') || (a.kind === 'session' && b.kind === 'session')) return a.message === b.message;
  if (a.kind === 'answered' && b.kind === 'answered') return a.item === b.item;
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
    const l = toolLabel(m(), props.ctx.cwd);
    return isTodoTool(m()) ? { ...l, target: todoSummary(m()) || l.target } : l;
  };
  const agentId = () => (m().kind === 'tool_use' && props.ctx.sessionId ? m().agentId : undefined);
  const threadKey = () => 'sa:' + m().id;
  const result = () => m().toolResult;
  return (
    <Show when={!isLocalAgentTool(m())} fallback={<LocalAgentRow message={m()} sessionId={props.ctx.sessionId} open={props.open.isOpen(key())} onToggle={() => props.open.toggle(key())} />}>
    <Show when={!isWorkflowTool(m())} fallback={<ChatViewWorkflow message={m()} open={props.open.isOpen(key())} onToggle={() => props.open.toggle(key())} />}>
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
              <MessageMarkdown class="markdown thinking" text={m().content ?? ''} cwd={props.ctx.cwd} />
            </Match>
            <Match when={m().kind === 'tool_result'}>
              <pre class="code-block" classList={{ error: hasError(m()) }}>{stringify(m().content).slice(0, 4000)}</pre>
            </Match>
            <Match when={m().kind === 'tool_use'}>
              {/* An edit shows its diff (CodeCLI's ToolDiffViewer), its input folded under it; other tools their input. */}
              {/* A checklist (TodoWrite, a Codex plan) shows its items: pending, in progress, done. */}
              <Show when={isEditTool(m())} fallback={isTodoTool(m()) ? <ChatViewTodoBody message={m()} /> : <pre class="code-block">{stringify(m().toolInput)}</pre>}>
                <MessageDiff message={m()} cwd={props.ctx.cwd} />
                <details class="msg-input">
                  <summary>{t('msg.input')}</summary>
                  <pre class="code-block">{stringify(m().toolInput)}</pre>
                </details>
              </Show>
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
              <Show when={result() && ((!isEditTool(m()) && !isTodoTool(m())) || result()?.isError)}>
                <pre class="code-block" classList={{ error: !!result()?.isError }}>{stringify(result()?.content).slice(0, 20000)}</pre>
              </Show>
            </Match>
          </Switch>
        </div>
      </Show>
    </div>
    </Show>
    </Show>
  );
}

const FOLD = 1;

/** A run of work: one step shows its own row, two or more fold into one summary line that opens them. */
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

/** The handoff GodCLI puts before the first message after a switch: [handoff, rest] or null. */
function splitHandoff(text: string): [string, string] | null {
  if (!/^Passaggio di consegne /.test(text)) return null;
  const at = text.lastIndexOf('\n\n---\n\n');
  if (at < 0) return null;
  return [text.slice(0, at), text.slice(at + 7)];
}

/** A person's message; a handoff before it is folded, so only what they wrote shows. */
function UserText(props: { text: string }) {
  const split = () => splitHandoff(props.text);
  return (
    <Show when={split()} fallback={<UserLines text={props.text} />}>
      {(s) => (
        <>
          <details class="msg-handoff">
            <summary>{t('cv.handoff')}</summary>
            <MessageMarkdown class="markdown" text={s()[0]} />
          </details>
          <UserLines text={s()[1]} />
        </>
      )}
    </Show>
  );
}

/** A person's message as written, with the lines that start with ">" shown as a quote. */
function UserLines(props: { text: string }) {
  const parts = () => {
    const out: { quote: boolean; text: string }[] = [];
    for (const line of props.text.split('\n')) {
      const q = /^\s*>/.test(line);
      const text = q ? line.replace(/^\s*> ?/, '') : line;
      const last = out[out.length - 1];
      if (last && last.quote === q) last.text += '\n' + text;
      else out.push({ quote: q, text });
    }
    return out;
  };
  return (
    <For each={parts()}>
      {(p) => (p.quote ? <blockquote class="user-quote">{p.text}</blockquote> : <>{p.text.replace(/^\n+|\n+$/g, '')}</>)}
    </For>
  );
}

/** The result of a cloud run, given to the session: one line, the output only when opened. */
function CloudNote(props: { text: string }) {
  const end = () => /exit code (\d+)(?:, (\d+) s)?/.exec(props.text.split('\n', 1)[0]!);
  const command = () => /^Command: (.*)$/m.exec(props.text)?.[1] ?? '';
  const outcome = () => {
    const e = end();
    if (!e) return t('cv.cloudFailed');
    const s = Number(e[2] ?? -1);
    const time = s < 0 ? '' : s < 60 ? s + ' s' : Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');
    return [e[1] === '0' ? t('cv.cloudOk') : t('cv.cloudExit', { code: e[1]! }), time].filter(Boolean).join(' · ');
  };
  return (
    <details class="msg agent-note">
      <summary>
        <b>{t('cv.cloudRun')}</b>{' '}
        <span>
          {outcome()} · {command()}
        </span>
      </summary>
      <div>{props.text}</div>
    </details>
  );
}

/** A text message with its actions (copy, edit, fork: see MessageActions); a long press on a phone opens them. */
function MessageView(props: { message: Message; ctx: ListContext; files?: string[]; left?: string[] }) {
  const m = () => props.message;
  const [sheet, setSheet] = createSignal(false);
  const press = useLongPress(() => setSheet(true));
  const answer = createMemo(() => attachedFiles(m().content ?? '', props.ctx.cwd));
  /**
   * The cards under an answer: Claude attaches the files it chooses. The other agents are not told how,
   * so theirs stay the files the turn wrote and the media and PDFs the answer names.
   */
  const cards = createMemo(() => {
    if (m().kind === 'text' && m().role !== 'user' && m().provider === 'claude') return answer().paths;
    if (m().kind !== 'text' || m().role === 'user') return props.files ?? [];
    return [...(props.files ?? []), ...mentionedMedia(m().content ?? '', props.ctx.cwd)];
  });
  const place = {
    get sessionId() {
      return props.ctx.sessionId;
    },
    get cwd() {
      return props.ctx.cwd;
    },
  };
  return (
    <Switch fallback={<div class="msg note">{m().summary || m().content || m().kind}</div>}>
      <Match when={m().kind === 'task_notification' && (m() as Message & { status?: string }).status === 'effort'}>
        <div class="msg note">{t('cv.effortSet', { level: effortLabel(m().content ?? '') })}</div>
      </Match>
      <Match when={m().kind === 'task_notification' && (m() as Message & { status?: string }).status === 'agent'}>
        <details class="msg agent-note">
          <summary>
            <b>{t('cv.fromAgent')}</b> <span>{m().summary}</span>
          </summary>
          <div>{m().content}</div>
        </details>
      </Match>
      <Match when={m().kind === 'task_notification' && (m() as Message & { status?: string }).status === 'permission'}>
        <details class="msg agent-note">
          <summary>
            <b>{t('cv.permission')}</b> <span>{m().summary}</span>
          </summary>
          <div>{m().content}</div>
        </details>
      </Match>
      <Match when={m().kind === 'task_notification' && (m() as Message & { status?: string }).status === 'error'}>
        <div class="msg note">{t('cv.turnFailed', { reason: m().summary ?? '' })}</div>
      </Match>
      <Match when={m().kind === 'task_notification' && (m() as Message & { status?: string }).status === 'care'}>
        <details class="msg agent-note">
          <summary>
            <b>GodCLI</b> <span>{m().summary}</span>
          </summary>
          <div>{m().content}</div>
        </details>
      </Match>
      <Match when={m().kind === 'task_notification' && (m() as Message & { status?: string }).status === 'cloud'}>
        <CloudNote text={m().content ?? ''} />
      </Match>
      <Match when={m().kind === 'text' && m().role === 'user'}>
        <MessageImages images={m().images} align="end" />
        <MessageFiles files={(m() as Message & { files?: MessageFile[] }).files} align="end" />
        <Show when={m().content}>
          <div class="msg-block user">
            <EditingNote message={m()} sessionId={props.ctx.sessionId} />
            <div class="msg user" {...press}>
              <UserText text={m().content ?? ''} />
            </div>
            <MessageActions message={m()} place={place} sheet={sheet} setSheet={setSheet} />
          </div>
        </Show>
      </Match>
      <Match when={m().kind === 'text' && (m() as Message & { isCompactSummary?: boolean }).isCompactSummary}>
        {/* The summary Claude writes when it compacts is its own context, not an answer: folded. */}
        <details class="msg-compact">
          <summary>{t('cv.compacted')}</summary>
          <MessageMarkdown class="msg assistant markdown" text={m().content ?? ''} cwd={props.ctx.cwd} />
        </details>
      </Match>
      <Match when={m().kind === 'text'}>
        <div class="msg-block assistant with-agent" {...press}>
          <AgentBadge provider={m().provider} model={m().model} />
          <MessageMarkdown class={'msg assistant markdown' + (m().isError ? ' error' : '')} text={m().provider === 'claude' ? answer().text : (m().content ?? '')} cwd={props.ctx.cwd} />
          <ChatViewCitations message={m()} />
          <MessageImages images={m().images} />
          <Show when={cards().length}>
            <OutputFiles paths={cards()} cwd={props.ctx.cwd} attached={m().provider === 'claude'} />
          </Show>
          <Show when={props.left?.length}>
            <details class="turn-left">
              <summary>{t('turn.left', { n: props.left!.length })}</summary>
              <ul>
                <For each={props.left}>{(x) => <li>{x}</li>}</For>
              </ul>
            </details>
          </Show>
          <MessageActions message={m()} place={place} sheet={sheet} setSheet={setSheet}>
            <SpeakButton id={m().id} text={m().provider === 'claude' ? answer().text : (m().content ?? '')} />
            <UsageLine usage={m().responseUsage} />
          </MessageActions>
        </div>
      </Match>
    </Switch>
  );
}

/**
 * The conversation's messages, with runs of tool calls grouped and folded.
 * Rows far from the visible part keep only their height (ChatViewLazyRow).
 */
/** When an item was written, for placing the answered questions among them. */
const itemTime = (it: Item) => Date.parse((it.kind === 'work' ? it.messages[0]?.timestamp : it.kind === 'answered' ? it.item.askedAt : it.message.timestamp) ?? '');

/**
 * The answered questions put where they were asked: before the first item written after. A question
 * the transcript has as its own AskUserQuestion step (outside Code Mode) is shown once, as the card.
 */
function placeAnswered(items: Item[], answered: AnsweredQuestion[]): Item[] {
  if (!answered.length) return items;
  const firstOf = (q: AnsweredQuestion) => readQuestions(q.questions)[0]?.question ?? '';
  const asked = new Set(answered.map(firstOf).filter(Boolean));
  const shown = items
    .map((it) => {
      if (it.kind !== 'work') return it;
      const rest = it.messages.filter((m) => !(m.kind === 'tool_use' && m.toolName === 'AskUserQuestion' && asked.has(readQuestions((m.toolInput as { questions?: unknown })?.questions)[0]?.question ?? '')));
      return rest.length === it.messages.length ? it : rest.length ? { ...it, messages: rest } : undefined;
    })
    .filter((it): it is Item => !!it);
  const out: Item[] = [];
  // The answer to a question the session went on without reached it as a message: the card takes its place.
  const byRow = new Map<string, AnsweredQuestion>();
  for (const it of shown) {
    if (it.kind !== 'message' || !isLaterAnswer(it.message)) continue;
    const text = it.message.content ?? '';
    const at = itemTime(it);
    const far = (q: AnsweredQuestion) => Math.abs(Date.parse(q.answeredAt) - at) || 0;
    const taken = new Set([...byRow.values()].map((q) => q.id));
    const q = answered.filter((a) => !taken.has(a.id) && firstOf(a) && text.includes('«' + firstOf(a) + '»')).sort((a, b) => far(a) - far(b))[0];
    if (q) byRow.set(it.key, q);
  }
  const placed = new Set([...byRow.values()].map((q) => q.id));
  const queue = answered.filter((q) => !placed.has(q.id)).sort((a, b) => Date.parse(a.askedAt) - Date.parse(b.askedAt));
  for (const it of shown) {
    const at = itemTime(it);
    while (queue.length && Number.isFinite(at) && Date.parse(queue[0].askedAt) < at) {
      const q = queue.shift()!;
      out.push({ kind: 'answered', key: 'q:' + q.id, item: q });
    }
    const own = byRow.get(it.key);
    out.push(own ? { kind: 'answered', key: 'q:' + own.id, item: own } : it);
  }
  for (const q of queue) out.push({ kind: 'answered', key: 'q:' + q.id, item: q });
  return out;
}

export function MessageList(props: { messages: Message[]; answered?: AnsweredQuestion[]; cwd: string; sessionId?: string; onOpenSubagent?: (agentId: string) => void }) {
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
  /**
   * The files each turn wrote (its edit tools), given to the last answer of the turn: they show
   * as cards under it. A turn ends at the person's next message.
   */
  useTurnLeftEvents();
  const turnLeft = createMemo(() => turnLeftByMessage(props.sessionId, props.messages));
  const turnFiles = createMemo(() => {
    const out = new Map<string, string[]>();
    let files: string[] = [];
    let last = '';
    const end = () => {
      if (last && files.length) out.set(last, files);
      files = [];
      last = '';
    };
    for (const m of props.messages) {
      if (m.kind === 'text' && m.role === 'user') end();
      else if (m.kind === 'text') last = m.id;
      else if (isEditTool(m)) {
        const input = (m.toolInput ?? {}) as Record<string, unknown>;
        const p = String(input.file_path ?? input.path ?? input.notebook_path ?? '');
        const abs = p && fullPath(p, props.cwd);
        if (abs && !files.includes(abs)) files.push(abs);
      }
    }
    end();
    return out;
  });
  const items = createMemo(() => {
    const next = new Map<string, Item>();
    const out = placeAnswered(group(props.messages), props.answered ?? []).map((it) => {
      const prev = cache.get(it.key);
      const kept = prev && same(prev, it) ? prev : it;
      next.set(it.key, kept);
      return kept;
    });
    cache = next;
    return out;
  });
  // The last messages and the rows among them are always drawn, wherever the view is.
  const keptFrom = createMemo(() => keepFrom(items(), (it) => it.kind === 'message' && isSpoken(it.message)));
  return (
    <For each={items()}>
      {(it, i) => (
        <ChatViewLazyRow keep={i() >= keptFrom()} timestamp={it.kind === 'work' ? it.messages[0]?.timestamp : it.kind === 'answered' ? it.item.askedAt : it.message.timestamp}>
          {it.kind === 'work' ? (
            <WorkGroup item={it} ctx={ctx} open={open} />
          ) : it.kind === 'session' ? (
            <SessionLaunchCard message={it.message} />
          ) : it.kind === 'answered' ? (
            <AnsweredQuestionCard item={it.item} />
          ) : (
            <MessageView message={it.message} ctx={ctx} files={turnFiles().get(it.message.id)} left={turnLeft().get(it.message.id)} />
          )}
        </ChatViewLazyRow>
      )}
    </For>
  );
}
