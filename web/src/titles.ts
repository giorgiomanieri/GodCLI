import { sessionsOf } from '@/catalog';
import { folderName } from '@/format';
import { t } from '@/i18n';
import type { Session } from '@/types';

/** The title to show for a session: its own, the catalog's, or a short id; "New · folder" for a new one. */
export function sessionTitle(s: Session): string {
  if (s.title) return s.title;
  if (!s.id) return t('titles.new', { folder: folderName(s.cwd) });
  const known = sessionsOf(s.cwd).find((x) => x.id === s.id && x.provider === s.provider);
  return known?.title || t('titles.session', { id: s.id.slice(0, 8) });
}
