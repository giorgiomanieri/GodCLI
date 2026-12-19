import { api, ApiError } from '@/api';

/** The workspace routes (docs/WORKSPACE.md): files, search and git of a project folder. */

export type Entry = { name: string; path: string; kind: 'file' | 'dir'; link?: boolean; size: number; mtime: number; hidden?: boolean; ignored?: boolean };
export type Listing = { path: string; entries: Entry[]; truncated: boolean };
export type FileData = {
  path: string;
  name: string;
  size: number;
  mtime: number;
  hash: string;
  kind: 'text' | 'image' | 'binary' | 'large';
  content?: string;
  eol?: 'crlf' | 'lf';
  bom?: boolean;
};
export type Match = { path: string; line: number; col: number; text: string };
export type SearchResults = { results: Match[]; truncated: boolean; engine: 'rg' | 'go' };
export type GitFile = {
  path: string;
  orig?: string;
  index: string;
  worktree: string;
  kind: 'modified' | 'added' | 'deleted' | 'renamed' | 'untracked' | 'conflicted';
  staged: boolean;
  unstaged: boolean;
};
export type GitStatus = {
  repo: boolean;
  gitMissing?: boolean;
  branch: string;
  detached: boolean;
  head: string;
  hasHead: boolean;
  upstream: string;
  ahead: number;
  behind: number;
  remotes: string[];
  files: GitFile[];
  truncated: boolean;
};
export type Commit = { hash: string; short: string; author: string; email: string; time: number; parents: string[]; subject: string };
export type CommitDetail = Commit & { body: string; diff: string; truncated: boolean };
export type Branch = { name: string; remote: boolean; current: boolean; head: string; upstream?: string; track?: string; time: number; subject: string; merged: boolean };

/** Upload limit of one file (the server refuses more). */
export const MAX_UPLOAD = 200 * 1024 * 1024;

const qs = (root: string, extra: Record<string, string | number | boolean | undefined> = {}) => {
  const p = new URLSearchParams({ root });
  for (const [k, v] of Object.entries(extra)) {
    if (v === undefined || v === false) continue;
    p.set(k, v === true ? '1' : String(v));
  }
  return p.toString();
};

export const wsApi = {
  tree: (root: string, path: string) => api<Listing>('/workspace/tree?' + qs(root, { path })),
  read: (root: string, path: string) => api<FileData>('/workspace/file?' + qs(root, { path })),
  write: (root: string, path: string, body: { content: string; baseHash: string; eol?: string; bom?: boolean; force?: boolean }) =>
    api<FileData>('/workspace/file', { method: 'PUT', json: { root, path, ...body } }),
  rawUrl: (root: string, path: string, v?: number) => '/api/workspace/raw?' + qs(root, { path, v }),
  create: (root: string, path: string, kind: 'file' | 'dir') => api<Entry>('/workspace/create', { method: 'POST', json: { root, path, kind } }),
  rename: (root: string, from: string, to: string) => api<Entry>('/workspace/rename', { method: 'POST', json: { root, from, to } }),
  remove: (root: string, path: string, permanent: boolean) => api<{ trashed: boolean }>('/workspace/delete', { method: 'POST', json: { root, path, permanent } }),
  files: (root: string) => api<{ files: string[]; truncated: boolean }>('/workspace/files?' + qs(root)),
  search: (root: string, q: string, caseSensitive: boolean, regex: boolean, signal?: AbortSignal) =>
    api<SearchResults>('/workspace/search?' + qs(root, { q, case: caseSensitive, regex }), { signal }),
  status: (root: string) => api<GitStatus>('/workspace/git/status?' + qs(root)),
  diff: (root: string, path: string, staged: boolean, untracked: boolean) =>
    api<{ diff: string; truncated: boolean }>('/workspace/git/diff?' + qs(root, { path, staged, untracked })),
  stage: (root: string, paths: string[], all = false) => api<GitStatus>('/workspace/git/stage', { method: 'POST', json: { root, paths, all } }),
  unstage: (root: string, paths: string[], all = false) => api<GitStatus>('/workspace/git/unstage', { method: 'POST', json: { root, paths, all } }),
  discard: (root: string, paths: string[]) => api<GitStatus>('/workspace/git/discard', { method: 'POST', json: { root, paths } }),
  commit: (root: string, message: string) => api<{ commit: string; status: GitStatus }>('/workspace/git/commit', { method: 'POST', json: { root, message } }),
  log: (root: string, skip: number, limit = 50) => api<{ commits: Commit[]; more: boolean }>('/workspace/git/log?' + qs(root, { skip, limit })),
  show: (root: string, hash: string) => api<CommitDetail>('/workspace/git/commit?' + qs(root, { hash })),
  branches: (root: string) => api<{ branches: Branch[] }>('/workspace/git/branches?' + qs(root)),
  createBranch: (root: string, name: string) => api<GitStatus>('/workspace/git/branches', { method: 'POST', json: { root, name } }),
  deleteBranch: (root: string, name: string) => api<GitStatus>('/workspace/git/branches/delete', { method: 'POST', json: { root, name } }),
  checkout: (root: string, name: string, remote: boolean) => api<GitStatus>('/workspace/git/checkout', { method: 'POST', json: { root, name, remote } }),
  net: (root: string, op: 'fetch' | 'pull' | 'push') => api<GitStatus>('/workspace/git/' + op, { method: 'POST', json: { root } }),
};

/** Uploads one file into a folder of the project, reporting progress (0..1). */
export function uploadFile(root: string, dir: string, file: File, overwrite: boolean, onProgress: (p: number) => void, signal?: AbortSignal): Promise<Entry> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/workspace/upload?' + qs(root, { path: dir, overwrite }));
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
    xhr.onload = () => {
      let body: { error?: string; code?: string } | Entry | null = null;
      try {
        body = JSON.parse(xhr.responseText);
      } catch {
        body = null;
      }
      if (xhr.status >= 200 && xhr.status < 300 && body) resolve(body as Entry);
      else {
        const b = (body ?? {}) as { error?: string; code?: string };
        reject(new ApiError(xhr.status, b.error ?? xhr.statusText, b.code ?? ''));
      }
    };
    xhr.onerror = () => reject(new ApiError(0, 'network error'));
    xhr.onabort = () => reject(new ApiError(0, 'aborted', 'ABORTED'));
    signal?.addEventListener('abort', () => xhr.abort());
    const form = new FormData();
    form.append('file', file);
    xhr.send(form);
  });
}

/** The parent folder of a relative path ("" at the top). */
export const parentOf = (path: string) => (path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '');
export const baseName = (path: string) => path.slice(path.lastIndexOf('/') + 1);
export const joinPath = (dir: string, name: string) => (dir ? dir + '/' + name : name);

/** The absolute path of a file of the project, with the folder's own separator. */
export function absolutePath(root: string, rel: string): string {
  if (!rel) return root;
  const sep = root.includes('\\') ? '\\' : '/';
  return root.replace(/[\\/]+$/, '') + sep + rel.split('/').join(sep);
}
