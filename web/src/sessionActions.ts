import { createSignal } from 'solid-js';

import { api, ApiError } from '@/api';
import {
  patchProjectInCatalog,
  patchSessionInCatalog,
  projectDisplayName,
  refreshCatalog,
  removeProjectFromCatalog,
  removeSessionFromCatalog,
  restoreCatalog,
  sessionsOf,
  snapshotCatalog,
} from '@/catalog';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { activeKey, closeSessionTabs, patchSession, tabByKey, setTabPinned } from '@/tabs';
import type { Project, Session } from '@/types';

/** A short message over the workspace: a copy done, or a change the server refused. */
export type Notice = { text: string; kind: 'info' | 'error' };

const [notice, setNotice] = createSignal<Notice>();
const [renameRequest, setRenameRequest] = createSignal<string>();
export { notice, renameRequest };

let noticeTimer: ReturnType<typeof setTimeout> | undefined;

export function showNotice(text: string, kind: Notice['kind'] = 'info') {
  clearTimeout(noticeTimer);
  setNotice({ text, kind });
  noticeTimer = setTimeout(() => setNotice(undefined), kind === 'error' ? 9000 : 2500);
}

export function dismissNotice() {
  clearTimeout(noticeTimer);
  setNotice(undefined);
}

const fail = (e: unknown) => showNotice(t('sessions.failed', { message: errorText(e) }), 'error');

const sessionPath = (s: Session) => '/sessions/' + s.provider + '/' + encodeURIComponent(s.id);
const sameSession = (a: Session, b: Session) => a.provider === b.provider && a.id === b.id;

/** The session with what the lists know about it (pinned, custom title), over the tab's copy. */
export function liveSession(s: Session): Session {
  const known = sessionsOf(s.cwd).find((x) => sameSession(x, s));
  return known ? { ...s, ...known } : s;
}

/** A change shown at once: in the lists and in every tab with the session. */
function applyLocal(s: Session, patch: Partial<Session>) {
  patchSessionInCatalog(s.provider, s.id, patch);
  patchSession(s.provider, s.id, patch);
}

const patchRemote = (s: Session, body: { title?: string; pinned?: boolean; archived?: boolean }) =>
  api<Session>(sessionPath(s), { method: 'PATCH', json: body });

/** Renames a session ("" goes back to the title from the transcript). */
export async function renameSession(s: Session, title: string) {
  const value = title.trim().slice(0, 200);
  const before = { title: s.title, customTitle: s.customTitle ?? '' };
  applyLocal(s, value ? { title: value, customTitle: value } : { customTitle: '' });
  try {
    const updated = await patchRemote(s, { title: value });
    applyLocal(s, { title: updated.title, customTitle: updated.customTitle ?? '' });
  } catch (e) {
    applyLocal(s, before);
    fail(e);
  }
}

/** Pins a session at the top, among the tabs ("Fissa in alto"), or unpins it. */
export async function pinSession(s: Session, pinned: boolean) {
  const snapshot = snapshotCatalog();
  applyLocal(s, { pinned });
  setTabPinned(s, pinned);
  try {
    await patchRemote(s, { pinned });
    refreshCatalog();
  } catch (e) {
    restoreCatalog(snapshot);
    patchSession(s.provider, s.id, { pinned: !pinned });
    setTabPinned(s, !pinned);
    fail(e);
  }
}

/** Hides a session from the lists; its files stay. */
export async function archiveSession(s: Session, archived = true) {
  const snapshot = snapshotCatalog();
  if (archived) removeSessionFromCatalog(s.provider, s.id);
  else applyLocal(s, { archived: false });
  patchSession(s.provider, s.id, { archived });
  try {
    await patchRemote(s, { archived });
    refreshCatalog();
  } catch (e) {
    restoreCatalog(snapshot);
    patchSession(s.provider, s.id, { archived: !archived });
    fail(e);
  }
}

/** Puts an archived session back; throws when the server refuses. */
export async function restoreSession(s: Session) {
  await patchRemote(s, { archived: false });
  refreshCatalog();
}

/** Deletes the session's files for good; an open one is closed first. Throws when the server refuses (409 SESSION_RUNNING when it could not be closed). */
export async function deleteSession(s: Session) {
  await api(sessionPath(s), { method: 'DELETE' });
  removeSessionFromCatalog(s.provider, s.id);
  closeSessionTabs(s.provider, s.id);
}

const patchProjectRemote = (p: Project, body: { name?: string; pinned?: boolean; archived?: boolean }) =>
  api<Project>('/projects', { method: 'PATCH', json: { path: p.path, ...body } });

/** Renames a project ("" goes back to the folder name). */
export async function renameProject(p: Project, name: string) {
  const value = name.trim().slice(0, 200);
  const before = { name: p.name, customName: p.customName ?? '' };
  patchProjectInCatalog(p.path, { customName: value, name: projectDisplayName(p.path, value) });
  try {
    const updated = await patchProjectRemote(p, { name: value });
    patchProjectInCatalog(p.path, { customName: updated.customName ?? '', name: updated.name });
  } catch (e) {
    patchProjectInCatalog(p.path, before);
    fail(e);
  }
}

/** Marks a project as a favourite (stored as "pinned", like sessions). */
export async function pinProject(p: Project, pinned: boolean) {
  const snapshot = snapshotCatalog();
  patchProjectInCatalog(p.path, { pinned });
  try {
    await patchProjectRemote(p, { pinned });
    refreshCatalog();
  } catch (e) {
    restoreCatalog(snapshot);
    fail(e);
  }
}

/** Hides a project and its sessions from the lists; the files stay. */
export async function archiveProject(p: Project) {
  const snapshot = snapshotCatalog();
  removeProjectFromCatalog(p.path);
  try {
    await patchProjectRemote(p, { archived: true });
    refreshCatalog();
  } catch (e) {
    restoreCatalog(snapshot);
    fail(e);
  }
}

/** Puts an archived project back; throws when the server refuses. */
export async function restoreProject(p: Project) {
  await patchProjectRemote(p, { archived: false });
  refreshCatalog();
}

export async function copySessionId(s: Session) {
  try {
    await navigator.clipboard.writeText(s.id);
    showNotice(t('sessions.idCopied'));
  } catch {
    showNotice(s.id);
  }
}

/** Copies a project's folder path (from its menu). */
export async function copyProjectPath(p: Project) {
  try {
    await navigator.clipboard.writeText(p.path);
    showNotice(t('sidebar.project.pathCopied'));
  } catch {
    showNotice(p.path);
  }
}

/** Asks the header of a tab to start renaming its session (from the palette). */
export function requestRename(tabKey = activeKey()) {
  if (tabKey && tabByKey(tabKey)?.session.id) setRenameRequest(tabKey);
}
export const clearRenameRequest = () => setRenameRequest(undefined);

/** One session a bulk action could not change, with why. */
export type BulkFailure = { session: Session; message: string };

const failureText = (e: unknown) => (e instanceof ApiError && (e.code === 'SESSION_RUNNING' || e.status === 409) ? t('sessions.running') : errorText(e));

/**
 * Archives many sessions, one request each as "Archivia" does for one; the lists drop them at
 * once and get them back from the server when a request fails. Answers the failures.
 */
export async function archiveSessions(list: Session[]): Promise<BulkFailure[]> {
  const failures: BulkFailure[] = [];
  for (const s of list) {
    removeSessionFromCatalog(s.provider, s.id);
    patchSession(s.provider, s.id, { archived: true });
  }
  await Promise.all(
    list.map(async (s) => {
      try {
        await patchRemote(s, { archived: true });
      } catch (e) {
        patchSession(s.provider, s.id, { archived: false });
        failures.push({ session: s, message: failureText(e) });
      }
    }),
  );
  refreshCatalog();
  return failures;
}

/** Deletes many sessions for good, one after the other as "Elimina" does for one. Answers the failures. */
export async function deleteSessions(list: Session[]): Promise<BulkFailure[]> {
  const failures: BulkFailure[] = [];
  for (const s of list) {
    try {
      await deleteSession(s);
    } catch (e) {
      failures.push({ session: s, message: failureText(e) });
    }
  }
  refreshCatalog();
  return failures;
}
