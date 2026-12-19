import { openDialog } from '@/dialogs';
import { t } from '@/i18n';
import type { PaletteItem } from '@/paletteItems';
import { activeTab } from '@/tabs';
import { paneOf, setPane } from '@/workspaceState';

/** Opens a project's tasks in a dialog (e.g. from a project of the sidebar, with no session open). */
export const openTasks = (root: string) => openDialog({ kind: 'taskmaster', root });

/** The palette's item of the TaskMaster block: the tasks view of the shown tab (Alt+3). */
export function taskmasterItems(): PaletteItem[] {
  const tab = activeTab();
  if (!tab?.session.cwd || paneOf(tab.key) === 'tasks') return [];
  const key = tab.key;
  return [{ id: 'tm:tasks', section: t('ws.palette.section'), label: t('taskmaster.palette.show'), detail: t('taskmaster.palette.detail'), icon: 'check', shortcut: 'Alt+3', run: () => setPane(key, 'tasks') }];
}
