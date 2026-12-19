import { lang, LANGS, setLang, t } from '@/i18n';
import { refreshCatalog } from '@/catalog';
import { ago, folderName } from '@/format';
import { fuzzy } from '@/fuzzy';
import type { IconName } from '@/icons';
import { canClear, canSwitch, openDialog, openAgents, openArchived, openRemote, openSettings, requestClear, requestSwitch } from '@/dialogs';
import { archiveSession, liveSession, pinSession, requestRename } from '@/sessionActions';
import { controls, goHome, logout, openPalette, session, setHelp, startNew, toggleSidebar, toggleView, view } from '@/store';
import { activeKey, closeTab, tabs } from '@/tabs';
import { openWorktrees } from '@/worktreesApi';
import { otherProvider, PROVIDERS, providerLabel, type Project, type Provider, type Session } from '@/types';

export type PaletteItem = {
  id: string;
  section: string;
  label: string;
  detail?: string;
  /** A search snippet with the matched words between U+E000 and U+E001, shown under the label. */
  snippet?: string;
  icon: IconName;
  provider?: Provider;
  shortcut?: string;
  run: () => void;
};

const TOGGLE_KEY = 'Ctrl+' + String.fromCharCode(96);

/** The commands that fit what is on screen now. */
export function actionItems(): PaletteItem[] {
  const s = session();
  const act = t('palette.actions');
  const items: PaletteItem[] = [
    { id: 'a:new', section: act, label: t('palette.newEllipsis'), detail: t('palette.newDetail'), icon: 'plus', shortcut: 'Ctrl+N', run: () => openPalette({ mode: 'new' }) },
  ];
  if (s) {
    for (const p of PROVIDERS)
      items.push({ id: 'a:new-' + p, section: act, label: t('palette.newWithIn', { agent: providerLabel[p], folder: folderName(s.cwd) }), icon: 'plus', provider: p, run: () => startNew(s.cwd, p) });
  }
  if (s?.id) {
    const chat = view() === 'chat';
    items.push({ id: 'a:view', section: act, label: chat ? t('palette.openTerminal') : t('common.backToChat'), icon: chat ? 'terminal' : 'chat', shortcut: TOGGLE_KEY, run: toggleView });
  }
  const ctl = controls();
  if (ctl?.working) items.push({ id: 'a:stop', section: act, label: t('common.stopTurn'), icon: 'stop', shortcut: 'Esc', run: ctl.stop });
  const key = activeKey();
  if (s && canClear(key))
    items.push({ id: 'a:clear', section: act, label: t('common.clearContext'), detail: t('palette.clearDetail'), icon: 'eraser', shortcut: '/clear', run: () => requestClear(key) });
  if (s && canSwitch(key))
    items.push({ id: 'a:switch', section: act, label: t('palette.switchTo', { agent: providerLabel[otherProvider(s.provider)] }), detail: t('palette.switchDetail'), icon: 'swap', run: () => requestSwitch(key) });
  if (s?.id) {
    const sid = s.id;
    items.push({ id: 'a:side', section: act, label: t('palette.sideQuestion'), detail: t('palette.sideQuestionDetail'), icon: 'chat', run: () => openDialog({ kind: 'sideQuestion', provider: s.provider, sessionId: sid }) });
  }
  if (s) items.push({ id: 'a:worktrees', section: act, label: t('wt.palette', { name: folderName(s.cwd) }), detail: t('wt.paletteDetail'), icon: 'branch', run: () => openWorktrees(s.cwd, folderName(s.cwd)) });
  items.push({ id: 'a:queue', section: act, label: t('palette.workQueue'), detail: t('palette.workQueueDetail'), icon: 'list', run: () => openDialog({ kind: 'workQueue' }) });
  if (s?.id) {
    const live = liveSession(s);
    items.push(
      { id: 'a:rename', section: act, label: t('palette.rename'), icon: 'edit', run: () => requestRename(key) },
      { id: 'a:pin', section: act, label: live.pinned ? t('sidebar.fav.paletteRemove') : t('sidebar.fav.paletteAdd'), icon: 'star', run: () => void pinSession(live, !live.pinned) },
      { id: 'a:archive', section: act, label: t('palette.archive'), icon: 'archive', run: () => void archiveSession(live, true) },
    );
  }
  if (key && tabs().length) items.push({ id: 'a:close', section: act, label: t('palette.closeTab'), icon: 'close', shortcut: 'Ctrl+W', run: () => closeTab(key) });
  items.push({ id: 'a:archived', section: act, label: t('archive.title'), detail: t('archive.hint'), icon: 'archive', run: openArchived });
  items.push({ id: 'a:settings', section: act, label: t('settings.title'), detail: t('palette.settingsDetail'), icon: 'settings', shortcut: 'Ctrl+,', run: () => openSettings() });
  items.push({ id: 'a:appearance', section: act, label: t('settings.tab.appearance'), detail: t('palette.appearanceDetail'), icon: 'palette', run: () => openSettings('appearance') });
  items.push({ id: 'a:notifications', section: act, label: t('settings.tab.notifications'), detail: t('palette.notificationsDetail'), icon: 'bell', run: () => openSettings('notifications') });
  items.push({ id: 'a:agents', section: act, label: t('common.agentsAndModels'), detail: t('palette.agentsDetail'), icon: 'bot', run: openAgents });
  items.push({ id: 'a:remote', section: act, label: t('remote.title'), detail: t('palette.remoteDetail'), icon: 'phone', run: openRemote });
  if (s) items.push({ id: 'a:home', section: act, label: t('palette.goHome'), icon: 'home', run: goHome });
  items.push(
    { id: 'a:sidebar', section: act, label: t('common.toggleSidebar'), icon: 'sidebar', shortcut: 'Ctrl+B', run: toggleSidebar },
    { id: 'a:refresh', section: act, label: t('palette.refresh'), icon: 'refresh', run: refreshCatalog },
    { id: 'a:help', section: act, label: t('common.shortcuts'), icon: 'keyboard', shortcut: '?', run: () => setHelp(true) },
    { id: 'a:logout', section: act, label: t('sidebar.logout'), detail: t('palette.logoutDetail'), icon: 'logout', run: () => void logout() },
  );
  for (const l of LANGS)
    if (l.code !== lang()) items.push({ id: 'a:lang-' + l.code, section: act, label: t('palette.language', { name: l.name }), detail: t('palette.languageDetail'), icon: 'globe', run: () => setLang(l.code) });
  return items;
}

export function sessionItems(list: Session[], section: string, select: (s: Session) => void): PaletteItem[] {
  return list.map((s) => ({
    id: 's:' + s.provider + ':' + s.id,
    section,
    label: s.title || s.id.slice(0, 8),
    detail: folderName(s.cwd) + ' · ' + ago(s.lastActivity),
    icon: 'chat',
    provider: s.provider,
    run: () => select(s),
  }));
}

export function projectItems(list: Project[]): PaletteItem[] {
  return list.map((p) => ({ id: 'p:' + p.path, section: t('common.projects'), label: p.name, detail: p.path, icon: 'folder', run: () => openPalette({ mode: 'project', path: p.path }) }));
}

/** Items matching the query, best first; all of them, in order, without one. */
export function rank(items: PaletteItem[], query: string): PaletteItem[] {
  const q = query.trim();
  if (!q) return items;
  const scored: { item: PaletteItem; score: number }[] = [];
  for (const item of items) {
    const byLabel = fuzzy(q, item.label);
    const score = byLabel !== null ? byLabel + 50 : fuzzy(q, item.label + ' ' + (item.detail ?? ''));
    if (score !== null) scored.push({ item, score });
  }
  return scored
    .sort((a, b) => b.score - a.score)
    .slice(0, 60)
    .map((s) => s.item);
}
