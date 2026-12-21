import { api } from '@/api';

export type FolderEntry = { name: string; path: string };
export type CloudFolder = FolderEntry & { kind: string };
/** What GET /api/folders answers: a folder's subfolders, and where else one can start. */
export type FolderList = {
  path: string;
  parent?: string;
  home: string;
  roots?: FolderEntry[];
  clouds?: CloudFolder[];
  dirs: FolderEntry[];
  branch?: string;
};

export const listFolder = (path = '') => api<FolderList>('/folders' + (path ? '?path=' + encodeURIComponent(path) : ''));
export const makeFolder = (parent: string, name: string) => api<FolderEntry>('/folders', { method: 'POST', json: { parent, name } });
/** Windows' "choose a folder" window (only in the GodCLI window on this computer); "" when cancelled. */
export const pickFolder = (start: string) => api<{ path: string }>('/desktop/pick-folder', { method: 'POST', json: { start } }).then((r) => r.path);

/** The steps from the root to path, for the breadcrumb: C:\ › Users › me. */
export function crumbs(path: string): FolderEntry[] {
  const win = /^[a-zA-Z]:/.test(path) || path.includes('\\');
  const sep = win ? '\\' : '/';
  const parts = path.split(/[\\/]+/).filter(Boolean);
  const out: FolderEntry[] = [];
  let acc = win ? '' : '/';
  if (!win) out.push({ name: '/', path: '/' });
  parts.forEach((p, i) => {
    acc = win ? (i === 0 ? p + sep : acc + (acc.endsWith(sep) ? '' : sep) + p) : acc + (acc.endsWith('/') ? '' : '/') + p;
    out.push({ name: p, path: acc });
  });
  return out;
}
