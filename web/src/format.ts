import { formatNumber, relativeTime, t } from '@/i18n';

/** How long ago an ISO time was, short and in the current language: "now", "5 min", "3 h", "yesterday". */
export const ago = (iso: string): string => relativeTime(iso);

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

/** What went wrong, for the person: the errors a computer without the agents gives are said in their language. */
export function errorText(e: unknown): string {
  if (!(e instanceof Error)) return t('common.error');
  const m = e.message;
  if (/installing it needs Node\.js/i.test(m)) return t('errors.needsNode');
  if (/^claude(?: code)? is not installed/i.test(m)) return t('errors.claudeMissing');
  if (/^codex is not installed/i.test(m)) return t('errors.codexMissing');
  return m;
}

export const isRecord = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);

export function stringify(value: unknown): string {
  if (value === undefined || value === null) return '';
  if (typeof value === 'string') return value;
  return JSON.stringify(value, null, 2);
}

/** A token count, short: 340, 1.2k, 124k (digits follow the current language). */
export function tokens(n: number): string {
  if (n < 1000) return formatNumber(n);
  const k = n / 1000;
  return formatNumber(k, { maximumFractionDigits: k < 10 ? 1 : 0 }) + 'k';
}
