import { openDialog } from '@/dialogs';
import { t } from '@/i18n';
import type { PaletteItem } from '@/paletteItems';

/** The palette's item of the browser block: opens the Browser panel. */
export function browserItems(): PaletteItem[] {
  return [
    { id: 'browser:panel', section: t('palette.actions'), label: t('browser.palette'), detail: t('browser.paletteDetail'), icon: 'globe', run: () => openDialog({ kind: 'browser' }) },
  ];
}
