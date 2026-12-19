import { createEffect, createMemo, createSignal, For, on, onCleanup, Show, type JSX } from 'solid-js';

import { ApiError } from '@/api';
import { clip, errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import {
  columns,
  indexTasks,
  PRIORITIES,
  sortTasks,
  STATUSES,
  taskPrompt,
  tmApi,
  type Board,
  type Job,
  type SortField,
  type Task,
  type TaskPatch,
  type TmStatus,
} from '@/taskmasterApi';
import { CopyLink, Modal } from '@/ui';

const POLL_MS = 3000;
const JOB_POLL_MS = 1500;
const VIEW_KEY = 'godcli.taskmaster.view';

const statusLabel = (s: string) => (STATUSES.includes(s as never) ? t(('taskmaster.status.' + s) as Key) : s);
const priorityLabel = (p: string) => (PRIORITIES.includes(p as never) ? t(('taskmaster.priority.' + p) as Key) : p || '—');

/** A refusal in the words of this block, else the server's. */
function tmError(e: unknown): string {
  if (e instanceof ApiError) {
    const known: Record<string, Key> = {
      LOCAL_ONLY: 'taskmaster.err.localOnly',
      TASKS_INVALID: 'taskmaster.err.invalid',
      NOT_INSTALLED: 'taskmaster.err.notInstalled',
      NOT_INITIALIZED: 'taskmaster.err.notInitialized',
      JOB_RUNNING: 'taskmaster.err.busy',
      DEPENDENCY_INVALID: 'taskmaster.err.deps',
      TITLE_REQUIRED: 'taskmaster.err.title',
      PRD_NAME_INVALID: 'taskmaster.err.prdName',
      FILE_LOCKED: 'taskmaster.err.locked',
      PATH_INVALID: 'taskmaster.err.outside',
      TASK_NOT_FOUND: 'taskmaster.err.taskGone',
    };
    if (known[e.code]) return t(known[e.code]);
  }
  return errorText(e);
}

function ErrorBanner(props: { text: string; onClose?: () => void }) {
  return (
    <Show when={props.text}>
      <div class="banner error" role="alert">
        <Icon name="alert" size={16} />
        <span class="banner-text">{props.text}</span>
        <Show when={props.onClose}>
          <button type="button" class="icon-btn sm" onClick={() => props.onClose?.()} aria-label={t('common.close')}>
            <Icon name="close" size={14} />
          </button>
        </Show>
      </div>
    </Show>
  );
}

function PriorityBadge(props: { priority: string }) {
  return <span class={'tm-prio tm-prio-' + (props.priority || 'none')}>{priorityLabel(props.priority)}</span>;
}

function StatusDot(props: { status: string }) {
  return <span class={'tm-dot tm-st-' + props.status} aria-hidden="true" />;
}

const promptLabels = () => ({
  intro: t('taskmaster.prompt.intro'),
  details: t('taskmaster.prompt.details'),
  test: t('taskmaster.prompt.test'),
  subtasks: t('taskmaster.prompt.subtasks'),
  deps: t('taskmaster.prompt.deps'),
  done: t('taskmaster.prompt.done'),
});

/** The output of the last task-master run in the project. */
function JobView(props: { job: Job }) {
  return (
    <div class="tm-job">
      <div class="tm-job-head">
        <Show when={props.job.state === 'running'} fallback={<Icon name={props.job.state === 'done' ? 'check' : 'alert'} size={15} />}>
          <span class="spinner" aria-hidden="true" />
        </Show>
        <span>{t(('taskmaster.job.' + props.job.kind) as Key)}</span>
        <span class="muted">{t(('taskmaster.job.state.' + props.job.state) as Key)}</span>
      </div>
      <Show when={props.job.output.trim()}>
        <pre class="tm-output">{props.job.output}</pre>
      </Show>
    </div>
  );
}

/** Not installed, not set up, the PRD and its parse: everything that runs task-master. */
function SetupPanel(props: { root: string; status: TmStatus; board?: Board; onChanged: () => void }) {
  const st = () => props.status;
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [name, setName] = createSignal('prd.txt');
  const [content, setContent] = createSignal('');
  const [loaded, setLoaded] = createSignal('');
  const [numTasks, setNumTasks] = createSignal('');
  const [research, setResearch] = createSignal(false);
  const [mode, setMode] = createSignal<'' | 'append' | 'replace'>('');
  const running = () => st().job?.state === 'running';
  const hasTasks = () => (props.board?.tasks.length ?? 0) > 0;

  // The newest PRD is opened at first.
  createEffect(
    on(
      () => st().prds[0]?.name,
      (first) => {
        if (first && !loaded()) void open(first);
      },
    ),
  );

  const act = async (fn: () => Promise<unknown>) => {
    if (busy()) return;
    setBusy(true);
    setError('');
    try {
      await fn();
      props.onChanged();
    } catch (e) {
      setError(tmError(e));
    } finally {
      setBusy(false);
    }
  };
  const open = (n: string) =>
    act(async () => {
      const r = await tmApi.readPRD(props.root, n);
      setName(r.name);
      setContent(r.content);
      setLoaded(r.name);
    });
  const save = () =>
    act(async () => {
      await tmApi.writePRD(props.root, name().trim(), content());
      setLoaded(name().trim());
    });
  const parse = () =>
    act(async () => {
      if (content() && loaded() !== name().trim()) await tmApi.writePRD(props.root, name().trim(), content());
      const n = Number.parseInt(numTasks(), 10);
      await tmApi.parsePRD(props.root, { name: name().trim(), numTasks: Number.isFinite(n) && n > 0 ? n : undefined, research: research(), mode: hasTasks() ? mode() || 'append' : '', tag: props.board?.tag });
    });

  return (
    <section class="tm-setup" aria-label={t('taskmaster.setup.title')}>
      <ErrorBanner text={error()} onClose={() => setError('')} />
      <Show when={!st().local}>
        <p class="tm-note">{t('taskmaster.setup.phone')}</p>
      </Show>
      <Show when={!st().installed}>
        <div class="tm-step">
          <h3>{t('taskmaster.setup.installTitle')}</h3>
          <p class="muted">{t('taskmaster.setup.installText')}</p>
          <CopyLink value={st().installCommand} label={t('taskmaster.setup.copy')} />
          <div class="tm-row">
            <a class="btn ghost" href={st().docsUrl} target="_blank" rel="noopener noreferrer">
              <Icon name="link" size={14} />
              {t('taskmaster.setup.docs')}
            </a>
            <button type="button" class="btn" onClick={() => props.onChanged()}>
              <Icon name="refresh" size={14} />
              {t('taskmaster.setup.recheck')}
            </button>
          </div>
        </div>
      </Show>
      <Show when={st().installed && !st().initialized}>
        <div class="tm-step">
          <h3>{t('taskmaster.setup.initTitle')}</h3>
          <p class="muted">{t('taskmaster.setup.initText')}</p>
          <button type="button" class="btn primary" disabled={busy() || running() || !st().local} onClick={() => void act(() => tmApi.init(props.root))}>
            <Icon name="sparkle" size={14} />
            {t('taskmaster.setup.init')}
          </button>
        </div>
      </Show>
      <Show when={st().initialized && st().local}>
        <div class="tm-step">
          <h3>{t('taskmaster.prd.title')}</h3>
          <p class="muted">{t('taskmaster.prd.text')}</p>
          <div class="tm-row">
            <Show when={st().prds.length}>
              <select class="input tm-select" value={loaded()} onChange={(e) => void open(e.currentTarget.value)} aria-label={t('taskmaster.prd.pick')}>
                <Show when={!loaded()}>
                  <option value="">{t('taskmaster.prd.pick')}</option>
                </Show>
                <For each={st().prds}>{(p) => <option value={p.name}>{p.name}</option>}</For>
              </select>
            </Show>
            <input class="input tm-name" value={name()} onInput={(e) => setName(e.currentTarget.value)} aria-label={t('taskmaster.prd.name')} placeholder="prd.txt" />
          </div>
          <textarea class="input tm-prd" rows={12} value={content()} onInput={(e) => setContent(e.currentTarget.value)} placeholder={t('taskmaster.prd.placeholder')} aria-label={t('taskmaster.prd.title')} />
          <div class="tm-row">
            <button type="button" class="btn" disabled={busy() || !name().trim()} onClick={() => void save()}>
              <Icon name="check" size={14} />
              {t('taskmaster.prd.save')}
            </button>
            <label class="tm-inline">
              {t('taskmaster.prd.numTasks')}
              <input class="input tm-num" type="number" min="1" max="200" value={numTasks()} onInput={(e) => setNumTasks(e.currentTarget.value)} placeholder="10" />
            </label>
            <label class="tm-inline">
              <input type="checkbox" checked={research()} onChange={(e) => setResearch(e.currentTarget.checked)} />
              {t('taskmaster.prd.research')}
            </label>
            <Show when={hasTasks()}>
              <select class="input tm-select" value={mode() || 'append'} onChange={(e) => setMode(e.currentTarget.value as 'append' | 'replace')} aria-label={t('taskmaster.prd.mode')}>
                <option value="append">{t('taskmaster.prd.append')}</option>
                <option value="replace">{t('taskmaster.prd.replace')}</option>
              </select>
            </Show>
            <button type="button" class="btn primary" disabled={busy() || running() || !name().trim() || (!content().trim() && loaded() !== name().trim())} onClick={() => void parse()}>
              <Icon name="sparkle" size={14} />
              {t('taskmaster.prd.parse')}
            </button>
          </div>
          <p class="field-hint">{t('taskmaster.prd.hint')}</p>
        </div>
      </Show>
      <Show when={st().job}>{(j) => <JobView job={j()} />}</Show>
    </section>
  );
}

/** One task, its fields editable from the computer and its status from anywhere. */
function TaskDetail(props: {
  task: Task;
  local: boolean;
  byId: Map<string, Task>;
  onSave: (id: string, patch: TaskPatch) => Promise<boolean>;
  onOpen: (id: string) => void;
  onAddSubtask: (parentId: string) => void;
  onStart?: (task: Task) => void;
  onClose: () => void;
}) {
  const task = () => props.task;
  const [title, setTitle] = createSignal(task().title);
  const [description, setDescription] = createSignal(task().description);
  const [details, setDetails] = createSignal(task().details);
  const [testStrategy, setTestStrategy] = createSignal(task().testStrategy);
  const [priority, setPriority] = createSignal(task().priority);
  const [deps, setDeps] = createSignal(task().dependencies.join(', '));
  const [busy, setBusy] = createSignal(false);
  // The file changed meanwhile (an agent, the CLI): the fields follow while nothing was edited.
  createEffect(
    on(
      () => props.task,
      (n, prev) => {
        if (!prev) return;
        if (title() === prev.title) setTitle(n.title);
        if (description() === prev.description) setDescription(n.description);
        if (details() === prev.details) setDetails(n.details);
        if (testStrategy() === prev.testStrategy) setTestStrategy(n.testStrategy);
        if (priority() === prev.priority) setPriority(n.priority);
        if (deps() === prev.dependencies.join(', ')) setDeps(n.dependencies.join(', '));
      },
      { defer: true },
    ),
  );
  const depList = () => deps().split(/[\s,;]+/).filter(Boolean);
  const patch = (): TaskPatch => {
    const p: TaskPatch = {};
    if (title().trim() !== task().title) p.title = title();
    if (description().trim() !== task().description) p.description = description();
    if (details().trim() !== task().details) p.details = details();
    if (testStrategy().trim() !== task().testStrategy) p.testStrategy = testStrategy();
    if (priority() !== task().priority && priority()) p.priority = priority();
    if (depList().join(',') !== task().dependencies.join(',')) p.dependencies = depList();
    return p;
  };
  const dirty = () => Object.keys(patch()).length > 0;
  const save = async () => {
    if (busy() || !dirty()) return;
    setBusy(true);
    await props.onSave(task().id, patch());
    setBusy(false);
  };
  const setStatus = async (s: string) => {
    setBusy(true);
    await props.onSave(task().id, { status: s });
    setBusy(false);
  };
  const subs = () => task().subtasks ?? [];
  const doneSubs = () => subs().filter((s) => s.status === 'done').length;
  const close = () => {
    if (dirty() && !confirm(t('taskmaster.detail.discard'))) return;
    props.onClose();
  };
  const field = (label: Key, el: JSX.Element) => (
    <label class="field">
      {t(label)}
      {el}
    </label>
  );
  return (
    <Modal label={t('taskmaster.detail.title', { id: task().id })} class="dialog tm-detail" onClose={close}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="list" size={18} />
        </span>
        <div class="grow">
          <h2>
            <span class="tm-id">#{task().id}</span> {task().title}
          </h2>
          <Show when={task().parentId}>
            <button type="button" class="link-btn muted" onClick={() => props.onOpen(task().parentId ?? '')}>
              {t('taskmaster.detail.parent', { id: task().parentId ?? '' })}
            </button>
          </Show>
        </div>
        <button type="button" class="icon-btn" onClick={close} aria-label={t('common.close')}>
          <Icon name="close" />
        </button>
      </header>
      <div class="dialog-body tm-detail-body">
        <div class="tm-detail-meta">
          {field(
            'taskmaster.detail.status',
            <select class="input" value={task().status} disabled={busy()} onChange={(e) => void setStatus(e.currentTarget.value)}>
              <For each={STATUSES.includes(task().status as never) ? STATUSES : [task().status, ...STATUSES]}>{(s) => <option value={s}>{statusLabel(s)}</option>}</For>
            </select>,
          )}
          {field(
            'taskmaster.detail.priority',
            <select class="input" value={priority()} disabled={!props.local} onChange={(e) => setPriority(e.currentTarget.value)}>
              <Show when={!priority()}>
                <option value="">—</option>
              </Show>
              <For each={PRIORITIES}>{(p) => <option value={p}>{priorityLabel(p)}</option>}</For>
            </select>,
          )}
          {field('taskmaster.detail.deps', <input class="input" value={deps()} readOnly={!props.local} onInput={(e) => setDeps(e.currentTarget.value)} placeholder="1, 2.3" />)}
        </div>
        <Show when={task().dependencies.length}>
          <div class="tm-deps">
            <For each={task().dependencies}>
              {(d) => {
                const dep = () => props.byId.get(d);
                return (
                  <button type="button" class="chip tm-dep" onClick={() => props.onOpen(d)} title={dep()?.title ?? ''}>
                    <StatusDot status={dep()?.status ?? 'pending'} />#{d} {clip(dep()?.title ?? t('taskmaster.detail.unknown'), 40)}
                  </button>
                );
              }}
            </For>
          </div>
        </Show>
        {field('taskmaster.detail.taskTitle', <input class="input" value={title()} readOnly={!props.local} onInput={(e) => setTitle(e.currentTarget.value)} />)}
        {field('taskmaster.detail.description', <textarea class="input" rows={3} value={description()} readOnly={!props.local} onInput={(e) => setDescription(e.currentTarget.value)} />)}
        {field('taskmaster.detail.details', <textarea class="input mono" rows={7} value={details()} readOnly={!props.local} onInput={(e) => setDetails(e.currentTarget.value)} />)}
        {field('taskmaster.detail.test', <textarea class="input mono" rows={3} value={testStrategy()} readOnly={!props.local} onInput={(e) => setTestStrategy(e.currentTarget.value)} />)}
        <Show when={!task().parentId}>
          <div class="tm-subs">
            <div class="tm-subs-head">
              <h3>{t('taskmaster.detail.subtasks', { done: doneSubs(), count: subs().length })}</h3>
              <Show when={props.local}>
                <button type="button" class="btn sm ghost" onClick={() => props.onAddSubtask(task().id)}>
                  <Icon name="plus" size={14} />
                  {t('taskmaster.detail.addSubtask')}
                </button>
              </Show>
            </div>
            <For each={subs()}>
              {(s) => (
                <div class="tm-sub">
                  <input
                    type="checkbox"
                    checked={s.status === 'done'}
                    disabled={busy()}
                    aria-label={t('taskmaster.detail.markDone', { id: s.id })}
                    onChange={(e) => void props.onSave(s.id, { status: e.currentTarget.checked ? 'done' : 'pending' })}
                  />
                  <button type="button" class="tm-sub-title" onClick={() => props.onOpen(s.id)}>
                    <span class="tm-id">{s.id}</span> {s.title}
                  </button>
                  <span class="muted tm-sub-status">{statusLabel(s.status)}</span>
                </div>
              )}
            </For>
          </div>
        </Show>
      </div>
      <footer class="dialog-foot">
        <Show when={props.onStart}>
          <button type="button" class="btn" disabled={busy()} onClick={() => props.onStart?.(task())}>
            <Icon name="send" size={14} />
            {t('taskmaster.start')}
          </button>
        </Show>
        <span class="grow" />
        <button type="button" class="btn" onClick={close}>
          {t('common.close')}
        </button>
        <Show when={props.local}>
          <button type="button" class="btn primary" disabled={busy() || !dirty()} onClick={() => void save()}>
            <Icon name="check" size={14} />
            {t('taskmaster.detail.save')}
          </button>
        </Show>
      </footer>
    </Modal>
  );
}

/** A new task, or a subtask of parentId. */
function CreateTask(props: { parentId?: string; onCreate: (task: { title: string; description: string; details: string; testStrategy: string; priority: string; dependencies: string[] }) => Promise<boolean>; onClose: () => void }) {
  const [title, setTitle] = createSignal('');
  const [description, setDescription] = createSignal('');
  const [details, setDetails] = createSignal('');
  const [testStrategy, setTestStrategy] = createSignal('');
  const [priority, setPriority] = createSignal('medium');
  const [deps, setDeps] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy() || !title().trim()) return;
    setBusy(true);
    const ok = await props.onCreate({ title: title(), description: description(), details: details(), testStrategy: testStrategy(), priority: priority(), dependencies: deps().split(/[\s,;]+/).filter(Boolean) });
    setBusy(false);
    if (ok) props.onClose();
  };
  return (
    <Modal label={t('taskmaster.create.title')} class="dialog tm-create" onClose={props.onClose}>
      <form onSubmit={(e) => void submit(e)}>
        <header class="dialog-head">
          <span class="dialog-icon">
            <Icon name="plus" size={18} />
          </span>
          <div class="grow">
            <h2>{props.parentId ? t('taskmaster.create.subtitle', { id: props.parentId }) : t('taskmaster.create.title')}</h2>
            <p class="muted">{t('taskmaster.create.hint')}</p>
          </div>
        </header>
        <div class="dialog-body tm-detail-body">
          <label class="field">
            {t('taskmaster.detail.taskTitle')}
            <input class="input" value={title()} onInput={(e) => setTitle(e.currentTarget.value)} required maxLength={300} />
          </label>
          <label class="field">
            {t('taskmaster.detail.description')}
            <textarea class="input" rows={3} value={description()} onInput={(e) => setDescription(e.currentTarget.value)} />
          </label>
          <label class="field">
            {t('taskmaster.detail.details')}
            <textarea class="input mono" rows={5} value={details()} onInput={(e) => setDetails(e.currentTarget.value)} />
          </label>
          <label class="field">
            {t('taskmaster.detail.test')}
            <textarea class="input mono" rows={2} value={testStrategy()} onInput={(e) => setTestStrategy(e.currentTarget.value)} />
          </label>
          <div class="tm-detail-meta">
            <label class="field">
              {t('taskmaster.detail.priority')}
              <select class="input" value={priority()} onChange={(e) => setPriority(e.currentTarget.value)}>
                <For each={PRIORITIES}>{(p) => <option value={p}>{priorityLabel(p)}</option>}</For>
              </select>
            </label>
            <label class="field">
              {t('taskmaster.detail.deps')}
              <input class="input" value={deps()} onInput={(e) => setDeps(e.currentTarget.value)} placeholder="1, 2.3" />
            </label>
          </div>
        </div>
        <footer class="dialog-foot">
          <button type="button" class="btn" onClick={props.onClose}>
            {t('common.cancel')}
          </button>
          <button type="submit" class="btn primary" disabled={busy() || !title().trim()}>
            <Icon name="plus" size={14} />
            {t('taskmaster.create.submit')}
          </button>
        </footer>
      </form>
    </Modal>
  );
}

/** How task-master works, in four steps. */
function HelpDialog(props: { docsUrl: string; onClose: () => void }) {
  return (
    <Modal label={t('taskmaster.help.title')} class="dialog tm-help" onClose={props.onClose}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="info" size={18} />
        </span>
        <div class="grow">
          <h2>{t('taskmaster.help.title')}</h2>
          <p class="muted">{t('taskmaster.help.subtitle')}</p>
        </div>
        <button type="button" class="icon-btn" onClick={props.onClose} aria-label={t('common.close')}>
          <Icon name="close" />
        </button>
      </header>
      <ol class="dialog-body tm-help-steps">
        <For each={[1, 2, 3, 4] as const}>
          {(n) => (
            <li>
              <strong>{t(('taskmaster.help.step' + n) as Key)}</strong>
              <span class="muted">{t(('taskmaster.help.step' + n + 'Text') as Key)}</span>
            </li>
          )}
        </For>
      </ol>
      <footer class="dialog-foot">
        <a class="btn ghost" href={props.docsUrl || 'https://github.com/eyaltoledano/claude-task-master'} target="_blank" rel="noopener noreferrer">
          <Icon name="link" size={14} />
          {t('taskmaster.setup.docs')}
        </a>
        <span class="grow" />
        <button type="button" class="btn primary" onClick={props.onClose}>
          {t('common.close')}
        </button>
      </footer>
    </Modal>
  );
}

function TaskCard(props: { task: Task; next: boolean; onOpen: () => void; onDragStart: (e: DragEvent) => void; onDragEnd: () => void; draggable: boolean }) {
  const subs = () => props.task.subtasks ?? [];
  const done = () => subs().filter((s) => s.status === 'done').length;
  return (
    <button
      type="button"
      class="tm-card"
      classList={{ 'is-next': props.next }}
      draggable={props.draggable}
      onDragStart={(e) => props.onDragStart(e)}
      onDragEnd={() => props.onDragEnd()}
      onClick={() => props.onOpen()}
      aria-label={t('taskmaster.card.aria', { id: props.task.id, title: props.task.title, status: statusLabel(props.task.status) })}
    >
      <span class="tm-card-top">
        <span class="tm-id">#{props.task.id}</span>
        <Show when={props.next}>
          <span class="tm-next-flag">{t('taskmaster.next.flag')}</span>
        </Show>
        <span class="grow" />
        <PriorityBadge priority={props.task.priority} />
      </span>
      <span class="tm-card-title">{props.task.title}</span>
      <Show when={props.task.description}>
        <span class="tm-card-desc">{clip(props.task.description, 140)}</span>
      </Show>
      <Show when={subs().length || props.task.dependencies.length}>
        <span class="tm-card-foot">
          <Show when={subs().length}>
            <span class="tm-progress" title={t('taskmaster.card.subtasks', { done: done(), count: subs().length })}>
              <span class="tm-progress-bar" style={{ width: (subs().length ? (done() / subs().length) * 100 : 0) + '%' }} />
            </span>
            <span class="muted">
              {done()}/{subs().length}
            </span>
          </Show>
          <Show when={props.task.dependencies.length}>
            <span class="muted" title={t('taskmaster.detail.deps')}>
              ↳ {props.task.dependencies.join(', ')}
            </span>
          </Show>
        </span>
      </Show>
    </button>
  );
}

/**
 * The task-master tasks of a project: board or list, the next task, details,
 * new tasks and the setup. It follows tasks.json on the disk (asked every few
 * seconds while shown, answered in a few bytes when nothing changed).
 * onStart, inside a session, sends a task to its chat.
 */
export function TasksPane(props: { root: string; visible: boolean; onStart?: (text: string) => void }) {
  const [status, setStatus] = createSignal<TmStatus>();
  const [board, setBoard] = createSignal<Board>();
  const [tag, setTag] = createSignal('');
  const [error, setError] = createSignal('');
  const [fileError, setFileError] = createSignal('');
  const [view, setViewSignal] = createSignal<'board' | 'list'>(localStorage.getItem(VIEW_KEY) === 'list' ? 'list' : 'board');
  const [query, setQuery] = createSignal('');
  const [statusFilter, setStatusFilter] = createSignal('');
  const [priorityFilter, setPriorityFilter] = createSignal('');
  const [sort, setSort] = createSignal<{ field: SortField; asc: boolean }>({ field: 'id', asc: true });
  const [openId, setOpenId] = createSignal<string>();
  const [creating, setCreating] = createSignal<{ parentId?: string }>();
  const [setupOpen, setSetupOpen] = createSignal(false);
  const [help, setHelp] = createSignal(false);
  const [dragging, setDragging] = createSignal<string>();
  const [over, setOver] = createSignal<string>();

  const setView = (v: 'board' | 'list') => {
    setViewSignal(v);
    try {
      localStorage.setItem(VIEW_KEY, v);
    } catch {
      // storage blocked: the choice lasts for this page
    }
  };
  const local = () => status()?.local ?? true;
  const byId = createMemo(() => indexTasks(board()?.tasks ?? []));
  const running = () => status()?.job?.state === 'running';

  const loadBoard = async (fresh = false) => {
    try {
      const b = board();
      const r = await tmApi.board(props.root, tag() || undefined, fresh || !b || b.tag !== tag() ? undefined : b.version);
      if ('unchanged' in r) return;
      setBoard(r);
      if (!tag()) setTag(r.tag);
      setFileError('');
    } catch (e) {
      if (e instanceof ApiError && e.code === 'TAG_NOT_FOUND') {
        setTag('');
        return;
      }
      setFileError(tmError(e));
    }
  };
  const loadStatus = async () => {
    try {
      const prev = status();
      const s = await tmApi.status(props.root);
      setStatus(s);
      // A run just ended: its tasks are new.
      if (prev?.job?.state === 'running' && s.job?.state !== 'running') await loadBoard(true);
    } catch (e) {
      setError(tmError(e));
    }
  };
  const refresh = async () => {
    await loadStatus();
    await loadBoard(true);
  };

  let inflight = false;
  let last = 0;
  const tick = async () => {
    if (inflight || document.visibilityState !== 'visible') return;
    const s = status();
    const now = Date.now();
    if (!running() && now - last < POLL_MS) return;
    last = now;
    inflight = true;
    try {
      if (!s || running() || !s.initialized) await loadStatus();
      if (status()?.initialized || status()?.hasTasks) await loadBoard();
    } finally {
      inflight = false;
    }
  };
  createEffect(
    on(
      () => [props.visible, props.root] as const,
      ([visible]) => {
        if (!visible) return;
        void refresh();
        const id = setInterval(() => void tick(), JOB_POLL_MS);
        onCleanup(() => clearInterval(id));
      },
    ),
  );
  createEffect(on(tag, () => board() && board()?.tag !== tag() && void loadBoard(true), { defer: true }));

  const save = async (id: string, patch: TaskPatch): Promise<boolean> => {
    setError('');
    try {
      setBoard(await tmApi.update(props.root, board()?.tag ?? '', id, patch));
      return true;
    } catch (e) {
      setError(tmError(e));
      void loadBoard(true);
      return false;
    }
  };
  const move = (id: string, to: string) => {
    const b = board();
    const task = byId().get(id);
    if (!b || !task || task.status === to) return;
    // Shown at once; the answer (or a refusal) puts the file's state back.
    setBoard({ ...b, tasks: b.tasks.map((x) => (x.id === id ? { ...x, status: to } : x)) });
    void save(id, { status: to });
  };
  const create = async (n: { title: string; description: string; details: string; testStrategy: string; priority: string; dependencies: string[] }) => {
    setError('');
    try {
      const r = await tmApi.create(props.root, board()?.tag ?? '', { ...n, parentId: creating()?.parentId });
      setBoard(r.board);
      return true;
    } catch (e) {
      setError(tmError(e));
      return false;
    }
  };
  const start = (task: Task) => {
    if (!props.onStart) return;
    props.onStart(taskPrompt(task, promptLabels()));
    if (task.status === 'pending') void save(task.id, { status: 'in-progress' });
    setOpenId(undefined);
  };

  const matches = (x: Task) => {
    const q = query().trim().toLowerCase();
    if (statusFilter() && x.status !== statusFilter()) return false;
    if (priorityFilter() && x.priority !== priorityFilter()) return false;
    if (!q) return true;
    const hay = (x.id + ' ' + x.title + ' ' + x.description + ' ' + (x.subtasks ?? []).map((s) => s.title).join(' ')).toLowerCase();
    return hay.includes(q);
  };
  const shown = createMemo(() => (board()?.tasks ?? []).filter(matches));
  const sorted = createMemo(() => sortTasks(shown(), sort().field, sort().asc));
  const cols = createMemo(() => columns(sortTasks(shown(), 'id', true)));
  const nextTask = () => (board()?.next ? byId().get(board()?.next ?? '') : undefined);
  const total = () => board()?.tasks.length ?? 0;
  const doneCount = () => (board()?.tasks ?? []).filter((x) => x.status === 'done').length;
  const sortBy = (field: SortField) => setSort((s) => ({ field, asc: s.field === field ? !s.asc : true }));
  const showSetup = () => setupOpen() || (status() && (!status()?.initialized || (!board()?.exists && !total())));

  return (
    <div class="tm-pane">
      <header class="tm-head">
        <h2 class="tm-title">
          <Icon name="list" size={16} />
          {t('taskmaster.title')}
        </h2>
        <Show when={total()}>
          <span class="muted tm-count">{t('taskmaster.progress', { done: doneCount(), count: total() })}</span>
        </Show>
        <Show when={(board()?.tags.length ?? 0) > 1}>
          <select class="input tm-select" value={board()?.tag} onChange={(e) => setTag(e.currentTarget.value)} aria-label={t('taskmaster.tag')}>
            <For each={board()?.tags}>
              {(g) => (
                <option value={g.name}>
                  {g.name} ({g.done}/{g.tasks})
                </option>
              )}
            </For>
          </select>
        </Show>
        <span class="grow" />
        <Show when={total()}>
          <div class="seg small" role="group" aria-label={t('taskmaster.viewAria')}>
            <button type="button" aria-pressed={view() === 'board'} onClick={() => setView('board')}>
              <Icon name="panel" size={13} />
              {t('taskmaster.view.board')}
            </button>
            <button type="button" aria-pressed={view() === 'list'} onClick={() => setView('list')}>
              <Icon name="list" size={13} />
              {t('taskmaster.view.list')}
            </button>
          </div>
        </Show>
        <Show when={local() && status()?.initialized}>
          <button type="button" class="btn sm" onClick={() => setCreating({})}>
            <Icon name="plus" size={14} />
            {t('taskmaster.new')}
          </button>
        </Show>
        <Show when={status()?.initialized && local()}>
          <button type="button" class="icon-btn" classList={{ active: setupOpen() }} onClick={() => setSetupOpen(!setupOpen())} title={t('taskmaster.prd.title')} aria-label={t('taskmaster.prd.title')} aria-pressed={setupOpen()}>
            <Icon name="file" size={16} />
          </button>
        </Show>
        <button type="button" class="icon-btn" onClick={() => void refresh()} title={t('taskmaster.refresh')} aria-label={t('taskmaster.refresh')}>
          <Icon name="refresh" size={16} />
        </button>
        <button type="button" class="icon-btn" onClick={() => setHelp(true)} title={t('taskmaster.help.title')} aria-label={t('taskmaster.help.title')}>
          <Icon name="info" size={16} />
        </button>
      </header>

      <ErrorBanner text={error()} onClose={() => setError('')} />
      <ErrorBanner text={fileError()} />

      <Show when={!status() && !error()}>
        <div class="tm-empty">
          <span class="spinner" aria-hidden="true" />
        </div>
      </Show>

      <Show when={status() && showSetup()}>
        <SetupPanel root={props.root} status={status() as TmStatus} board={board()} onChanged={() => void refresh()} />
      </Show>

      <Show when={status()?.initialized && board() && !total() && !setupOpen()}>
        <div class="tm-empty">
          <p>{t('taskmaster.empty')}</p>
        </div>
      </Show>

      <Show when={total()}>
        <Show when={nextTask()}>
          {(n) => (
            <div class="tm-next">
              <Icon name="sparkle" size={16} />
              <div class="tm-next-text">
                <span class="tm-next-label">{t('taskmaster.next.title')}</span>
                <button type="button" class="link-btn tm-next-title" onClick={() => setOpenId(n().id)}>
                  <span class="tm-id">#{n().id}</span> {n().title}
                </button>
              </div>
              <PriorityBadge priority={n().priority} />
              <Show when={props.onStart}>
                <button type="button" class="btn sm primary" onClick={() => start(n())}>
                  <Icon name="send" size={14} />
                  {t('taskmaster.start')}
                </button>
              </Show>
            </div>
          )}
        </Show>
        <Show when={!nextTask() && doneCount() === total()}>
          <div class="tm-next done">
            <Icon name="check" size={16} />
            <span>{t('taskmaster.next.allDone')}</span>
          </div>
        </Show>

        <div class="tm-filters">
          <input class="input tm-search" type="search" value={query()} onInput={(e) => setQuery(e.currentTarget.value)} placeholder={t('taskmaster.search')} aria-label={t('taskmaster.search')} />
          <select class="input tm-select" value={statusFilter()} onChange={(e) => setStatusFilter(e.currentTarget.value)} aria-label={t('taskmaster.detail.status')}>
            <option value="">{t('taskmaster.filter.allStatuses')}</option>
            <For each={STATUSES}>{(s) => <option value={s}>{statusLabel(s)}</option>}</For>
          </select>
          <select class="input tm-select" value={priorityFilter()} onChange={(e) => setPriorityFilter(e.currentTarget.value)} aria-label={t('taskmaster.detail.priority')}>
            <option value="">{t('taskmaster.filter.allPriorities')}</option>
            <For each={PRIORITIES}>{(p) => <option value={p}>{priorityLabel(p)}</option>}</For>
          </select>
          <Show when={query() || statusFilter() || priorityFilter()}>
            <button
              type="button"
              class="btn sm ghost"
              onClick={() => {
                setQuery('');
                setStatusFilter('');
                setPriorityFilter('');
              }}
            >
              {t('taskmaster.filter.clear')}
            </button>
            <span class="muted">{t('taskmaster.filter.shown', { count: shown().length, total: total() })}</span>
          </Show>
        </div>

        <Show
          when={view() === 'board'}
          fallback={
            <div class="tm-list-wrap">
              <table class="tm-list">
                <thead>
                  <tr>
                    <For each={[['id', 'taskmaster.col.id'], ['title', 'taskmaster.col.title'], ['status', 'taskmaster.detail.status'], ['priority', 'taskmaster.detail.priority']] as [SortField, Key][]}>
                      {([f, label]) => (
                        <th aria-sort={sort().field === f ? (sort().asc ? 'ascending' : 'descending') : 'none'}>
                          <button type="button" class="tm-th" onClick={() => sortBy(f)}>
                            {t(label)}
                            <Show when={sort().field === f}>{sort().asc ? ' ↑' : ' ↓'}</Show>
                          </button>
                        </th>
                      )}
                    </For>
                    <th>{t('taskmaster.detail.deps')}</th>
                  </tr>
                </thead>
                <tbody>
                  <For each={sorted()}>
                    {(x) => (
                      <tr classList={{ 'is-next': board()?.next === x.id }} onClick={() => setOpenId(x.id)}>
                        <td class="tm-id">{x.id}</td>
                        <td>
                          <button type="button" class="link-btn tm-row-title" onClick={() => setOpenId(x.id)}>
                            {x.title}
                          </button>
                          <Show when={x.subtasks?.length}>
                            <span class="muted tm-row-subs">
                              {' '}
                              · {(x.subtasks ?? []).filter((s) => s.status === 'done').length}/{x.subtasks?.length}
                            </span>
                          </Show>
                        </td>
                        <td>
                          <StatusDot status={x.status} /> {statusLabel(x.status)}
                        </td>
                        <td>
                          <PriorityBadge priority={x.priority} />
                        </td>
                        <td class="muted">{x.dependencies.join(', ')}</td>
                      </tr>
                    )}
                  </For>
                </tbody>
              </table>
            </div>
          }
        >
          <div class="tm-board">
            <For each={cols()}>
              {(col) => (
                <section
                  class={'tm-col tm-col-' + col.status}
                  classList={{ 'drop-over': over() === col.status && !!dragging() }}
                  aria-label={statusLabel(col.status)}
                  onDragOver={(e) => {
                    if (!dragging()) return;
                    e.preventDefault();
                    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
                    setOver(col.status);
                  }}
                  onDragLeave={(e) => {
                    if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node | null)) setOver(undefined);
                  }}
                  onDrop={(e) => {
                    e.preventDefault();
                    const id = dragging() ?? e.dataTransfer?.getData('text/plain');
                    setOver(undefined);
                    setDragging(undefined);
                    if (id) move(id, col.status);
                  }}
                >
                  <header class="tm-col-head">
                    <StatusDot status={col.status} />
                    <span>{statusLabel(col.status)}</span>
                    <span class="count">{col.tasks.length}</span>
                  </header>
                  <div class="tm-col-body">
                    <For each={col.tasks} fallback={<p class="tm-col-empty muted">{t('taskmaster.col.empty')}</p>}>
                      {(x) => (
                        <TaskCard
                          task={x}
                          next={board()?.next === x.id}
                          draggable
                          onOpen={() => setOpenId(x.id)}
                          onDragStart={(e) => {
                            setDragging(x.id);
                            e.dataTransfer?.setData('text/plain', x.id);
                            if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move';
                          }}
                          onDragEnd={() => {
                            setDragging(undefined);
                            setOver(undefined);
                          }}
                        />
                      )}
                    </For>
                  </div>
                </section>
              )}
            </For>
          </div>
        </Show>
      </Show>

      {/* Keyed by id: a new version of the task from the disk updates the open dialog, it does not rebuild it. */}
      <For each={openId() && byId().has(openId() ?? '') ? [openId() ?? ''] : []}>
        {(id) => (
          <TaskDetail
            task={byId().get(id) as Task}
            local={local()}
            byId={byId()}
            onSave={save}
            onOpen={(id) => byId().has(id) && setOpenId(id)}
            onAddSubtask={(parentId) => {
              setOpenId(undefined);
              setCreating({ parentId });
            }}
            onStart={props.onStart ? start : undefined}
            onClose={() => setOpenId(undefined)}
          />
        )}
      </For>
      <Show when={creating()}>
        {(c) => <CreateTask parentId={c().parentId} onCreate={create} onClose={() => setCreating(undefined)} />}
      </Show>
      <Show when={help()}>
        <HelpDialog docsUrl={status()?.docsUrl ?? ''} onClose={() => setHelp(false)} />
      </Show>
    </div>
  );
}

/** The tasks of a project in a dialog of their own (no session to send a task to). */
export function TasksDialog(props: { root: string; onClose: () => void }) {
  return (
    <Modal label={t('taskmaster.title')} class="dialog tm-dialog" onClose={props.onClose}>
      <TasksPane root={props.root} visible />
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={props.onClose}>
          {t('common.close')}
        </button>
      </footer>
    </Modal>
  );
}
