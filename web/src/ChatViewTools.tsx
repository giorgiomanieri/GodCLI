import { createMemo, createSignal, For, Show } from 'solid-js';

import { citationsOf, parseWorkflowMeta, todosOf, WORKFLOW_LAUNCH_ACK, type Todo } from '@/chatView';
import { stringify } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { MessageMarkdown } from '@/MessageMarkdown';
import { parseInput } from '@/tools';
import type { Message } from '@/types';

/** "2/5" and the item being worked on: the target of a checklist row's line. */
export function todoSummary(m: Message): string {
  const todos = todosOf(m.toolInput);
  if (!todos.length) return '';
  const done = todos.filter((x) => x.status === 'completed').length;
  const current = todos.find((x) => x.status === 'in_progress');
  return t('cv.todo.progress', { done, count: todos.length }) + (current ? ' · ' + current.content : '');
}

/**
 * A checklist (CodeCLI's TodoList): Claude's TodoWrite and Codex's plan,
 * each item pending, in progress or done, with a bar of how far it got.
 */
export function ChatViewTodoList(props: { todos: Todo[] }) {
  const done = () => props.todos.filter((x) => x.status === 'completed').length;
  return (
    <Show when={props.todos.length}>
      <div class="cv-todo">
        <Show when={props.todos.length > 1}>
          <div class="cv-todo-bar" role="progressbar" aria-valuemin={0} aria-valuemax={props.todos.length} aria-valuenow={done()} aria-label={t('cv.todo.progress', { done: done(), count: props.todos.length })}>
            <span style={{ width: (done() / props.todos.length) * 100 + '%' }} />
          </div>
        </Show>
        <ul class="cv-todo-list">
          <For each={props.todos}>
            {(todo) => (
              <li class={'cv-todo-item ' + todo.status}>
                <span class="cv-todo-mark" aria-hidden="true">
                  <Show when={todo.status === 'completed'}>
                    <Icon name="check" size={11} />
                  </Show>
                </span>
                <span class="cv-todo-text">{todo.content}</span>
                <span class="cv-sr">{t(('cv.todo.' + todo.status) as 'cv.todo.pending')}</span>
              </li>
            )}
          </For>
        </ul>
      </div>
    </Show>
  );
}

/** The body of a checklist call: the list, and the raw input folded under it. */
export function ChatViewTodoBody(props: { message: Message }) {
  const todos = createMemo(() => todosOf(props.message.toolInput));
  return (
    <>
      <ChatViewTodoList todos={todos()} />
      <details class="msg-input">
        <summary>{t('msg.input')}</summary>
        <pre class="code-block">{stringify(props.message.toolInput)}</pre>
      </details>
    </>
  );
}

type WorkflowStatus = 'running' | 'launched' | 'done' | 'failed';

/**
 * A run of the Workflow tool (CodeCLI's WorkflowPanel): name, description and
 * status on its line; opened, the phases its script declares, its result and
 * the script itself. GodCLI has no live report of the run's agents, so a
 * launch that only came back with its acknowledgement shows as launched.
 */
export function ChatViewWorkflow(props: { message: Message; open: boolean; onToggle: () => void }) {
  const input = createMemo(() => parseInput(props.message.toolInput));
  const script = () => (typeof input().script === 'string' ? (input().script as string) : '');
  const scriptPath = () => (typeof input().scriptPath === 'string' ? (input().scriptPath as string) : '');
  const meta = createMemo(() => parseWorkflowMeta(script()));
  const result = () => props.message.toolResult;
  const content = () => {
    const c = result()?.content;
    return typeof c === 'string' ? c : c == null ? '' : stringify(c);
  };
  const status = (): WorkflowStatus => {
    const r = result();
    if (!r) return 'running';
    if (r.isError || props.message.isError) return 'failed';
    return content().startsWith(WORKFLOW_LAUNCH_ACK) ? 'launched' : 'done';
  };
  const name = () => meta().name || (typeof input().name === 'string' ? (input().name as string) : '');
  const description = () => meta().description || (typeof input().description === 'string' ? (input().description as string) : '');
  const resultText = () => (status() === 'done' ? pretty(content()) : '');
  return (
    <div class="cv-wf" classList={{ error: status() === 'failed' }}>
      <button type="button" class="work-line cv-wf-line" aria-expanded={props.open} onClick={() => props.onToggle()}>
        <Icon name="nest" size={14} />
        <span class="work-name">{t('cv.wf.title')}</span>
        <Show when={name()}>
          <span class="cv-wf-name">{name()}</span>
        </Show>
        <span class="work-target">{description()}</span>
        <span class={'cv-wf-status ' + status()}>
          <Show when={status() === 'running' || status() === 'launched'}>
            <span class="cv-wf-dot" aria-hidden="true" />
          </Show>
          <Show when={status() === 'failed'}>
            <Icon name="alert" size={12} />
          </Show>
          <Show when={status() === 'done'}>
            <Icon name="check" size={12} />
          </Show>
          {t(('cv.wf.' + status()) as 'cv.wf.done')}
        </span>
        <Icon name="chevron" size={14} class="chev" />
      </button>
      <Show when={props.open}>
        <div class="work-body cv-wf-body">
          <Show when={meta().phases.length}>
            <div class="cv-box">
              <div class="cv-box-title">{t('cv.wf.phases')}</div>
              <ol class="cv-wf-phases">
                <For each={meta().phases}>
                  {(p) => (
                    <li>
                      <strong>{p.title}</strong>
                      <Show when={p.detail}>
                        <span class="cv-muted"> — {p.detail}</span>
                      </Show>
                    </li>
                  )}
                </For>
              </ol>
            </div>
          </Show>
          <Show when={status() === 'failed' && content()}>
            <pre class="code-block error">{content().slice(0, 20000)}</pre>
          </Show>
          <Show when={resultText()}>
            <details class="cv-box" open>
              <summary class="cv-box-title">{t('cv.wf.result')}</summary>
              <MessageMarkdown class="markdown" text={resultText()} />
            </details>
          </Show>
          <Show when={script() || scriptPath()}>
            <details class="cv-box">
              <summary class="cv-box-title">
                {t('cv.wf.script')}
                <Show when={scriptPath()}>
                  <span class="cv-muted mono"> {scriptPath()}</span>
                </Show>
              </summary>
              <Show when={script()}>
                <pre class="code-block cv-wf-script">{script()}</pre>
              </Show>
            </details>
          </Show>
        </div>
      </Show>
    </div>
  );
}

/** A JSON result as an indented block, so it reads as a document; other text as it is. */
function pretty(text: string): string {
  const s = text.trim();
  if (!/^[[{]/.test(s)) return s;
  try {
    return '```json\n' + JSON.stringify(JSON.parse(s), null, 2) + '\n```';
  } catch {
    return s;
  }
}

/**
 * The memory files a reply drew on (CodeCLI's MemoryCitations): one line
 * under the reply, opened to each file and what it gave.
 */
export function ChatViewCitations(props: { message: Message }) {
  const list = createMemo(() => citationsOf(props.message));
  const [open, setOpen] = createSignal(false);
  return (
    <Show when={list().length}>
      <div class="cv-cite">
        <button type="button" class="cv-cite-btn" aria-expanded={open()} onClick={() => setOpen(!open())}>
          <Icon name="pin" size={12} />
          <span>{t('cv.memory.used', { count: list().length })}</span>
          <Icon name="chevron" size={12} class="chev" />
        </button>
        <Show when={open()}>
          <ul class="cv-cite-list">
            <For each={list()}>
              {(c) => (
                <li>
                  <code>{c.source}</code>
                  <Show when={c.note}>
                    <span class="cv-muted"> {c.note}</span>
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </div>
    </Show>
  );
}
