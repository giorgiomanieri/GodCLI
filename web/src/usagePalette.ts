import { openSettings } from '@/dialogs';
import { t } from '@/i18n';
import type { PaletteItem } from '@/paletteItems';

/** The palette's item of the Utilizzo block: Impostazioni › Utilizzo. */
export function usageItems(): PaletteItem[] {
  return [{ id: 'usage:open', section: t('palette.actions'), label: t('usage.palette'), detail: t('usage.paletteDetail'), icon: 'gauge', run: () => openSettings('usage') }];
}
