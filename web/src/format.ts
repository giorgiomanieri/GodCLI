/** How long ago an ISO time was, in short Italian: "ora", "5 min", "3 h", "ieri", "4 g". */
export function ago(iso: string): string {
  const ms = Date.now() - Date.parse(iso);
  if (!Number.isFinite(ms)) return '';
  const m = Math.floor(ms / 60000);
  if (m < 1) return 'ora';
  if (m < 60) return m + ' min';
  const h = Math.floor(m / 60);
  if (h < 24) return h + ' h';
  const d = Math.floor(h / 24);
  return d === 1 ? 'ieri' : d + ' g';
}

/** The last segment of a path, Windows or POSIX. */
export function folderName(path: string): string {
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] ?? path;
}

const normalize = (p: string) => p.replace(/\\/g, '/').replace(/\/+$/, '');

/** A path relative to cwd when inside it, else its last two segments. */
export function shortPath(path: string, cwd: string): string {
  const p = normalize(path);
  const base = normalize(cwd);
  if (base && p.toLowerCase().startsWith(base.toLowerCase() + '/')) return p.slice(base.length + 1);
  const parts = p.split('/').filter(Boolean);
  return parts.length > 2 ? '…/' + parts.slice(-2).join('/') : p;
}

/** The first line of a text, cut to n characters. */
export function clip(text: string, n: number): string {
  const trimmed = text.trim();
  const line = trimmed.split('\n')[0];
  if (line.length > n) return line.slice(0, n - 1) + '…';
  return line === trimmed ? line : line + ' …';
}

/** True for a field where typed keys belong to the text. */
export function isEditable(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return target.isContentEditable || target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT';
}

export const errorText = (e: unknown) => (e instanceof Error ? e.message : 'Errore');

export const isRecord = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);

export function stringify(value: unknown): string {
  if (value === undefined || value === null) return '';
  if (typeof value === 'string') return value;
  return JSON.stringify(value, null, 2);
}
