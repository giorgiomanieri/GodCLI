import { api } from '@/api';

/** What POST /api/fs/stat says of a path that exists. */
export type FsEntry = { path: string; kind: 'file' | 'dir'; size: number; mtime: number };

const cache = new Map<string, Promise<FsEntry | undefined>>();
let queue: { path: string; resolve: (e: FsEntry | undefined) => void }[] = [];
let timer: ReturnType<typeof setTimeout> | undefined;

/** Sends the paths asked for in the last moment in one request (a chat names many at once). */
function flush() {
  timer = undefined;
  const batch = queue.splice(0, 100);
  if (queue.length) timer = setTimeout(flush, 0);
  if (!batch.length) return;
  api<{ entries: FsEntry[] }>('/fs/stat', { method: 'POST', json: { paths: batch.map((b) => b.path) } })
    .then((r) => {
      const found = new Map((r?.entries ?? []).map((e) => [e.path, e]));
      for (const b of batch) b.resolve(found.get(b.path));
    })
    .catch(() => {
      for (const b of batch) {
        cache.delete(b.path);
        b.resolve(undefined);
      }
    });
}

/**
 * Whether a full path exists, and as a file or a folder; undefined when it does not (or the
 * server could not say). Kept for the page's life: a card or a folder link does not flicker.
 */
export function statPath(path: string): Promise<FsEntry | undefined> {
  let p = cache.get(path);
  if (!p) {
    p = new Promise((resolve) => queue.push({ path, resolve }));
    cache.set(path, p);
    timer ??= setTimeout(flush, 30);
  }
  return p;
}

/** A path of the chat made full: as written when absolute, else inside the session's folder. */
export function fullPath(path: string, cwd: string): string {
  const p = path.trim();
  if (/^([a-zA-Z]:[\\/]|\\\\|\/)/.test(p)) return p;
  const base = cwd.replace(/[\\/]+$/, '');
  return base ? base + (base.includes('\\') ? '\\' : '/') + p.replace(/^\.[\\/]/, '') : '';
}

/** The path inside the folder, with forward slashes; undefined when it lies outside. */
export function insideFolder(abs: string, cwd: string): string | undefined {
  const norm = (s: string) => s.replace(/\\/g, '/').replace(/\/+$/, '');
  const a = norm(abs);
  const b = norm(cwd);
  if (!b || !a.toLowerCase().startsWith(b.toLowerCase() + '/')) return undefined;
  return a.slice(b.length + 1);
}

/** True in the window of the computer GodCLI runs on: only there files open in its own programs. */
export const onThisComputer = () => ['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname);
