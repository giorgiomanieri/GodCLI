import { createSignal } from 'solid-js';

import { de } from './de';
import { en } from './en';
import { es } from './es';
import { fr } from './fr';
import { it, type Dict, type Key } from './it';

export type { Key };
export type Lang = 'it' | 'en' | 'fr' | 'es' | 'de';

/** The languages offered, each named in its own language. */
export const LANGS: { code: Lang; name: string }[] = [
  { code: 'it', name: 'Italiano' },
  { code: 'en', name: 'English' },
  { code: 'fr', name: 'Français' },
  { code: 'es', name: 'Español' },
  { code: 'de', name: 'Deutsch' },
];

const dictionaries: Record<Lang, Dict> = { it, en, fr, es, de };
const STORE_KEY = 'godcli.lang';

const isLang = (v: unknown): v is Lang => typeof v === 'string' && v in dictionaries;

/** The saved choice, else the browser's language when offered, else English. */
function initialLang(): Lang {
  try {
    const saved = localStorage.getItem(STORE_KEY);
    if (isLang(saved)) return saved;
  } catch {
    // storage blocked: the browser's language decides
  }
  const wanted = (navigator.languages?.[0] ?? navigator.language ?? '').slice(0, 2).toLowerCase();
  return isLang(wanted) ? wanted : 'en';
}

const [lang, setLangSignal] = createSignal<Lang>(initialLang());
document.documentElement.lang = lang();

/** The current language (a signal: anything that reads it follows a change). */
export { lang };

export function setLang(next: Lang) {
  setLangSignal(next);
  document.documentElement.lang = next;
  try {
    localStorage.setItem(STORE_KEY, next);
  } catch {
    // storage full or blocked: the choice only lasts for this page
  }
}

export type Params = Record<string, string | number>;

/**
 * The text for a key in the current language, with {name} replaced from params.
 * A text with two forms ("one|other") picks by params.count, following the
 * language's plural rules.
 */
export function t(key: Key, params?: Params): string {
  const current = lang();
  let text: string = dictionaries[current][key] ?? it[key];
  if (text.includes('|')) {
    const forms = text.split('|');
    const one = new Intl.PluralRules(current).select(Number(params?.count ?? 0)) === 'one';
    text = one ? forms[0] : forms[1] ?? forms[0];
  }
  if (!params) return text;
  return text.replace(/\{(\w+)\}/g, (whole, name: string) => (name in params ? String(params[name]) : whole));
}

/** A number written the way the current language does (separators, grouping). */
export const formatNumber = (n: number, options?: Intl.NumberFormatOptions): string => new Intl.NumberFormat(lang(), options).format(n);

/** A date or time (ISO text or Date) in the current language; the default is a short date with the time. */
export function formatDate(value: string | number | Date, options: Intl.DateTimeFormatOptions = { dateStyle: 'medium', timeStyle: 'short' }): string {
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.getTime()) ? '' : new Intl.DateTimeFormat(lang(), options).format(date);
}

const unit = (n: number, name: 'minute' | 'hour' | 'day') => new Intl.NumberFormat(lang(), { style: 'unit', unit: name, unitDisplay: 'short' }).format(n);

/** How long ago an ISO time was, short: "now", "5 min", "3 h", "yesterday", "4 d" (in the current language). */
export function relativeTime(iso: string, now = Date.now()): string {
  const ms = now - Date.parse(iso);
  if (!Number.isFinite(ms)) return '';
  const rtf = new Intl.RelativeTimeFormat(lang(), { numeric: 'auto' });
  const minutes = Math.floor(ms / 60000);
  if (minutes < 1) return rtf.format(0, 'second');
  if (minutes < 60) return unit(minutes, 'minute');
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return unit(hours, 'hour');
  const days = Math.floor(hours / 24);
  return days === 1 ? rtf.format(-1, 'day') : unit(days, 'day');
}
