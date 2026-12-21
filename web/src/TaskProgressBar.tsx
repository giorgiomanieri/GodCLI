import { createEffect, createMemo, createSignal, createUniqueId, For, onCleanup, Show } from 'solid-js';

import { api } from '@/api';
import { useEvent } from '@/events';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { parseInput } from '@/tools';
import type { Message } from '@/types';

/** How often the plan of the running turn is read again. */
const POLL_MS = 1500;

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

const STEP_STATE: Record<string, TodoStatus> = { daFare: 'pending', inCorso: 'in_progress', fatto: 'completed' };

/**
 * The plan of the running turn, as the agent keeps it in <project>/.codecli/turno (read while
 * the session works; empty once the turn ends, when the server deletes it).
 */
function useTurnPlan(props: { project: string; sessionId: string; working: boolean }) {
  const [steps, setSteps] = createSignal<Todo[]>([]);
  createEffect(() => {
    if (!props.working || !props.project || !props.sessionId) {
      setSteps([]);
      return;
    }
    const project = props.project;
    const id = props.sessionId;
    let stopped = false;
    const load = async () => {
      try {
        const r = await api<{ steps: { text: string; state: string }[] }>(
          '/turn-plan?project=' + encodeURIComponent(project) + '&sessionId=' + encodeURIComponent(id),
        );
        if (!stopped) setSteps((r?.steps ?? []).map((x) => ({ content: x.text, status: STEP_STATE[x.state] ?? 'pending' })));
      } catch {
        // an older server, or a project it does not list: no plan
      }
    };
    void load();
    const timer = setInterval(() => void load(), POLL_MS);
    onCleanup(() => {
      stopped = true;
      clearInterval(timer);
    });
  });
  useEvent('turn_plan', (e) => {
    if (e.ended && e.sessionId === props.sessionId) setSteps([]);
  });
  return steps;
}

/**
 * How far the agent is in the steps of the turn: one segment each, filled as they are
 * done, and the list itself on a click. The steps are the turn's plan (useTurnPlan),
 * else a checklist the agent keeps in the transcript (TodoWrite, a Codex plan). It shows
 * only while the turn runs: it is born and goes with it. Rendered by Conversation above
 * the composer (keyed by session, so state starts over).
 */
export function TaskProgressBar(props: { messages: Message[]; working: boolean; project: string; sessionId: string }) {
  const listId = createUniqueId();
  const [open, setOpen] = createSignal(false);
  const plan = useTurnPlan(props);
  const fromTranscript = createMemo(() => findTaskProgress(props.messages));
  const todos = () => (plan().length ? plan() : (fromTranscript()?.todos ?? []));
  const done = () => todos().filter((x) => x.status === 'completed').length;
  const complete = () => todos().length > 0 && done() === todos().length;
  const visible = () => props.working && todos().length > 0;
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
