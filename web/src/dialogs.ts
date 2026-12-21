import { createSignal } from 'solid-js';

import { modelChoice } from '@/agents';
import { activeTab, tabByKey, tabs } from '@/tabs';
import { otherProvider, type ModelChoice, type Project, type Provider, type Session } from '@/types';

/** The sections of the settings window, in order. */
export type SettingsTab = 'appearance' | 'notifications' | 'agents' | 'remote' | 'language' | 'voice' | 'integrations' | 'plugins' | 'desktop' | 'browser' | 'cloud' | 'import' | 'usage' | 'about';

/** The dialog over the workspace, at most one at a time. */
export type DialogState =
  | { kind: 'clear'; tabKey: string }
  | { kind: 'switch'; tabKey: string; to: Provider; choice: ModelChoice; codeMode?: boolean }
  | { kind: 'settings'; tab?: SettingsTab }
  | { kind: 'deleteSession'; session: Session; back?: boolean }
  | { kind: 'archived' }
  | { kind: 'terminal'; terminalId: string; title: string }
  | { kind: 'image'; src: string; alt: string; list?: { src: string; alt: string }[]; index?: number }
  | { kind: 'sideQuestion'; provider: Provider; sessionId: string; question?: string }
  | { kind: 'workQueue' }
  | { kind: 'cloud' }
  | { kind: 'plugin'; name: string; title: string }
  | { kind: 'browser' }
  | { kind: 'taskmaster'; root: string }
  | { kind: 'context'; dir: string; title: string }
  | { kind: 'renameProject'; project: Project; name: string };

const [dialog, setDialog] = createSignal<DialogState>();

export { dialog };
export const openDialog = (d: DialogState) => setDialog(d);
export const closeDialog = () => setDialog(undefined);

/** True when the tab holds a Claude session whose context can be cleared. */
export function canClear(tabKey: string | undefined): boolean {
  const s = tabByKey(tabKey)?.session;
  return !!s && s.provider === 'claude' && !!s.id;
}

/** Asks to confirm "Azzera contesto" for a tab (the shown one by default). */
export function requestClear(tabKey = activeTab()?.key) {
  if (tabKey && canClear(tabKey)) openDialog({ kind: 'clear', tabKey });
}

/** True when the tab's conversation can move to the other agent. */
export const canSwitch = (tabKey: string | undefined): boolean => !!tabByKey(tabKey)?.session.id;

/** Opens "Passa a …" for a tab, with the model chosen (the last one for that agent by default). */
export function requestSwitch(tabKey = activeTab()?.key, to?: Provider, choice?: ModelChoice) {
  const tab = tabByKey(tabKey);
  if (!tab || !tab.session.id) return;
  const target = to ?? otherProvider(tab.session.provider);
  openDialog({ kind: 'switch', tabKey: tab.key, to: target, choice: choice ?? modelChoice(target) });
}

export const openTerminalDialog = (terminalId: string, title: string) => openDialog({ kind: 'terminal', terminalId, title });
/** The settings window, on one section (Aspetto by default). */
export const openSettings = (tab?: SettingsTab) => openDialog({ kind: 'settings', tab });
export const openAgents = () => openSettings('agents');
export const openRemote = () => openSettings('remote');
/** Asks to confirm deleting a session for good; back reopens the archive afterwards. */
export const requestDelete = (session: Session, back = false) => openDialog({ kind: 'deleteSession', session, back });
/** Contesto of a project or a session's folder. */
export const openContext = (dir: string, title: string) => openDialog({ kind: 'context', dir, title });
export const openArchived = () => openDialog({ kind: 'archived' });
/** Side questions about a running session; a question given ("/btw …") is asked at once. */
export const openSideQuestion = (provider: Provider, sessionId: string, question?: string) => openDialog({ kind: 'sideQuestion', provider, sessionId, question });
/** The agents whose CLI answers side questions. */
export const hasSideQuestions = (p: Provider) => p === 'claude' || p === 'codex';
/** A picture large; with list (the pictures of one message) and index the arrows move between them. */
export const openImage = (src: string, alt: string, list?: { src: string; alt: string }[], index?: number) => openDialog({ kind: 'image', src, alt, list, index });

/**
 * Claude uses Code Mode only in a session that started with it: turning it on
 * for a running one restarts it, the old session writing a handoff for a new
 * one in Code Mode. False when the session is not open in a tab.
 */
export function openCodeModeRestart(sessionId: string): boolean {
  const tab = tabs().find((x) => x.session.id === sessionId && x.session.provider === 'claude');
  if (!tab) return false;
  openDialog({ kind: 'switch', tabKey: tab.key, to: 'claude', choice: modelChoice('claude'), codeMode: true });
  return true;
}
