import { t } from '@/i18n';
import type { PaletteItem } from '@/paletteItems';
import { activeTab } from '@/tabs';
import { setPane } from '@/workspaceState';
import { openSettings } from '@/dialogs';

/** The palette's item of the Utilizzo block: the usage view of the shown tab, or Impostazioni › Utilizzo. */
export function usageItems(): PaletteItem[] {
  const key = activeTab()?.key;
  return [
    {
      id: 'usage:open',
      section: t('palette.actions'),
      label: t('usage.palette'),
      detail: t('usage.paletteDetail'),
      icon: 'gauge',
      shortcut: key ? 'Alt+3' : undefined,
      run: () => (key ? setPane(key, 'usage') : openSettings('usage')),
    },
  ];
}
