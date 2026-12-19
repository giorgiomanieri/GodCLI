import { createSignal } from 'solid-js';

import { api } from '@/api';
import type { Provider, Session } from '@/types';

/** What the session area shows: the chat or the session's terminal. */
export type View = 'chat' | 'terminal';
/** The command palette: everything, a new session (folder first), or one project. */
export type PaletteMode = { mode: 'all' } | { mode: 'new'; provider?: Provider } | { mode: 'project'; path: string };
/** What the shown conversation lets others (the palette) do. */
export type Controls = { working: boolean; stop: () => void };

const narrowQuery = window.matchMedia('(max-width: 899px)');
const [narrow, setNarrow] = createSignal(narrowQuery.matches);
const [session, setSession] = createSignal<Session>();
const [view, setView] = createSignal<View>('chat');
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

export { narrow, session, view, setView, palette, help, setHelp, sidebarOpen, drawerOpen, setDrawerOpen, controls, setControls };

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

export function selectSession(s: Session) {
  setView('chat');
  setSession(s);
  expandProject(s.cwd);
  setDrawerOpen(false);
}

/** An empty conversation for a folder: its first message creates the session. */
export function startNew(cwd: string, provider: Provider) {
  localStorage.setItem(PROVIDER_KEY, provider);
  setView('chat');
  // Unmount any conversation first, so nothing of it (a message still being sent) carries over.
  setSession(undefined);
  setSession({ provider, id: '', title: '', cwd, model: '', firstTimestamp: '', lastActivity: '' });
  expandProject(cwd);
  setDrawerOpen(false);
}

/** The new conversation got its id from the server. */
export function sessionCreated(id: string) {
  const s = session();
  if (s) setSession({ ...s, id, lastActivity: new Date().toISOString() });
}

export function goHome() {
  setView('chat');
  setSession(undefined);
}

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
