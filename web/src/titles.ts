import { sessionsOf } from '@/catalog';
import { folderName } from '@/format';
import type { Session } from '@/types';

/** The title to show for a session: its own, the catalog's, or a short id; "Nuova · cartella" for a new one. */
export function sessionTitle(s: Session): string {
  if (s.title) return s.title;
  if (!s.id) return 'Nuova · ' + folderName(s.cwd);
  const known = sessionsOf(s.cwd).find((x) => x.id === s.id && x.provider === s.provider);
  return known?.title || 'Sessione ' + s.id.slice(0, 8);
}
