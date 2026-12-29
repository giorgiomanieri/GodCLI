import { createEffect, createRoot, createSignal, onMount } from 'solid-js';

import { api, ApiError } from '@/api';
import { allSessions, projects, refreshCatalog } from '@/catalog';
import { archiveSession } from '@/sessionActions';
import { useEvent, useReconnect } from '@/events';
import { startNew } from '@/store';
import { activeKey, tabByKey, tabs } from '@/tabs';
import { attentionFor } from '@/terminals';
import type { Project, Provider, Session } from '@/types';

/** One nested session, as GET /api/sidebar gives it. */
export type NestRef = { provider: Provider; sessionId: string };
export type Nest = NestRef & { parent: NestRef };

/** A favourite session and its folder. */
export type Favourite = NestRef & { cwd: string };

/** What GET /api/sidebar answers: nested sessions, folder colours, worktree folder → main folder, favourite sessions. */
export type SidebarState = { nests: Nest[]; colors: Record<string, string>; worktrees: Record<string, string>; favourites: Favourite[] };

/** The colours a project folder can take, as the server knows them. */
export const PROJECT_COLORS = ['red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink'] as const;
export type ProjectColor = (typeof PROJECT_COLORS)[number];

/** How each colour is drawn (readable on the light and the dark palettes). */
export const COLOR_VALUES: Record<ProjectColor, string> = {
  red: '#e5484d',
  orange: '#f76b15',
  yellow: '#e2a336',
  green: '#30a46c',
  teal: '#12a594',
  blue: '#3e7bf0',
  purple: '#8e4ec6',
  pink: '#d6409f',
};

const [state, setState] = createSignal<SidebarState>({ nests: [], colors: {}, worktrees: {}, favourites: [] });
export { state as sidebarState };

/** The key of a session in the maps of this file. */
export const keyOf = (s: { provider: string; id: string }) => s.provider + ':' + s.id;
const refKey = (r: NestRef) => r.provider + ':' + r.sessionId;

/** Child key → parent key. */
export const parentOf = (): Map<string, string> => new Map(state().nests.map((n) => [refKey(n), refKey(n.parent)]));

let inflight: Promise<void> | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;

/** Reads the sidebar's state again (once for many calls close together). */
export function loadSidebarState(): Promise<void> {
  inflight ??= api<SidebarState>('/sidebar')
    .then((s) => {
      setState({ nests: s?.nests ?? [], colors: s?.colors ?? {}, worktrees: s?.worktrees ?? {}, favourites: s?.favourites ?? [] });
    })
    .catch(() => undefined)
    .finally(() => (inflight = undefined));
  return inflight!;
}

// Each time the projects are read again (a session started, one created by another session
// through the MCP server), the nesting may have changed too.
createRoot(() =>
  createEffect(() => {
    projects();
    clearTimeout(timer);
    timer = setTimeout(() => void loadSidebarState(), 150);
  }),
);

/** Puts child under parent; throws when the server refuses (a cycle, too deep). */
export async function nestSession(child: Session, parent: Session) {
  const before = state();
  const nest: Nest = { provider: child.provider, sessionId: child.id, parent: { provider: parent.provider, sessionId: parent.id } };
  setState({ ...before, nests: [...before.nests.filter((n) => refKey(n) !== keyOf(child)), nest] });
  try {
    await api('/sidebar/nest', { method: 'PUT', json: nest });
  } catch (e) {
    setState(before);
    throw e;
  }
}

/** Brings a session back to the top level of its project. */
export async function unnestSession(child: Session) {
  const before = state();
  setState({ ...before, nests: before.nests.filter((n) => refKey(n) !== keyOf(child)) });
  try {
    await api('/sidebar/nest/' + child.provider + '/' + encodeURIComponent(child.id), { method: 'DELETE' });
  } catch (e) {
    setState(before);
    throw e;
  }
}

/** Colours a project folder ("" takes the colour away). */
export async function setProjectColor(path: string, color: ProjectColor | '') {
  const before = state();
  const colors = { ...before.colors };
  if (color) colors[path] = color;
  else delete colors[path];
  setState({ ...before, colors });
  try {
    await api('/sidebar/color', { method: 'PUT', json: { path, color } });
  } catch (e) {
    setState(before);
    throw e;
  }
}

export const projectColor = (path: string): ProjectColor | undefined => state().colors[path] as ProjectColor | undefined;

/** The worktree folders whose main checkout is path. */
export const worktreesOf = (path: string): string[] =>
  Object.entries(state().worktrees)
    .filter(([, main]) => main === path)
    .map(([wt]) => wt);

/** The main checkout of a worktree folder, when it is listed as a project too. */
export const mainOf = (path: string, listed: Set<string>): string | undefined => {
  const m = state().worktrees[path];
  return m && listed.has(m) ? m : undefined;
};

/** One row of a project's session tree. */
export type TreeRow = { session: Session; depth: number; children: number; parentKey?: string };

/**
 * The sessions of a project as a tree: a nested session follows its parent, one level in; a
 * session whose parent is not in the list stays at the top. Order is kept (favourites first,
 * then the newest) among siblings. Collapsed parents hide what is under them.
 */
export function buildTree(list: Session[], collapsed: Set<string>): TreeRow[] {
  const parents = parentOf();
  const byKey = new Map(list.map((s) => [keyOf(s), s]));
  const kids = new Map<string, Session[]>();
  const roots: Session[] = [];
  for (const s of list) {
    const p = parents.get(keyOf(s));
    if (p && byKey.has(p) && p !== keyOf(s)) {
      const arr = kids.get(p) ?? [];
      arr.push(s);
      kids.set(p, arr);
    } else roots.push(s);
  }
  const out: TreeRow[] = [];
  const seen = new Set<string>();
  const walk = (s: Session, depth: number, parentKey?: string) => {
    const k = keyOf(s);
    if (seen.has(k)) return; // a cycle in the stored data: shown once
    seen.add(k);
    const children = kids.get(k) ?? [];
    out.push({ session: s, depth, children: children.length, parentKey });
    if (!collapsed.has(k)) for (const c of children) walk(c, depth + 1, k);
  };
  for (const r of roots) walk(r, 0);
  // Sessions only reachable through a cycle: shown at the top so none is lost.
  for (const s of list) if (!seen.has(keyOf(s)) && !hiddenUnderCollapsed(s, parents, collapsed, byKey)) walk(s, 0);
  return out;
}

function hiddenUnderCollapsed(s: Session, parents: Map<string, string>, collapsed: Set<string>, byKey: Map<string, Session>): boolean {
  let k = parents.get(keyOf(s));
  for (let i = 0; k && i < 64; i++) {
    if (collapsed.has(k) && byKey.has(k)) return true;
    k = parents.get(k);
  }
  return false;
}

/** The keys under a session (to leave them out of the "Annida sotto…" choices). */
export function descendantsOf(key: string): Set<string> {
  const parents = parentOf();
  const out = new Set<string>();
  let grew = true;
  while (grew) {
    grew = false;
    for (const [c, p] of parents) if ((p === key || out.has(p)) && !out.has(c) && c !== key) (out.add(c), (grew = true));
  }
  return out;
}

// --- Collapsed parents (kept for the browser session) ---

const COLLAPSED_KEY = 'godcli.sidebar.collapsed';
const readCollapsed = (): Set<string> => {
  try {
    return new Set(JSON.parse(sessionStorage.getItem(COLLAPSED_KEY) || '[]') as string[]);
  } catch {
    return new Set();
  }
};
const [collapsed, setCollapsed] = createSignal(readCollapsed());
export { collapsed };
export function toggleCollapsed(key: string) {
  const next = new Set(collapsed());
  if (next.has(key)) next.delete(key);
  else next.add(key);
  setCollapsed(next);
  try {
    sessionStorage.setItem(COLLAPSED_KEY, JSON.stringify([...next]));
  } catch {
    /* storage full or off: only this page remembers */
  }
}

// --- Multiple selection ---

const [selected, setSelected] = createSignal<Map<string, Session>>(new Map());
const [selectMode, setSelectMode] = createSignal(false);
let anchor = '';
export { selected, selectMode };

export const isSelected = (s: Session) => selected().has(keyOf(s));

/** Projects chosen with the sessions (by path): archived or deleted together. */
const [selectedProjects, setSelectedProjects] = createSignal<Map<string, Project>>(new Map());
export { selectedProjects };
export const isProjectSelected = (p: Project) => selectedProjects().has(p.path);
export const selecting = () => selectMode() || selected().size > 0 || selectedProjects().size > 0;

let projectAnchor = '';

/** Ctrl/Cmd+click on a project, or its box in selection mode. */
export function toggleProjectSelected(p: Project) {
  const next = new Map(selectedProjects());
  if (next.has(p.path)) next.delete(p.path);
  else next.set(p.path, p);
  projectAnchor = p.path;
  setSelectedProjects(next);
}

/** A plain click on a project: it alone is chosen (sessions chosen before are let go). */
export function selectOnlyProject(p: Project) {
  setSelected(new Map());
  setSelectedProjects(new Map([[p.path, p]]));
  projectAnchor = p.path;
}

/** Where the next Shift+click range starts: the last session or project clicked. */
export function setAnchor(s: Session) {
  anchor = keyOf(s);
}
export function setProjectAnchor(p: Project) {
  projectAnchor = p.path;
}

/** Shift+click on a project: every project from the last one clicked to this one. */
export function selectProjectRange(p: Project, ordered: Project[], fallback?: string) {
  const paths = ordered.map((x) => x.path);
  // Nothing clicked yet: the range starts at the project of the open session.
  let from = paths.indexOf(projectAnchor);
  if (from < 0 && fallback) from = paths.indexOf(fallback);
  const to = paths.indexOf(p.path);
  if (from < 0 || to < 0) return toggleProjectSelected(p);
  const [a, b] = from < to ? [from, to] : [to, from];
  const next = new Map(selectedProjects());
  for (let i = a; i <= b; i++) next.set(paths[i], ordered[i]);
  setSelectedProjects(next);
}

/** Drops from the selection the projects no longer listed. */
export function dropSelectedProjects(paths: string[]) {
  const next = new Map(selectedProjects());
  for (const p of paths) next.delete(p);
  setSelectedProjects(next);
}

/** Ctrl/Cmd+click, or a click in selection mode: adds or takes away one session. */
export function toggleSelected(s: Session) {
  const next = new Map(selected());
  const k = keyOf(s);
  if (next.has(k)) next.delete(k);
  else next.set(k, s);
  anchor = k;
  setSelected(next);
}

/** Starts selection mode with all of list chosen (a project's "Select sessions"). */
export function selectAll(list: Session[]) {
  setSelectMode(true);
  const next = new Map(selected());
  for (const s of list) next.set(keyOf(s), s);
  setSelected(next);
}

/** Starts selection mode (with checkboxes) from the row menu, with s chosen. */
export function startSelecting(s?: Session) {
  setSelectMode(true);
  if (s && !isSelected(s)) toggleSelected(s);
}

/**
 * Shift+click: the sessions between the last one clicked and s, as the list shows them.
 * ordered are the sessions on screen, top to bottom.
 */
export function selectRange(s: Session, ordered: Session[], fallback?: Session) {
  const keys = ordered.map(keyOf);
  // Nothing clicked yet (e.g. right after a restart): the range starts at the open session.
  let from = keys.indexOf(anchor);
  if (from < 0 && fallback) from = keys.indexOf(keyOf(fallback));
  const to = keys.indexOf(keyOf(s));
  if (from < 0 || to < 0) return toggleSelected(s);
  const [a, b] = from < to ? [from, to] : [to, from];
  const next = new Map(selected());
  for (let i = a; i <= b; i++) next.set(keys[i], ordered[i]);
  setSelected(next);
}

export function clearSelection() {
  setSelected(new Map());
  setSelectedProjects(new Map());
  setSelectMode(false);
  anchor = '';
  projectAnchor = '';
}

/** Drops from the selection what is no longer listed (archived or deleted). */
export function dropSelected(keys: string[]) {
  const next = new Map(selected());
  for (const k of keys) next.delete(k);
  setSelected(next);
}

// --- Sidebar width ---

const WIDTH_KEY = 'godcli.sidebar.width';
export const MIN_WIDTH = 200;
const DESKTOP = '(min-width: 900px)';
export const maxWidth = () => Math.max(MIN_WIDTH, Math.min(520, Math.round(window.innerWidth * 0.6)));
export const clampWidth = (w: number) => Math.round(Math.max(MIN_WIDTH, Math.min(maxWidth(), w)));

const readWidth = (): number | undefined => {
  const v = Number(localStorage.getItem(WIDTH_KEY));
  return Number.isFinite(v) && v > 0 ? v : undefined;
};
const [width, setWidthSignal] = createSignal<number | undefined>(readWidth());
export { width as sidebarWidth };

/** Writes the width on the page (desktop only: on a phone the sidebar is an overlay). */
function apply() {
  const w = width();
  const root = document.documentElement;
  if (w && window.matchMedia(DESKTOP).matches) root.style.setProperty('--sidebar-w', clampWidth(w) + 'px');
  else root.style.removeProperty('--sidebar-w');
}

export function setSidebarWidth(w: number | undefined, save = true) {
  setWidthSignal(w === undefined ? undefined : clampWidth(w));
  apply();
  if (!save) return;
  try {
    if (w === undefined) localStorage.removeItem(WIDTH_KEY);
    else localStorage.setItem(WIDTH_KEY, String(clampWidth(w)));
  } catch {
    /* storage off: the width lasts until the page closes */
  }
}

/** The width the sidebar has now, in pixels. */
export const currentWidth = (el?: Element | null) => width() ?? Math.round(el?.getBoundingClientRect().width ?? 320);

if (typeof window !== 'undefined') {
  apply();
  window.matchMedia(DESKTOP).addEventListener('change', apply);
  window.addEventListener('resize', apply);
}

// --- What each session does now ---

/** What a session's CLI does: works, waits for an answer, or is open and free. */
export type LiveState = 'working' | 'waiting' | 'idle';
type LiveEntry = { state: LiveState; cwd: string; background?: boolean; asks?: boolean };
type LiveAnswer = { sessions: (NestRef & LiveEntry)[] };

const [live, setLive] = createSignal<Record<string, LiveEntry>>({});
let liveTimer: ReturnType<typeof setTimeout> | undefined;

/** Reads from the server which sessions run now (at start, after a reconnect, for a folder not known yet). */
export function loadLive(): Promise<void> {
  return api<LiveAnswer>('/sidebar/live')
    .then((a) => {
      const next: Record<string, LiveEntry> = {};
      for (const s of a?.sessions ?? []) next[refKey(s)] = { state: s.state, cwd: s.cwd, background: s.background, asks: s.asks };
      setLive(next);
    })
    .catch(() => undefined);
}
const loadLiveSoon = () => {
  clearTimeout(liveTimer);
  liveTimer = setTimeout(() => void loadLive(), 1000);
};

/** A session the lists do not hold yet, or hold without its title: they need a reload. */
const catalogLacks = (provider: Provider, id: string) => {
  const s = allSessions().find((x) => x.provider === provider && x.id === id);
  return !s || !s.title;
};

/** Reloads the lists until they hold a new session with its title: the server
    lists its file, and its title, some seconds after the event that announced it. */
const chasing = new Set<string>();
function refreshForNew(provider: Provider, id: string) {
  const k = provider + ':' + id;
  if (chasing.has(k)) return;
  chasing.add(k);
  const waits = [0, 2000, 4000, 6000, 8000, 10000, 15000];
  const step = (i: number) => {
    if (i >= waits.length || !catalogLacks(provider, id)) return void chasing.delete(k);
    setTimeout(() => {
      refreshCatalog();
      setTimeout(() => step(i + 1), 600);
    }, waits[i]);
  };
  step(0);
}

/** Keeps the map up to date from the chat's events, for the life of the component (the sidebar). */
export function useLiveActivity() {
  onMount(() => void loadLive());
  useEvent('activity', (e) => {
    const k = e.provider + ':' + e.sessionId;
    const cur = live()[k];
    if ((e as { closed?: boolean }).closed) {
      if (cur) {
        const { [k]: _, ...rest } = live();
        setLive(rest);
      }
      return;
    }
    const background = !!(e as { background?: boolean }).background;
    const asks = !!(e as { asks?: boolean }).asks;
    if (cur?.state === e.state && !!cur.background === background && !!cur.asks === asks) return;
    // A turn ended: a new session now has its file and, soon, its title.
    if (e.state === 'idle' && cur && catalogLacks(e.provider, e.sessionId)) refreshForNew(e.provider, e.sessionId);
    setLive({ ...live(), [k]: { state: e.state, cwd: cur?.cwd ?? '', background, asks } });
    if (!cur?.cwd) loadLiveSoon();
  });
  useEvent('session_started', (e) => {
    const k = e.provider + ':' + e.sessionId;
    const next = { ...live() };
    const prev = e.previousSessionId && e.previousSessionId !== e.sessionId ? e.provider + ':' + e.previousSessionId : '';
    const moved = prev ? next[prev] : undefined;
    if (prev) delete next[prev];
    next[k] = moved ?? next[k] ?? { state: 'idle', cwd: '' };
    setLive(next);
    if (!next[k].cwd) loadLiveSoon();
    if (catalogLacks(e.provider, e.sessionId)) refreshForNew(e.provider, e.sessionId);
  });
  useReconnect(() => void loadLive());
}

/** The folder of a running session: from the server, else from its tab or the lists. */
function cwdOf(k: string, entry: LiveEntry): string {
  if (entry.cwd) return entry.cwd;
  return tabs().find((t) => t.session.id && keyOf(t.session) === k)?.session.cwd ?? allSessions().find((s) => keyOf(s) === k)?.cwd ?? '';
}

/** What the dot of a session row says; undefined: nothing to say. */
export type RowStatus = 'waiting' | 'working' | 'background' | 'idle';

/**
 * The state of a session as its row shows it: waiting (a permission, or a question in its
 * terminal), working, or free; free only for a session open in a tab, as in CodeCLI, so old
 * sessions do not all carry a dot.
 */
export function sessionStatus(s: { provider: Provider; id: string }): RowStatus | undefined {
  if (!s.id) return undefined;
  const k = keyOf(s);
  const state = live()[k]?.state;
  // asks: it works, or is free, with a question still open for the person.
  if (state === 'waiting' || live()[k]?.asks || attentionFor(s.provider, s.id)) return 'waiting';
  if (state === 'working') return 'working';
  if (live()[k]?.background) return 'background';
  if (tabs().some((t) => t.session.id === s.id && t.session.provider === s.provider)) return 'idle';
  return undefined;
}

/** True when the session works or waits for an answer (the Running tab). */
export const isRunning = (s: { provider: Provider; id: string }) => {
  const st = sessionStatus(s);
  return st === 'working' || st === 'waiting';
};

/** The running sessions (working or waiting), with their folder. */
export function runningSessions(): { key: string; cwd: string }[] {
  return Object.entries(live())
    .filter(([, e]) => e.state !== 'idle')
    .map(([key, e]) => ({ key, cwd: cwdOf(key, e) }));
}

/**
 * The dot of a project (closed too): the most pressing state among its sessions, waiting
 * before working. keys are the sessions of its folders that the page knows; folders catch
 * the running ones not loaded yet.
 */
export function projectStatus(folders: string[], known: Session[]): { state: 'waiting' | 'working'; count: number } | undefined {
  const inFolders = new Set(folders.map((f) => f.toLowerCase()));
  const keys = new Set(known.map(keyOf));
  for (const r of runningSessions()) if (r.cwd && inFolders.has(r.cwd.toLowerCase())) keys.add(r.key);
  let waiting = 0;
  let working = 0;
  for (const k of keys) {
    const i = k.indexOf(':');
    const st = sessionStatus({ provider: k.slice(0, i) as Provider, id: k.slice(i + 1) });
    if (st === 'waiting') waiting++;
    else if (st === 'working') working++;
  }
  if (waiting) return { state: 'waiting', count: waiting };
  if (working) return { state: 'working', count: working };
  return undefined;
}

// --- Tabs above the list, and the order of the projects ---

/** All projects, the favourites only, or the running sessions only. */
export type SidebarFilter = 'all' | 'favourites' | 'running';
const [filter, setFilter] = createSignal<SidebarFilter>('all');
export { filter as sidebarFilter, setFilter as setSidebarFilter };

/** The folders holding a favourite session: from the server, corrected by the lists loaded since. */
export function favouriteFolders(): Set<string> {
  const loaded = new Map(allSessions().map((s) => [keyOf(s), s]));
  const out = new Set<string>();
  for (const f of state().favourites) {
    const s = loaded.get(refKey(f));
    if (!s || s.pinned) out.add(f.cwd.toLowerCase());
  }
  for (const s of loaded.values()) if (s.pinned) out.add(s.cwd.toLowerCase());
  return out;
}

export type ProjectSort = 'date' | 'name';
const SORT_KEY = 'godcli.sidebar.sort';
const readSort = (): ProjectSort => {
  try {
    return localStorage.getItem(SORT_KEY) === 'name' ? 'name' : 'date';
  } catch {
    return 'date';
  }
};
const [projectSort, setProjectSortSignal] = createSignal<ProjectSort>(readSort());
export { projectSort };

/** Sorts the projects by last activity or by name, and remembers it on this device. */
export function setProjectSort(sort: ProjectSort) {
  setProjectSortSignal(sort);
  try {
    localStorage.setItem(SORT_KEY, sort);
  } catch {
    /* storage full or off: only this page remembers */
  }
}

const byDate = (a: Project, b: Project) => Date.parse(b.lastActivity || '') - Date.parse(a.lastActivity || '') || 0;
const byName = (a: Project, b: Project) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true });

/** The projects in the order chosen; favourites stay first, in the order the server gave. */
export function sortProjects(list: Project[], sort: ProjectSort): Project[] {
  const pinned = list.filter((p) => p.pinned);
  const rest = list.filter((p) => !p.pinned).sort(sort === 'name' ? byName : byDate);
  return [...pinned, ...rest];
}

// --- A new session nested under another ---

const PENDING_KEY = 'godcli.sidebar.pendingNests';
type Pending = Record<string, NestRef & { tries?: number }>;
const readPending = (): Pending => {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(PENDING_KEY) || '{}');
    return v && typeof v === 'object' ? (v as Pending) : {};
  } catch {
    return {};
  }
};
const [pending, setPendingSignal] = createSignal<Pending>(readPending());
function setPending(next: Pending) {
  setPendingSignal(next);
  try {
    localStorage.setItem(PENDING_KEY, JSON.stringify(next));
  } catch {
    /* storage full or off: only this page remembers */
  }
}
const dropPending = (tabKey: string) => {
  const { [tabKey]: _, ...rest } = pending();
  setPending(rest);
};

/**
 * Opens a new conversation in parent's folder, with its agent, and remembers to nest it under
 * parent: the session gets its id with its first message, then it goes under parent.
 */
export function startNested(parent: Session) {
  startNew(parent.cwd, parent.provider);
  const tab = activeKey();
  if (tab) setPending({ ...pending(), [tab]: { provider: parent.provider, sessionId: parent.id } });
}

/** The parent a new conversation will be nested under, if any (its tab key). */
export const pendingParent = (tabKey: string): NestRef | undefined => pending()[tabKey];

const settling = new Set<string>();

/** Nests the session of tabKey once it has an id; the catalog may not know it for a moment, so it tries again. */
async function settle(tabKey: string, child: NestRef, parent: NestRef & { tries?: number }) {
  if (settling.has(tabKey)) return;
  settling.add(tabKey);
  try {
    for (let i = parent.tries ?? 0; i < 20; i++) {
      try {
        await nestSession({ provider: child.provider, id: child.sessionId } as Session, { provider: parent.provider, id: parent.sessionId } as Session);
        void loadSidebarState();
        break;
      } catch (e) {
        // Not indexed yet: wait and try again; any other refusal ends it.
        if (!(e instanceof ApiError && e.status === 404)) break;
        await new Promise((r) => setTimeout(r, 1500));
      }
    }
  } finally {
    settling.delete(tabKey);
    dropPending(tabKey);
  }
}

createRoot(() =>
  createEffect(() => {
    tabs();
    for (const [tabKey, parent] of Object.entries(pending())) {
      const tab = tabByKey(tabKey);
      // The tab was closed before its first message: nothing to nest.
      if (!tab) {
        if (!settling.has(tabKey)) dropPending(tabKey);
        continue;
      }
      if (tab.session.id && !(tab.session.provider === parent.provider && tab.session.id === parent.sessionId)) {
        void settle(tabKey, { provider: tab.session.provider, sessionId: tab.session.id }, parent);
      }
    }
  }),
);

// --- A session that replaces another (agent switch) ---

const REPLACE_KEY = 'godcli.sidebar.pendingReplaces';
/** The session replaced, the name and favourite mark the new one takes over. */
type Replace = { from: NestRef; title: string; pinned?: boolean };
const readReplaces = (): Record<string, Replace> => {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(REPLACE_KEY) || '{}');
    return v && typeof v === 'object' ? (v as Record<string, Replace>) : {};
  } catch {
    return {};
  }
};
const [replaces, setReplacesSignal] = createSignal<Record<string, Replace>>(readReplaces());
function setReplaces(next: Record<string, Replace>) {
  setReplacesSignal(next);
  try {
    localStorage.setItem(REPLACE_KEY, JSON.stringify(next));
  } catch {
    /* storage full or off: only this page remembers */
  }
}
const dropReplace = (tabKey: string) => {
  const { [tabKey]: _, ...rest } = replaces();
  setReplaces(rest);
};

/**
 * After an agent switch the tab's new session takes the old one's place: once it has its id
 * (with its first message) it gets the same name, favourite mark and parent, the sessions
 * nested under the old one move under it, and the old one goes to the trash (30 days).
 */
export function replaceOnSwitch(tabKey: string, from: Session) {
  setReplaces({ ...replaces(), [tabKey]: { from: { provider: from.provider, sessionId: from.id }, title: from.customTitle || from.title || '', pinned: from.pinned } });
}

const replacing = new Set<string>();

async function settleReplace(tabKey: string, to: NestRef, r: Replace) {
  if (replacing.has(tabKey)) return;
  replacing.add(tabKey);
  try {
    const body: { title?: string; pinned?: boolean } = {};
    if (r.title) body.title = r.title;
    if (r.pinned) body.pinned = true;
    // The catalog may not know the new session for a moment: wait and try again.
    let known = false;
    for (let i = 0; i < 20 && !known; i++) {
      try {
        await api('/sessions/' + to.provider + '/' + encodeURIComponent(to.sessionId), { method: 'PATCH', json: body });
        known = true;
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 404)) break;
        await new Promise((res) => setTimeout(res, 1500));
      }
    }
    if (!known) return;
    const child = { provider: to.provider, id: to.sessionId } as Session;
    const fromKey = refKey(r.from);
    const parent = state().nests.find((n) => refKey(n) === fromKey)?.parent;
    try {
      if (parent) await nestSession(child, { provider: parent.provider, id: parent.sessionId } as Session);
      for (const n of state().nests.filter((x) => refKey(x.parent) === fromKey)) {
        await nestSession({ provider: n.provider, id: n.sessionId } as Session, child);
      }
    } catch {
      /* the nesting stays as it was; the rest goes on */
    }
    await archiveSession({ provider: r.from.provider, id: r.from.sessionId } as Session);
    void loadSidebarState();
    refreshCatalog();
  } finally {
    replacing.delete(tabKey);
    dropReplace(tabKey);
  }
}

createRoot(() =>
  createEffect(() => {
    tabs();
    for (const [tabKey, r] of Object.entries(replaces())) {
      const tab = tabByKey(tabKey);
      // The tab was closed before its first message: the old session stays as it is.
      if (!tab) {
        if (!replacing.has(tabKey)) dropReplace(tabKey);
        continue;
      }
      if (tab.session.id && !(tab.session.provider === r.from.provider && tab.session.id === r.from.sessionId)) {
        void settleReplace(tabKey, { provider: tab.session.provider, sessionId: tab.session.id }, r);
      }
    }
  }),
);
