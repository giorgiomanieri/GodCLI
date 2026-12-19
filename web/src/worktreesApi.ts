import { createSignal } from 'solid-js';

import { api, ApiError } from '@/api';
import type { Project } from '@/types';

/** One git worktree of a repository, with its state (GET /api/worktrees). */
export type Worktree = {
  path: string;
  branch: string;
  head: string;
  isMain: boolean;
  isCurrent: boolean;
  isLocked: boolean;
  isDetached: boolean;
  isPrunable: boolean;
  changedFiles: number;
  ahead: number;
  behind: number;
  lastCommitSubject: string;
  lastCommitDate: string;
  linkedProject: boolean;
  projectArchived: boolean;
};

export type WorktreeListing = { root: string; baseBranch: string; branches: string[]; worktrees: Worktree[] };

export type MergeResult = {
  merge: { mergedBranch: string; targetBranch: string; squash: boolean; removedWorktree: boolean; cleanupError?: string };
  archivedProject?: string;
};

export const listWorktrees = (project: string) => api<WorktreeListing>('/worktrees?project=' + encodeURIComponent(project));

/** A new worktree in <repo>-worktrees/<branch>, already among the projects. */
export const createWorktree = (project: string, branch: string, baseBranch: string) =>
  api<{ worktree: { path: string; branch: string; createdBranch: boolean }; project: Project }>('/worktrees/create', { method: 'POST', json: { project, branch, baseBranch } });

export const openWorktree = (project: string, path: string) => api<{ project: Project }>('/worktrees/open', { method: 'POST', json: { project, path } });

/** A merge refused for conflicts (already undone), with the conflicted paths. */
export class WorktreeConflict extends ApiError {
  constructor(message: string, readonly files: string[]) {
    super(409, message, 'WORKTREE_MERGE_CONFLICT');
  }
}

/** Merges a worktree's branch into the main checkout; a conflict throws WorktreeConflict. */
export async function mergeWorktree(project: string, path: string, o: { squash: boolean; message: string; removeAfterMerge: boolean }): Promise<MergeResult> {
  const res = await fetch('/api/worktrees/merge', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ project, path, ...o }),
  });
  const body = res.headers.get('Content-Type')?.includes('application/json') ? await res.json() : null;
  if (res.ok) return body as MergeResult;
  const message = typeof body?.error === 'string' ? body.error : res.statusText;
  if (body?.code === 'WORKTREE_MERGE_CONFLICT' && Array.isArray(body.files)) throw new WorktreeConflict(message, body.files.map(String));
  throw new ApiError(res.status, message, typeof body?.code === 'string' ? body.code : '');
}

export const removeWorktree = (project: string, path: string, force: boolean, deleteBranch: boolean) =>
  api<{ remove: { removedPath: string; branch: string; branchDeleted: boolean }; archivedProject: string }>('/worktrees/remove', {
    method: 'POST',
    json: { project, path, force, deleteBranch },
  });

/** The branch names the server accepts (same rules as internal/worktrees.ValidBranch). */
export function validBranch(name: string): boolean {
  if (!name || name.length > 200 || !/^[A-Za-z0-9._/-]+$/.test(name)) return false;
  if (/^[-/]|[/.]$|\.\.|\/\//.test(name)) return false;
  return name.split('/').every((c) => !c.startsWith('.') && !c.toLowerCase().endsWith('.lock'));
}

/** The branch as the folder name the server gives the worktree. */
export const worktreeFolder = (branch: string) =>
  branch
    .replace(/[/\\:*?"<>|\s]+/g, '-')
    .replace(/\.+$/, '')
    .replace(/^-+|-+$/g, '');

const [worktreesOf, setWorktreesOf] = createSignal<{ path: string; name: string }>();

export { worktreesOf };
/** Opens the Worktrees panel of a project. */
export const openWorktrees = (path: string, name: string) => setWorktreesOf({ path, name });
export const closeWorktrees = () => setWorktreesOf(undefined);
