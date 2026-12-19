import { createEffect, createMemo, createSignal, createUniqueId, For, onCleanup, Show } from 'solid-js';

import { t } from '@/i18n';
import { Icon } from '@/icons';
import { parseInput } from '@/tools';
import type { Message } from '@/types';

/** How long the full bar stays once the last activity is done. */
const DONE_MS = 5000;

export type TodoStatus = 'pending' | 'in_progress' | 'completed';
export type Todo = { id?: string; content: string; status: TodoStatus; activeForm?: string };
/** The agent's list of activities, and whether a message was sent after it, which may have left it behind. */
export type TaskProgress = { todos: Todo[]; isFollowed: boolean };

const STATUSES: ReadonlySet<string> = new Set(['pending', 'in_progress', 'completed']);

const str = (v: unknown) => (typeof v === 'string' ? v : '');

/** The items of a TodoWrite call (Claude's, and Codex's update_plan as the server turns it). */
function todosOf(input: Record<string, unknown>): Todo[] | undefined {
  if (!Array.isArray(input.todos)) return undefined;
  const out: Todo[] = [];
  for (const raw of input.todos) {
    if (!raw || typeof raw !== 'object') continue;
    const r = raw as Record<string, unknown>;
    const content = str(r.content);
    if (!content || !STATUSES.has(str(r.status))) continue;
    out.push({ id: str(r.id) || undefined, content, status: str(r.status) as TodoStatus, activeForm: str(r.activeForm) || undefined });
  }
  return out;
}

/** The text of a tool's result, whatever shape it came in. */
function resultText(m: Message): string {
  const c = m.toolResult?.content;
  if (typeof c === 'string') return c;
  if (Array.isArray(c)) return c.map((part) => (typeof part === 'string' ? part : str((part as Record<string, unknown>)?.text))).join(' ');
  return '';
}

/**
 * The latest list of activities in the transcript, or null without one. A list
 * comes whole from a TodoWrite call, or is built from Claude's TaskCreate and
 * TaskUpdate calls (a task's id is read from "Task #3 created", else counted).
 * Used by Conversation for the bar above the composer.
 */
export function findTaskProgress(messages: Message[]): TaskProgress | null {
  let todos: Todo[] = [];
  let lastChange = -1;
  let counter = 0;
  messages.forEach((m, index) => {
    if (m.kind !== 'tool_use' || !m.toolName) return;
    const input = parseInput(m.toolInput);
    if (m.toolName === 'TodoWrite') {
      const list = todosOf(input);
      if (!list) return;
      todos = list;
      lastChange = index;
    } else if (m.toolName === 'TaskCreate') {
      const content = str(input.subject) || str(input.description);
      if (!content) return;
      const id = /Task #(\w+)/.exec(resultText(m))?.[1] ?? String(++counter);
      const n = Number(id);
      if (Number.isFinite(n) && n > counter) counter = n;
      todos = [...todos.filter((x) => x.id !== id), { id, content, status: 'pending', activeForm: str(input.activeForm) || undefined }];
      lastChange = index;
    } else if (m.toolName === 'TaskUpdate') {
      const id = str(input.taskId) || (typeof input.taskId === 'number' ? String(input.taskId) : '');
      const at = todos.findIndex((x) => x.id === id);
      if (at < 0) return;
      const status = str(input.status);
      if (status === 'deleted') todos = todos.filter((_, i) => i !== at);
      else {
        const cur = todos[at];
        const next: Todo = {
          ...cur,
          status: STATUSES.has(status) ? (status as TodoStatus) : cur.status,
          content: str(input.subject) || cur.content,
          activeForm: str(input.activeForm) || cur.activeForm,
        };
        todos = todos.map((x, i) => (i === at ? next : x));
      }
      lastChange = index;
    }
  });
  if (lastChange < 0 || todos.length === 0) return null;
  const isFollowed = messages.slice(lastChange + 1).some((m) => m.kind === 'text' && m.role === 'user');
  return { todos, isFollowed };
}

/**
 * How far the agent is in its list of activities: one segment each, filled as
 * they are completed, and the list itself on a click. Nothing is drawn without
 * a list, nor for one already complete or left behind when the session was
 * opened; a list just completed shows for a few seconds. Rendered by
 * Conversation above the composer (keyed by session, so state starts over).
 */
export function TaskProgressBar(props: { messages: Message[]; working: boolean }) {
  const listId = createUniqueId();
  const [open, setOpen] = createSignal(false);
  const [celebrating, setCelebrating] = createSignal(false);
  let wasUnfinished = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));

  const progress = createMemo(() => findTaskProgress(props.messages));
  const todos = () => progress()?.todos ?? [];
  const done = () => todos().filter((x) => x.status === 'completed').length;
  const complete = () => todos().length > 0 && done() === todos().length;
  const unfinished = () => todos().length > 0 && !complete();

  createEffect(() => {
    if (unfinished()) {
      wasUnfinished = true;
      clearTimeout(timer);
      setCelebrating(false);
      return;
    }
    if (!complete() || !wasUnfinished) return;
    wasUnfinished = false;
    setCelebrating(true);
    clearTimeout(timer);
    timer = setTimeout(() => setCelebrating(false), DONE_MS);
  });

  const visible = () => {
    const p = progress();
    if (!p) return false;
    return unfinished() ? props.working || !p.isFollowed : celebrating();
  };
  const current = () => todos().find((x) => x.status === 'in_progress') ?? todos().find((x) => x.status !== 'completed');
  const text = () => (complete() ? t('taskbar.allDone') : current()?.activeForm || current()?.content || '');

  return (
    <Show when={visible()}>
      <div class="taskbar" classList={{ complete: complete() }} data-testid="task-progress">
        <Show when={open()}>
          <ul id={listId} class="taskbar-list" aria-label={t('taskbar.listLabel')}>
            <For each={todos()}>
              {(x) => (
                <li class={'taskbar-item ' + x.status}>
                  <span class="taskbar-check" aria-hidden="true">
                    <Show when={x.status === 'completed'} fallback={x.status === 'in_progress' ? <span class="taskbar-dot" /> : null}>
                      <Icon name="check" size={11} />
                    </Show>
                  </span>
                  <span class="taskbar-item-text">{x.status === 'in_progress' ? x.activeForm || x.content : x.content}</span>
                </li>
              )}
            </For>
          </ul>
        </Show>
        <button
          type="button"
          class="taskbar-head"
          aria-expanded={open()}
          aria-controls={open() ? listId : undefined}
          title={open() ? t('taskbar.hideList') : t('taskbar.showList')}
          onClick={() => setOpen(!open())}
        >
          <span class="taskbar-line">
            <span class="taskbar-count">{t('taskbar.count', { done: done(), total: todos().length })}</span>
            <span aria-hidden="true">·</span>
            <span class="taskbar-text">{text()}</span>
            <Icon name="chevron" size={13} class={'taskbar-chev' + (open() ? ' open' : '')} />
          </span>
          <span
            class="taskbar-track"
            classList={{ gaps: todos().length <= 30 }}
            role="progressbar"
            aria-label={t('taskbar.label')}
            aria-valuemin={0}
            aria-valuemax={todos().length}
            aria-valuenow={done()}
          >
            <For each={todos()}>
              {(x) => <span class="taskbar-seg" classList={{ done: x.status === 'completed', now: x === current() && props.working }} />}
            </For>
          </span>
        </button>
      </div>
    </Show>
  );
}
