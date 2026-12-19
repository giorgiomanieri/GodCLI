import { api } from '@/api';

/** The TaskMaster routes (docs/TASKMASTER.md): a project's task-master tasks. */

export type TaskStatus = 'pending' | 'in-progress' | 'review' | 'done' | 'blocked' | 'deferred' | 'cancelled';
export type TaskPriority = 'critical' | 'high' | 'medium' | 'low';

export const STATUSES: TaskStatus[] = ['pending', 'in-progress', 'review', 'done', 'blocked', 'deferred', 'cancelled'];
export const PRIORITIES: TaskPriority[] = ['critical', 'high', 'medium', 'low'];

export type Task = {
  id: string;
  title: string;
  description: string;
  details: string;
  testStrategy: string;
  status: string;
  priority: string;
  dependencies: string[];
  subtasks?: Task[];
  parentId?: string;
};
export type TagInfo = { name: string; tasks: number; done: number };
export type Board = { exists: boolean; version: string; file: string; tag: string; tags: TagInfo[]; tasks: Task[]; next: string };
export type PRDFile = { name: string; size: number; mtime: number };
export type Job = { id: string; kind: 'init' | 'parse-prd'; state: 'running' | 'done' | 'failed'; exitCode: number; output: string; startedAt: string; endedAt?: string };
export type TmStatus = {
  installed: boolean;
  version: string;
  initialized: boolean;
  hasTasks: boolean;
  tasksVersion: string;
  prds: PRDFile[];
  job: Job | null;
  installCommand: string;
  docsUrl: string;
  /** False from a phone: only reading and moving tasks there. */
  local: boolean;
};
export type TaskPatch = Partial<Pick<Task, 'status' | 'title' | 'description' | 'details' | 'testStrategy' | 'priority' | 'dependencies'>>;
export type NewTask = { title: string; description?: string; details?: string; testStrategy?: string; priority?: string; dependencies?: string[]; parentId?: string };
export type ParseOptions = { name: string; numTasks?: number; mode?: '' | 'append' | 'replace'; research?: boolean; tag?: string };

const qs = (root: string, extra: Record<string, string | undefined> = {}) => {
  const p = new URLSearchParams({ root });
  for (const [k, v] of Object.entries(extra)) if (v) p.set(k, v);
  return p.toString();
};

export const tmApi = {
  status: (root: string) => api<TmStatus>('/taskmaster/status?' + qs(root)),
  board: (root: string, tag?: string, since?: string) => api<Board | { unchanged: true; version: string }>('/taskmaster/tasks?' + qs(root, { tag, since })),
  update: (root: string, tag: string, id: string, patch: TaskPatch) =>
    api<Board>('/taskmaster/tasks/' + encodeURIComponent(id), { method: 'PATCH', json: { root, tag, ...patch } }),
  create: (root: string, tag: string, task: NewTask) => api<{ created: string; board: Board }>('/taskmaster/tasks', { method: 'POST', json: { root, tag, ...task } }),
  job: (root: string) => api<{ job: Job | null }>('/taskmaster/job?' + qs(root)),
  readPRD: (root: string, name: string) => api<{ name: string; content: string }>('/taskmaster/prd?' + qs(root, { name })),
  writePRD: (root: string, name: string, content: string) => api<PRDFile>('/taskmaster/prd', { method: 'PUT', json: { root, name, content } }),
  init: (root: string) => api<{ job: Job }>('/taskmaster/init', { method: 'POST', json: { root } }),
  parsePRD: (root: string, o: ParseOptions) => api<{ job: Job }>('/taskmaster/parse-prd', { method: 'POST', json: { root, ...o } }),
};

/** "3.2" after "3.1", "10" after "9". */
export function compareIds(a: string, b: string): number {
  const pa = a.split('.').map((x) => Number.parseInt(x, 10) || 0);
  const pb = b.split('.').map((x) => Number.parseInt(x, 10) || 0);
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    const d = (pa[i] ?? 0) - (pb[i] ?? 0);
    if (d) return d;
  }
  return 0;
}

const STATUS_ORDER: Record<string, number> = { pending: 1, 'in-progress': 2, review: 3, done: 4, blocked: 5, deferred: 6, cancelled: 7 };
const PRIORITY_ORDER: Record<string, number> = { low: 1, medium: 2, high: 3, critical: 4 };

export type SortField = 'id' | 'title' | 'status' | 'priority';

export function sortTasks(tasks: Task[], field: SortField, asc: boolean): Task[] {
  const dir = asc ? 1 : -1;
  return [...tasks].sort((a, b) => {
    let d = 0;
    if (field === 'id') d = compareIds(a.id, b.id);
    else if (field === 'title') d = a.title.localeCompare(b.title);
    else if (field === 'status') d = (STATUS_ORDER[a.status] ?? 99) - (STATUS_ORDER[b.status] ?? 99);
    else d = (PRIORITY_ORDER[a.priority] ?? 0) - (PRIORITY_ORDER[b.priority] ?? 0);
    return (d || compareIds(a.id, b.id)) * dir;
  });
}

/** The columns of the board: always pending, in progress, done; the others when a task is there. */
export function columns(tasks: Task[]): { status: string; tasks: Task[] }[] {
  const core = new Set(['pending', 'in-progress', 'done']);
  const by = new Map<string, Task[]>();
  for (const t of tasks) by.set(t.status, [...(by.get(t.status) ?? []), t]);
  const known = STATUSES.filter((s) => core.has(s) || by.has(s)).map((s) => ({ status: s as string, tasks: by.get(s) ?? [] }));
  // A status task-master does not know (written by hand) still gets its column.
  for (const [s, list] of by) if (!STATUSES.includes(s as TaskStatus)) known.push({ status: s, tasks: list });
  return known;
}

/** Every task and subtask by id. */
export function indexTasks(tasks: Task[]): Map<string, Task> {
  const m = new Map<string, Task>();
  for (const t of tasks) {
    m.set(t.id, t);
    for (const s of t.subtasks ?? []) m.set(s.id, s);
  }
  return m;
}

/** The message that starts a task in the chat: what to do, its details and how to check it. */
export function taskPrompt(t: Task, labels: { intro: string; details: string; test: string; subtasks: string; deps: string; done: string }): string {
  const parts = [labels.intro.replace('{id}', t.id) + ' ' + t.title];
  if (t.description) parts.push(t.description);
  if (t.details) parts.push(labels.details + '\n' + t.details);
  if (t.testStrategy) parts.push(labels.test + '\n' + t.testStrategy);
  const subs = (t.subtasks ?? []).filter((s) => s.status !== 'done' && s.status !== 'cancelled');
  if (subs.length) parts.push(labels.subtasks + '\n' + subs.map((s) => '- ' + s.id + ' ' + s.title).join('\n'));
  if (t.dependencies.length) parts.push(labels.deps + ' ' + t.dependencies.join(', '));
  parts.push(labels.done.replace('{id}', t.id));
  return parts.join('\n\n');
}
