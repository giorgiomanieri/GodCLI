import { createSignal } from 'solid-js';

import { api } from '@/api';
import type { CloudFolder } from '@/folders';

/** One project that keeps its conversations in its folder (docs/SHARE.md). */
export type ShareReport = { at: string; exported: number; imported: number; conflicts: number; waiting: number; errors?: string[] };
export type ShareStatus = { path: string; enabled: boolean; found: boolean; count: number; last?: ShareReport };
export type ShareOverview = { cloudRoot: string; shareAll: boolean; shareGlobal: boolean; clouds: CloudFolder[]; projects: ShareStatus[] };

const [overview, setOverview] = createSignal<ShareOverview>();
export { overview as shareOverview };

const norm = (p: string) => p.replace(/[\\/]+$/, '').toLowerCase();

/** The projects that share their sessions, by folder. */
export const isShared = (path: string) => !!overview()?.projects.some((p) => norm(p.path) === norm(path));

/** A project outside the cloud folder chosen in the settings (false with none chosen). */
export function outsideCloud(path: string) {
  const root = overview()?.cloudRoot;
  if (!root) return false;
  const r = norm(root);
  const p = norm(path);
  return p !== r && !p.startsWith(r + '\\') && !p.startsWith(r + '/');
}

export async function loadShare(): Promise<ShareOverview | undefined> {
  try {
    const o = await api<ShareOverview>('/share');
    setOverview(o);
    return o;
  } catch {
    return undefined;
  }
}

export async function setCloudRoot(cloudRoot: string) {
  setOverview(await api<ShareOverview>('/share', { method: 'PUT', json: { cloudRoot } }));
}

export async function setShareAll(shareAll: boolean) {
  setOverview(await api<ShareOverview>('/share', { method: 'PUT', json: { shareAll } }));
}

export async function setShareGlobal(shareGlobal: boolean) {
  setOverview(await api<ShareOverview>('/share', { method: 'PUT', json: { shareGlobal } }));
}

export async function setProjectShared(path: string, enabled: boolean, all = false): Promise<ShareStatus> {
  const st = await api<ShareStatus>('/projects/share', { method: 'PUT', json: { path, enabled, all } });
  void loadShare();
  return st;
}

export async function syncProject(path: string): Promise<ShareStatus> {
  const st = await api<ShareStatus>('/projects/share/sync', { method: 'POST', json: { path } });
  void loadShare();
  return st;
}

/** Attachments waiting for the person's answer: copy them into the shared project too? */
export type AssetQuestion = { project: string; name: string; original: string };
const [assetQuestions, setAssetQuestions] = createSignal<AssetQuestion[]>([]);
export { assetQuestions };

/** After an upload in a shared project's chat: ask whether the file goes to the cloud too. */
export function askShareAsset(project: string, name: string, original: string) {
  if (!project || !isShared(project)) return;
  setAssetQuestions((q) => [...q, { project, name, original }]);
}

/** Answers the oldest question: yes copies the file into the project's .godcli/assets. */
export async function answerShareAsset(yes: boolean) {
  const [first, ...rest] = assetQuestions();
  if (!first) return;
  setAssetQuestions(rest);
  if (yes) await api('/projects/share/asset', { method: 'POST', json: { project: first.project, name: first.name } });
}
