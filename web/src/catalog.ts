import { createSignal } from 'solid-js';

import { api } from '@/api';
import { t } from '@/i18n';
import type { Project, Session } from '@/types';

const byRecent = <T extends { lastActivity: string }>(a: T, b: T) => Date.parse(b.lastActivity || '') - Date.parse(a.lastActivity || '') || 0;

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
      const sorted = (list ?? []).slice().sort(byRecent);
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
      const sorted = (list ?? []).slice().sort(byRecent);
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
