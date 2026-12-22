import type { ModelPick } from '@/shownModel';
import { createSignal } from 'solid-js';

import { isRecord } from '@/format';
import { PROVIDERS, type ModelChoice, type Provider, type Session } from '@/types';

/** What a tab shows: the chat or the session's terminal. */
export type View = 'chat' | 'terminal';
/** A handoff written for the next agent, sent with the first message of the tab's new conversation. */
export type Handoff = { id: string; text: string; fromProvider: Provider; fromSessionId: string };
/** One open conversation. The key stays when the session id changes (new session, /clear, agent switch). */
export type Tab = { key: string; session: Session; view: View; handoff?: Handoff; launch?: ModelChoice; pick?: ModelPick; choose?: boolean; preset?: Provider };
export type TabStatus = 'idle' | 'working' | 'waiting';

const STORE_KEY = 'godcli.tabs';

function validTab(v: unknown): v is Tab {
  if (!isRecord(v) || typeof v.key !== 'string' || !isRecord(v.session)) return false;
  const s = v.session;
  return typeof s.id === 'string' && typeof s.cwd === 'string' && PROVIDERS.includes(s.provider as Provider);
}

function load(): { tabs: Tab[]; active?: string } {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(STORE_KEY) ?? 'null');
    if (!isRecord(raw) || !Array.isArray(raw.tabs)) return { tabs: [] };
    const tabs = raw.tabs.filter(validTab).map((t) => ({ ...t, view: t.view === 'terminal' ? ('terminal' as const) : ('chat' as const) }));
    const active = typeof raw.active === 'string' && tabs.some((t) => t.key === raw.active) ? raw.active : undefined;
    return { tabs, active };
  } catch {
    return { tabs: [] };
  }
}

/** A tab stays in the bar only when its session is pinned ("Fissa in alto"); the others share one place. */
export const isPinnedTab = (t: Tab) => !!t.session.id && !!t.session.pinned;

const saved = (() => {
  const s = load();
  // At start only the pinned tabs and the one that was shown come back.
  const tabs = s.tabs.filter((t) => isPinnedTab(t) || t.key === s.active);
  return { tabs: orderPinnedFirst(tabs), active: s.active };
})();

function orderPinnedFirst(list: Tab[]): Tab[] {
  return [...list.filter(isPinnedTab), ...list.filter((t) => !isPinnedTab(t))];
}
const [tabs, setTabsSignal] = createSignal<Tab[]>(saved.tabs);
const [activeKey, setActiveKey] = createSignal<string | undefined>(saved.active);
const [statuses, setStatuses] = createSignal<Record<string, TabStatus>>({});

export { tabs, activeKey };

function persist() {
  try {
    localStorage.setItem(STORE_KEY, JSON.stringify({ tabs: tabs(), active: activeKey() }));
  } catch {
    // storage full or blocked: tabs only last for this page
  }
}

function setTabs(next: Tab[]) {
  setTabsSignal(next);
  persist();
}

let counter = 0;
const newKey = () => 't' + Date.now().toString(36) + (++counter).toString(36);

export const tabByKey = (key: string | undefined): Tab | undefined => (key ? tabs().find((t) => t.key === key) : undefined);
export const activeTab = (): Tab | undefined => tabByKey(activeKey());
export const tabKeys = (): string[] => tabs().map((t) => t.key);

/**
 * Moves a tab to where another one is (dragged onto it), the others shifting by one. The pinned
 * tabs stay before the one that is not: a move across the two groups is refused (false).
 */
export function moveTab(from: string, to: string): boolean {
  const list = tabs().slice();
  const a = list.findIndex((t) => t.key === from);
  const b = list.findIndex((t) => t.key === to);
  if (a < 0 || b < 0 || a === b || isPinnedTab(list[a]) !== isPinnedTab(list[b])) return false;
  const [moved] = list.splice(a, 1);
  list.splice(b, 0, moved);
  setTabs(list);
  return true;
}

export function focusTab(key: string | undefined) {
  setActiveKey(key && tabByKey(key) ? key : undefined);
  persist();
}

/**
 * Shows a session in a tab. A pinned session gets its own tab among the pinned ones; any other
 * takes the place of the tab that is not pinned (there is at most one), so opening sessions does
 * not fill the bar.
 */
function addTab(session: Session, focus = true): string {
  const tab: Tab = { key: newKey(), session, view: 'chat' };
  let list = tabs().slice();
  if (isPinnedTab(tab)) {
    const pinnedCount = list.filter(isPinnedTab).length;
    list.splice(pinnedCount, 0, tab);
  } else {
    const loose = list.find((t) => !isPinnedTab(t));
    if (loose) clearTabStatus(loose.key);
    list = [...list.filter((t) => isPinnedTab(t)), tab];
  }
  setTabs(list);
  if (focus) focusTab(tab.key);
  return tab.key;
}

/** Pins a session's tab (opening it among the pinned ones) or unpins it (closing it unless shown). */
export function setTabPinned(s: Session, pinned: boolean) {
  const same = (t: Tab) => t.session.provider === s.provider && t.session.id === s.id;
  const found = tabs().find(same);
  if (pinned) {
    if (found) setTabs(orderPinnedFirst(tabs().map((t) => (same(t) ? { ...t, session: { ...t.session, pinned: true } } : t))));
    else addTab({ ...s, pinned: true }, false);
    return;
  }
  if (!found) return;
  if (activeKey() !== found.key) {
    closeTab(found.key);
    return;
  }
  // The shown tab stays, as the one not pinned: any other such tab goes.
  setTabs(orderPinnedFirst(tabs().filter((t) => same(t) || isPinnedTab(t)).map((t) => (same(t) ? { ...t, session: { ...t.session, pinned: false } } : t))));
}

/** Shows the tab of a session, opening one if none has it. */
export function openSession(s: Session): string {
  const found = tabs().find((t) => t.session.id && t.session.id === s.id && t.session.provider === s.provider);
  if (found) {
    focusTab(found.key);
    return found.key;
  }
  return addTab(s);
}

/**
 * Shows a new conversation for a folder whose agent is still to be chosen (the chat page
 * shows a card per agent), reusing one already open. provider is only a placeholder.
 */
export function openChooser(cwd: string, provider: Provider, preset?: Provider): string {
  const found = tabs().find((t) => t.choose && !t.session.id && t.session.cwd === cwd);
  if (found) {
    focusTab(found.key);
    updateTab(found.key, { preset });
    return found.key;
  }
  const key = addTab({ provider, id: '', title: '', cwd, model: '', firstTimestamp: '', lastActivity: '' });
  updateTab(key, { choose: true, preset });
  return key;
}

/** Shows an empty conversation for a folder and agent, reusing one already open. */
export function openNew(cwd: string, provider: Provider): string {
  const found = tabs().find((t) => !t.session.id && !t.handoff && !t.choose && t.session.cwd === cwd && t.session.provider === provider);
  if (found) {
    focusTab(found.key);
    return found.key;
  }
  return addTab({ provider, id: '', title: '', cwd, model: '', firstTimestamp: '', lastActivity: '' });
}

export function updateTab(key: string, patch: Partial<Omit<Tab, 'key'>>) {
  if (!tabByKey(key)) return;
  setTabs(tabs().map((t) => (t.key === key ? { ...t, ...patch } : t)));
}

export function closeTab(key: string) {
  const list = tabs();
  const at = list.findIndex((t) => t.key === key);
  if (at < 0) return;
  const next = list.filter((t) => t.key !== key);
  const wasActive = activeKey() === key;
  setTabs(next);
  clearTabStatus(key);
  if (wasActive) focusTab((next[at] ?? next[at - 1])?.key);
}

/** The next (1) or previous (-1) tab, wrapping around. */
export function cycleTab(delta: number) {
  const list = tabs();
  if (!list.length) return;
  const at = list.findIndex((t) => t.key === activeKey());
  const next = at < 0 ? (delta > 0 ? 0 : list.length - 1) : (at + delta + list.length) % list.length;
  focusTab(list[next].key);
}

/** Tab n (1-based); 9 is always the last one, as in browsers. */
export function jumpTab(n: number) {
  const list = tabs();
  const tab = n === 9 ? list[list.length - 1] : list[n - 1];
  if (tab) focusTab(tab.key);
}

/** The session continues under a new id (/clear): its tabs follow it. */
export function moveSession(provider: Provider, fromId: string, toId: string) {
  if (!tabs().some((t) => t.session.provider === provider && t.session.id === fromId)) return;
  setTabs(
    tabs().map((t) =>
      t.session.provider === provider && t.session.id === fromId
        ? { ...t, session: { ...t.session, id: toId, title: '', lastActivity: new Date().toISOString() } }
        : t,
    ),
  );
}

export const tabStatus = (key: string): TabStatus | undefined => statuses()[key];

export function setTabStatus(key: string, status: TabStatus) {
  if (statuses()[key] !== status) setStatuses((prev) => ({ ...prev, [key]: status }));
}

export function clearTabStatus(key: string) {
  if (!(key in statuses())) return;
  const { [key]: _, ...rest } = statuses();
  setStatuses(rest);
}

/** Changes the session of every tab that shows it (a rename, pin or archive). */
export function patchSession(provider: Provider, id: string, patch: Partial<Session>) {
  if (!tabs().some((t) => t.session.provider === provider && t.session.id === id)) return;
  setTabs(tabs().map((t) => (t.session.provider === provider && t.session.id === id ? { ...t, session: { ...t.session, ...patch } } : t)));
}

/** Closes the tabs of a session that no longer exists. */
export function closeSessionTabs(provider: Provider, id: string) {
  for (const t of tabs().filter((x) => x.session.provider === provider && x.session.id === id)) closeTab(t.key);
}
