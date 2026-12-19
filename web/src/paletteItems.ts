import { refreshCatalog } from '@/catalog';
import { ago, folderName } from '@/format';
import { fuzzy } from '@/fuzzy';
import type { IconName } from '@/icons';
import { canClear, canSwitch, openAgents, requestClear, requestSwitch } from '@/dialogs';
import { controls, goHome, logout, openPalette, session, setHelp, startNew, toggleSidebar, toggleView, view } from '@/store';
import { activeKey, closeTab, tabs } from '@/tabs';
import { otherProvider, PROVIDERS, providerLabel, type Project, type Provider, type Session } from '@/types';

export type PaletteItem = {
  id: string;
  section: string;
  label: string;
  detail?: string;
  icon: IconName;
  provider?: Provider;
  shortcut?: string;
  run: () => void;
};

const TOGGLE_KEY = 'Ctrl+' + String.fromCharCode(96);

/** The commands that fit what is on screen now. */
export function actionItems(): PaletteItem[] {
  const s = session();
  const items: PaletteItem[] = [
    { id: 'a:new', section: 'Azioni', label: 'Nuova sessione…', detail: 'scegli cartella e agente', icon: 'plus', shortcut: 'Ctrl+N', run: () => openPalette({ mode: 'new' }) },
  ];
  if (s) {
    for (const p of PROVIDERS)
      items.push({ id: 'a:new-' + p, section: 'Azioni', label: 'Nuova sessione ' + providerLabel[p] + ' in ' + folderName(s.cwd), icon: 'plus', provider: p, run: () => startNew(s.cwd, p) });
  }
  if (s?.id) {
    const chat = view() === 'chat';
    items.push({ id: 'a:view', section: 'Azioni', label: chat ? 'Apri il terminale della sessione' : 'Torna alla chat', icon: chat ? 'terminal' : 'chat', shortcut: TOGGLE_KEY, run: toggleView });
  }
  const ctl = controls();
  if (ctl?.working) items.push({ id: 'a:stop', section: 'Azioni', label: 'Interrompi il turno in corso', icon: 'stop', shortcut: 'Esc', run: ctl.stop });
  const key = activeKey();
  if (s && canClear(key))
    items.push({ id: 'a:clear', section: 'Azioni', label: 'Azzera contesto', detail: 'Claude riparte da zero, nello stesso terminale', icon: 'eraser', shortcut: '/clear', run: () => requestClear(key) });
  if (s && canSwitch(key))
    items.push({ id: 'a:switch', section: 'Azioni', label: 'Passa a ' + providerLabel[otherProvider(s.provider)] + '…', detail: 'continua il lavoro con l’altro agente', icon: 'swap', run: () => requestSwitch(key) });
  if (key && tabs().length) items.push({ id: 'a:close', section: 'Azioni', label: 'Chiudi scheda', icon: 'close', shortcut: 'Ctrl+W', run: () => closeTab(key) });
  items.push({ id: 'a:agents', section: 'Azioni', label: 'Agenti e modelli', detail: 'versioni, aggiornamenti, modelli', icon: 'settings', run: openAgents });
  if (s) items.push({ id: 'a:home', section: 'Azioni', label: 'Vai alla schermata iniziale', icon: 'home', run: goHome });
  items.push(
    { id: 'a:sidebar', section: 'Azioni', label: 'Mostra o nascondi progetti e sessioni', icon: 'sidebar', shortcut: 'Ctrl+B', run: toggleSidebar },
    { id: 'a:refresh', section: 'Azioni', label: 'Aggiorna progetti e sessioni', icon: 'refresh', run: refreshCatalog },
    { id: 'a:help', section: 'Azioni', label: 'Scorciatoie da tastiera', icon: 'keyboard', shortcut: '?', run: () => setHelp(true) },
    { id: 'a:logout', section: 'Azioni', label: 'Esci', detail: 'chiude l’accesso a GodCLI', icon: 'logout', run: () => void logout() },
  );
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
  return list.map((p) => ({ id: 'p:' + p.path, section: 'Progetti', label: p.name, detail: p.path, icon: 'folder', run: () => openPalette({ mode: 'project', path: p.path }) }));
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
