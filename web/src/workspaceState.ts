import { createSignal } from 'solid-js';

import { wsApi } from '@/workspaceApi';
import { activeTab, tabs } from '@/tabs';

/** What a session's tab shows: the conversation (chat or terminal), its files, git, or its tasks (task-master). */
export type Pane = 'chat' | 'files' | 'git' | 'tasks';

const KEY = 'godcli.panes';

function load(): Record<string, Pane> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(KEY) ?? '{}');
    if (!raw || typeof raw !== 'object') return {};
    const out: Record<string, Pane> = {};
    for (const [k, v] of Object.entries(raw)) if (v === 'files' || v === 'git' || v === 'tasks') out[k] = v;
    return out;
  } catch {
    return {};
  }
}

const [panes, setPanes] = createSignal<Record<string, Pane>>(load());

export const paneOf = (tabKey: string | undefined): Pane => (tabKey ? panes()[tabKey] ?? 'chat' : 'chat');

export function setPane(tabKey: string | undefined, pane: Pane) {
  if (!tabKey || paneOf(tabKey) === pane) return;
  const open = new Set(tabs().map((t) => t.key));
  const next: Record<string, Pane> = {};
  for (const [k, v] of Object.entries(panes())) if (open.has(k) && k !== tabKey) next[k] = v;
  if (pane !== 'chat') next[tabKey] = pane;
  setPanes(next);
  try {
    localStorage.setItem(KEY, JSON.stringify(next));
  } catch {
    // storage full or blocked: the choice lasts for this page
  }
}

/** Something another part asks a tab's Files or Git view to do. */
export type WsRequest =
  | { kind: 'open'; path: string; line?: number; col?: number }
  | { kind: 'quickOpen' }
  | { kind: 'search' }
  | { kind: 'git'; action: 'commit' | 'fetch' | 'pull' | 'push' | 'history' | 'branches' | 'newBranch' };

const [request, setRequest] = createSignal<{ tabKey: string; req: WsRequest; n: number }>();
let counter = 0;
export { request };

/** Asks a tab to show its files or git and do something there. */
export function sendRequest(tabKey: string | undefined, req: WsRequest) {
  if (!tabKey) return;
  setPane(tabKey, req.kind === 'git' ? 'git' : 'files');
  setRequest({ tabKey, req, n: ++counter });
}

/** Opens a project file at a line in the Files view of the shown tab. */
export const openInFiles = (path: string, line?: number, col?: number, tabKey = activeTab()?.key) => sendRequest(tabKey, { kind: 'open', path, line, col });

// The project's file list, for the search by name and the palette, kept a minute.
const [fileLists, setFileLists] = createSignal<Record<string, { files: string[]; at: number }>>({});
const loading = new Map<string, Promise<string[]>>();

export const cachedFiles = (root: string): string[] | undefined => fileLists()[root]?.files;

export function projectFiles(root: string, fresh = false): Promise<string[]> {
  const have = fileLists()[root];
  if (have && !fresh && Date.now() - have.at < 60_000) return Promise.resolve(have.files);
  const pending = loading.get(root);
  if (pending) return pending;
  const p = wsApi
    .files(root)
    .then((r) => {
      setFileLists({ ...fileLists(), [root]: { files: r.files, at: Date.now() } });
      return r.files;
    })
    .finally(() => loading.delete(root));
  loading.set(root, p);
  return p;
}

/** The list changed (a file was made, renamed or deleted). */
export function forgetFiles(root: string) {
  const { [root]: _, ...rest } = fileLists();
  setFileLists(rest);
}

// Files with unsaved changes: the page asks before closing while there are some.
const dirty = new Set<string>();
export function setDirty(id: string, on: boolean) {
  if (on) dirty.add(id);
  else dirty.delete(id);
}
window.addEventListener('beforeunload', (e) => {
  if (dirty.size) e.preventDefault();
});
