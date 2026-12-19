import { t } from '@/i18n';
import type { PaletteItem } from '@/paletteItems';
import { activeTab } from '@/tabs';
import { baseName, parentOf } from '@/workspaceApi';
import { cachedFiles, paneOf, projectFiles, sendRequest, setPane } from '@/workspaceState';

/** At most this many files are offered without a query (the palette lists every item then). */
const MAX_FILES = 3000;

/**
 * The palette's items of the workspace block, for the shown tab: Chat | File | Git,
 * open a file, search, and the git actions. Files come from a cache filled the
 * first time (the next opening of the palette lists them).
 */
export function workspaceItems(): PaletteItem[] {
  const tab = activeTab();
  const root = tab?.session.cwd;
  if (!tab || !root) return [];
  const key = tab.key;
  const sec = t('ws.palette.section');
  const pane = paneOf(key);
  const items: PaletteItem[] = [];
  if (pane !== 'chat') items.push({ id: 'ws:chat', section: sec, label: t('ws.palette.showChat'), icon: 'chat', shortcut: 'Alt+1', run: () => setPane(key, 'chat') });
  if (pane !== 'files') items.push({ id: 'ws:files', section: sec, label: t('ws.palette.showFiles'), icon: 'folder', shortcut: 'Alt+2', run: () => setPane(key, 'files') });
  items.push(
    { id: 'ws:quick', section: sec, label: t('ws.quickOpen'), detail: t('ws.palette.quickDetail'), icon: 'search', shortcut: 'Ctrl+P', run: () => sendRequest(key, { kind: 'quickOpen' }) },
    { id: 'ws:search', section: sec, label: t('ws.palette.search'), icon: 'search', shortcut: 'Ctrl+Shift+F', run: () => sendRequest(key, { kind: 'search' }) },
  );
  const files = cachedFiles(root);
  if (!files) void projectFiles(root).catch(() => undefined);
  const fsec = t('ws.palette.files');
  for (const p of (files ?? []).slice(0, MAX_FILES))
    items.push({ id: 'wf:' + p, section: fsec, label: baseName(p), detail: parentOf(p), icon: 'file', run: () => sendRequest(key, { kind: 'open', path: p }) });
  return items;
}
