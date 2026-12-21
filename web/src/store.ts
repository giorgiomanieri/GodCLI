import { createSignal } from 'solid-js';

import { api } from '@/api';
import { allSessions, loadMany } from '@/catalog';
import { activeTab, focusTab, openChooser, openNew, openSession, tabByKey, tabs, updateTab, type View } from '@/tabs';
import type { Provider, Session } from '@/types';

export type { View };
/** The command palette: everything, a new session (folder first), or one project. */
export type PaletteMode = { mode: 'all' } | { mode: 'new'; provider?: Provider } | { mode: 'project'; path: string };
/** What the shown conversation lets others (the palette) do. */
export type Controls = { working: boolean; stop: () => void };

const narrowQuery = window.matchMedia('(max-width: 899px)');
const [narrow, setNarrow] = createSignal(narrowQuery.matches);
const [palette, setPalette] = createSignal<PaletteMode>();
const [help, setHelp] = createSignal(false);
const [sidebarOpen, setSidebarOpen] = createSignal(true);
const [drawerOpen, setDrawerOpen] = createSignal(false);
const [controls, setControls] = createSignal<Controls>();
const [expanded, setExpanded] = createSignal<ReadonlySet<string>>(new Set());

narrowQuery.addEventListener('change', (e) => {
  setNarrow(e.matches);
  setDrawerOpen(false);
});

export { narrow, palette, help, setHelp, sidebarOpen, drawerOpen, setDrawerOpen, controls, setControls };

const PROVIDER_KEY = 'godcli.provider';

/** The agent of the last session started, Claude at first. */
export function lastProvider(): Provider {
  return localStorage.getItem(PROVIDER_KEY) === 'codex' ? 'codex' : 'claude';
}

export const isExpanded = (path: string) => expanded().has(path);

export function expandProject(path: string, open = true) {
  if (isExpanded(path) === open) return;
  const next = new Set(expanded());
  if (open) next.add(path);
  else next.delete(path);
  setExpanded(next);
}

/** True when the menu button must be shown, because the sidebar is hidden. */
export const sidebarHidden = () => (narrow() ? !drawerOpen() : !sidebarOpen());

/** The session of the tab shown. */
export const session = (): Session | undefined => activeTab()?.session;
/** Chat or terminal, for the tab shown. */
export const view = (): View => activeTab()?.view ?? 'chat';

export function setView(v: View) {
  const t = activeTab();
  if (t) updateTab(t.key, { view: v });
}

/** Opens (or shows) the session's tab. */
export function selectSession(s: Session) {
  openSession(s);
  expandProject(s.cwd);
  setDrawerOpen(false);
}

/** Opens a session known only by agent and id (a click on a notification): from the tabs, else the catalog, loading more of it if needed. */
export async function openSessionById(provider: Provider, id: string) {
  if (!id) return;
  const find = () =>
    tabs().find((t) => t.session.provider === provider && t.session.id === id)?.session ??
    allSessions().find((s) => s.provider === provider && s.id === id);
  let s = find();
  if (!s) {
    await loadMany(200);
    s = find();
  }
  if (s) selectSession(s);
}

/** An empty conversation for a folder, in a tab: its first message creates the session. */
export function startNew(cwd: string, provider: Provider) {
  localStorage.setItem(PROVIDER_KEY, provider);
  openNew(cwd, provider);
  expandProject(cwd);
  setDrawerOpen(false);
}

/** A new conversation for a folder, its agent chosen on the chat page. */
export function startChoosing(cwd: string) {
  openChooser(cwd, lastProvider());
  expandProject(cwd);
  setDrawerOpen(false);
}

/** The agent chosen for a tab's new conversation: the chat with that agent takes the card's place. */
export function chooseAgent(tabKey: string, provider: Provider) {
  const tab = tabByKey(tabKey);
  if (!tab) return;
  localStorage.setItem(PROVIDER_KEY, provider);
  updateTab(tabKey, { session: { ...tab.session, provider }, choose: undefined });
}

/** The new conversation of a tab got its id from the server. */
export function sessionCreated(tabKey: string, id: string) {
  const t = tabByKey(tabKey);
  if (t) updateTab(tabKey, { session: { ...t.session, id, lastActivity: new Date().toISOString() } });
}

/** The start screen; the tabs stay open. */
export const goHome = () => focusTab(undefined);

/** Chat ⇄ terminal, for a session that exists. */
export function toggleView() {
  if (!session()?.id) return;
  setView(view() === 'chat' ? 'terminal' : 'chat');
}

export function toggleSidebar() {
  if (narrow()) setDrawerOpen(!drawerOpen());
  else setSidebarOpen(!sidebarOpen());
}

export function openPalette(mode: PaletteMode) {
  setHelp(false);
  setPalette(mode);
}

export const closePalette = () => setPalette(undefined);

export async function logout() {
  try {
    await api('/auth/logout', { method: 'POST' });
  } finally {
    location.reload();
  }
}
