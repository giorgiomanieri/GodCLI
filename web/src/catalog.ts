import { createSignal } from 'solid-js';

import { api } from '@/api';
import { folderName } from '@/format';
import { t } from '@/i18n';
import type { Project, Provider, Session } from '@/types';

const byRecent = <T extends { lastActivity: string }>(a: T, b: T) => Date.parse(b.lastActivity || '') - Date.parse(a.lastActivity || '') || 0;
/** Pinned (favourites) first (in the order the server gave), the others newest first. */
export const byPinnedRecent = <T extends { lastActivity: string; pinned?: boolean }>(a: T, b: T) => {
  if (a.pinned && b.pinned) return 0;
  return (b.pinned ? 1 : 0) - (a.pinned ? 1 : 0) || byRecent(a, b);
};

const [projects, setProjects] = createSignal<Project[]>();
const [projectsError, setProjectsError] = createSignal('');
const [sessions, setSessions] = createSignal<Record<string, Session[]>>({});
const [loadingMany, setLoadingMany] = createSignal(false);
const inflight = new Map<string, Promise<Session[]>>();
let projectsInflight: Promise<Project[]> | undefined;

export { projects, projectsError, loadingMany };

/** The projects, newest activity first. */
export function loadProjects(): Promise<Project[]> {
  projectsInflight ??= api<Project[]>('/projects')
    .then((list) => {
      const sorted = (list ?? []).slice().sort(byPinnedRecent);
      setProjects(sorted);
      setProjectsError('');
      return sorted;
    })
    .catch((e: unknown) => {
      setProjectsError(e instanceof Error ? e.message : t('common.error'));
      setProjects((p) => p ?? []);
      return projects() ?? [];
    })
    .finally(() => (projectsInflight = undefined));
  return projectsInflight;
}

/** The sessions of one project, from the cache unless force. */
export function loadSessions(path: string, force = false): Promise<Session[]> {
  const cached = sessions()[path];
  if (cached && !force) return Promise.resolve(cached);
  const running = inflight.get(path);
  if (running) return running;
  const p = api<Session[]>('/projects/sessions?path=' + encodeURIComponent(path))
    .then((list) => {
      const sorted = (list ?? []).slice().sort(byPinnedRecent);
      setSessions((prev) => ({ ...prev, [path]: sorted }));
      return sorted;
    })
    .catch(() => sessions()[path] ?? [])
    .finally(() => inflight.delete(path));
  inflight.set(path, p);
  return p;
}

/** The sessions of the n most recent projects. */
export async function loadMany(n: number): Promise<void> {
  setLoadingMany(true);
  try {
    const list = projects() ?? (await loadProjects());
    await Promise.all(list.slice(0, n).map((p) => loadSessions(p.path)));
  } finally {
    setLoadingMany(false);
  }
}

export const sessionsOf = (path: string): Session[] => sessions()[path] ?? [];
export const hasSessions = (path: string) => path in sessions();

/** Every session loaded so far, newest first. */
export const allSessions = (): Session[] => Object.values(sessions()).flat().sort(byRecent);
export const recentSessions = (n: number): Session[] => allSessions().slice(0, n);

let refreshTimer: ReturnType<typeof setTimeout> | undefined;

/** Reloads projects and every session list already loaded (soon, once for many calls). */
export function refreshCatalog() {
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(() => {
    void loadProjects();
    for (const path of Object.keys(sessions())) void loadSessions(path, true);
  }, 400);
}

/** Both lists as they are now, to put back when a change fails. */
export type CatalogSnapshot = { projects: Project[] | undefined; sessions: Record<string, Session[]> };
export const snapshotCatalog = (): CatalogSnapshot => ({ projects: projects(), sessions: sessions() });
export function restoreCatalog(snapshot: CatalogSnapshot) {
  setProjects(snapshot.projects);
  setSessions(snapshot.sessions);
}

/** A pinned item goes first; an unpinned one goes back by activity. */
function reorder<T extends { lastActivity: string; pinned?: boolean }>(list: T[], at: number, pinned: boolean): T[] {
  return pinned ? [list[at], ...list.filter((_, i) => i !== at)] : list.slice().sort(byPinnedRecent);
}

/** Changes a session in whichever list holds it, at once (before the server answers). */
export function patchSessionInCatalog(provider: Provider, id: string, patch: Partial<Session>) {
  setSessions((prev) => {
    const next: Record<string, Session[]> = {};
    for (const [path, list] of Object.entries(prev)) {
      const at = list.findIndex((s) => s.provider === provider && s.id === id);
      if (at < 0) {
        next[path] = list;
        continue;
      }
      const patched = list.map((s, i) => (i === at ? { ...s, ...patch } : s));
      next[path] = 'pinned' in patch ? reorder(patched, at, !!patch.pinned) : patched;
    }
    return next;
  });
}

/** Takes a session out of the lists (archived or deleted), and one off its project's count. */
export function removeSessionFromCatalog(provider: Provider, id: string) {
  let from = '';
  setSessions((prev) => {
    const next: Record<string, Session[]> = {};
    for (const [path, list] of Object.entries(prev)) {
      const kept = list.filter((s) => !(s.provider === provider && s.id === id));
      if (kept.length !== list.length) from = path;
      next[path] = kept;
    }
    return next;
  });
  if (from) setProjects((list) => list?.map((p) => (p.path === from ? { ...p, sessionCount: Math.max(0, p.sessionCount - 1) } : p)));
}

export function patchProjectInCatalog(path: string, patch: Partial<Project>) {
  setProjects((list) => {
    if (!list) return list;
    const at = list.findIndex((p) => p.path === path);
    if (at < 0) return list;
    const patched = list.map((p, i) => (i === at ? { ...p, ...patch } : p));
    return 'pinned' in patch ? reorder(patched, at, !!patch.pinned) : patched;
  });
}

export const removeProjectFromCatalog = (path: string) => setProjects((list) => list?.filter((p) => p.path !== path));

/** What to show for a project name: the custom one, else the folder's. */
export const projectDisplayName = (path: string, customName: string) => customName.trim() || folderName(path);
