import { createSignal } from 'solid-js';

import { api } from '@/api';
import { errorText } from '@/format';

/** The settings kept on the server for the user (docs/SETTINGS.md): they follow every device. */
export type Theme = 'system' | 'light' | 'dark';
export type PaletteName = 'violet' | 'ivory' | 'graphite' | 'sage' | 'night';
export type UiFont = 'system' | 'inter' | 'plex-sans' | 'source-serif';
export type MonoFont = 'cascadia' | 'jetbrains' | 'plex-mono' | 'consolas';
export type ChatWidth = 'narrow' | 'normal' | 'wide';

export type Appearance = {
  theme: Theme;
  palette: PaletteName;
  /** "" for the palette's accent, else "#rrggbb". */
  accent: string;
  uiFont: UiFont;
  monoFont: MonoFont;
  /** 13..18 px, the base size of the chat and the interface. */
  textSize: number;
  chatWidth: ChatWidth;
  showUsage: boolean;
};
export type Notifications = { desktop: boolean; phone: boolean; permission: boolean; attention: boolean; turnDone: boolean; sound: boolean };
export type DesktopPrefs = { closeToTray: boolean; startWithWindows: boolean };
export type Settings = { appearance: Appearance; notifications: Notifications; desktop: DesktopPrefs };
/** Only the keys to change; nested objects are merged. */
export type SettingsPatch = { [K in keyof Settings]?: Partial<Settings[K]> };

export const THEMES: readonly Theme[] = ['system', 'light', 'dark'];
export const PALETTES: readonly PaletteName[] = ['violet', 'ivory', 'graphite', 'sage', 'night'];
export const UI_FONTS: readonly UiFont[] = ['system', 'inter', 'plex-sans', 'source-serif'];
export const MONO_FONTS: readonly MonoFont[] = ['cascadia', 'jetbrains', 'plex-mono', 'consolas'];
export const CHAT_WIDTHS: readonly ChatWidth[] = ['narrow', 'normal', 'wide'];
export const TEXT_MIN = 13;
export const TEXT_MAX = 18;

export const DEFAULTS: Settings = {
  appearance: { theme: 'system', palette: 'violet', accent: '', uiFont: 'system', monoFont: 'cascadia', textSize: 14, chatWidth: 'normal', showUsage: true },
  notifications: { desktop: true, phone: true, permission: true, attention: true, turnDone: true, sound: true },
  desktop: { closeToTray: true, startWithWindows: false },
};

/** The font stacks; "system" and "cascadia" keep the ones in styles.css. Each falls back when the font is not installed. */
const UI_STACK: Record<UiFont, string> = {
  system: '',
  inter: "'Inter Variable', Inter, 'Segoe UI Variable Text', 'Segoe UI', system-ui, sans-serif",
  'plex-sans': "'IBM Plex Sans', 'Segoe UI Variable Text', 'Segoe UI', system-ui, sans-serif",
  'source-serif': "'Source Serif 4', 'Source Serif Pro', Georgia, 'Times New Roman', serif",
};
const MONO_STACK: Record<MonoFont, string> = {
  cascadia: '',
  jetbrains: "'JetBrains Mono', 'Cascadia Mono', Consolas, monospace",
  'plex-mono': "'IBM Plex Mono', 'Cascadia Mono', Consolas, monospace",
  consolas: "Consolas, 'Cascadia Mono', monospace",
};

const HEX = /^#[0-9a-f]{6}$/i;
const isRecord = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);
const oneOf = <T extends string>(list: readonly T[], v: unknown, fallback: T): T => (list.includes(v as T) ? (v as T) : fallback);
const bool = (v: unknown, fallback: boolean) => (typeof v === 'boolean' ? v : fallback);

function readAppearance(raw: unknown): Appearance {
  const r = isRecord(raw) ? raw : {};
  const d = DEFAULTS.appearance;
  const size = typeof r.textSize === 'number' && Number.isFinite(r.textSize) ? Math.round(r.textSize) : d.textSize;
  return {
    theme: oneOf(THEMES, r.theme, d.theme),
    palette: oneOf(PALETTES, r.palette, d.palette),
    accent: typeof r.accent === 'string' && HEX.test(r.accent) ? r.accent.toLowerCase() : '',
    uiFont: oneOf(UI_FONTS, r.uiFont, d.uiFont),
    monoFont: oneOf(MONO_FONTS, r.monoFont, d.monoFont),
    textSize: size >= TEXT_MIN && size <= TEXT_MAX ? size : d.textSize,
    chatWidth: oneOf(CHAT_WIDTHS, r.chatWidth, d.chatWidth),
    showUsage: bool(r.showUsage, d.showUsage),
  };
}

function readFlags<T extends Record<string, boolean>>(raw: unknown, defaults: T): T {
  const r = isRecord(raw) ? raw : {};
  const out = { ...defaults };
  for (const k of Object.keys(defaults) as (keyof T)[]) out[k] = bool(r[k as string], defaults[k]) as T[keyof T];
  return out;
}

/** A settings object as the server or the storage gave it, with every wrong or missing value at its default. */
export function readSettings(raw: unknown): Settings {
  const r = isRecord(raw) ? raw : {};
  return { appearance: readAppearance(r.appearance), notifications: readFlags(r.notifications, DEFAULTS.notifications), desktop: readFlags(r.desktop, DEFAULTS.desktop) };
}

const mergeSettings = (s: Settings, p: SettingsPatch): Settings => ({
  appearance: { ...s.appearance, ...p.appearance },
  notifications: { ...s.notifications, ...p.notifications },
  desktop: { ...s.desktop, ...p.desktop },
});
const mergePatch = (a: SettingsPatch, b: SettingsPatch): SettingsPatch => {
  const out: SettingsPatch = { ...a };
  for (const k of Object.keys(b) as (keyof Settings)[]) out[k] = { ...a[k], ...b[k] } as never;
  return out;
};
const isEmpty = (p: SettingsPatch) => !Object.values(p).some((v) => v && Object.keys(v).length);

/** The copy public/boot.js reads to paint the right theme before the interface loads. */
const STORE_KEY = 'godcli.appearance';

function stored(): Settings {
  try {
    return { ...DEFAULTS, appearance: readAppearance(JSON.parse(localStorage.getItem(STORE_KEY) ?? 'null')) };
  } catch {
    return DEFAULTS;
  }
}

/** Dark or light text on a colour, whichever reads better. */
function textOn(hex: string): string {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.4 ? '#111111' : '#ffffff';
}

function persist(a: Appearance) {
  try {
    localStorage.setItem(STORE_KEY, JSON.stringify({ ...a, accentText: a.accent ? textOn(a.accent) : '' }));
  } catch {
    // storage blocked: the theme is applied after the interface loads instead
  }
}

const darkQuery = window.matchMedia('(prefers-color-scheme: dark)');

/** Light or dark, as shown now. */
export const schemeOf = (theme: Theme): 'light' | 'dark' => (theme === 'system' ? (darkQuery.matches ? 'dark' : 'light') : theme);

/** Paints the appearance at once: data attributes and CSS variables on <html>. */
export function applyAppearance(a: Appearance) {
  const root = document.documentElement;
  const style = root.style;
  root.dataset.scheme = schemeOf(a.theme);
  root.dataset.palette = a.palette;
  root.dataset.chatWidth = a.chatWidth;
  // The base size (--fs, 0.875rem) becomes textSize px; everything sized in rem follows.
  style.fontSize = (a.textSize / 14) * 100 + '%';
  const set = (name: string, value: string) => (value ? style.setProperty(name, value) : style.removeProperty(name));
  set('--font', UI_STACK[a.uiFont]);
  set('--font-display', UI_STACK[a.uiFont]);
  set('--mono', MONO_STACK[a.monoFont]);
  if (a.accent) {
    root.dataset.accent = 'custom';
    style.setProperty('--accent-custom', a.accent);
    style.setProperty('--accent-custom-text', textOn(a.accent));
  } else {
    delete root.dataset.accent;
    style.removeProperty('--accent-custom');
    style.removeProperty('--accent-custom-text');
  }
  const meta = document.querySelector('meta[name="theme-color"]');
  const bg = getComputedStyle(root).getPropertyValue('--surface').trim();
  if (meta && bg) meta.setAttribute('content', bg);
}

const [settings, setSettings] = createSignal<Settings>(stored());
const [settingsLoaded, setSettingsLoaded] = createSignal(false);
const [settingsError, setSettingsError] = createSignal('');

/** The settings (a signal), the stored appearance until the server answers. */
export { settings, settingsLoaded, settingsError };
export const appearance = () => settings().appearance;

applyAppearance(settings().appearance);
darkQuery.addEventListener('change', () => applyAppearance(settings().appearance));

function adopt(next: Settings) {
  applyAppearance(next.appearance);
  setSettings(next);
  persist(next.appearance);
}

let pending: SettingsPatch = {};
let timer: ReturnType<typeof setTimeout> | undefined;

async function flush() {
  clearTimeout(timer);
  const body = pending;
  pending = {};
  if (isEmpty(body)) return;
  try {
    const saved = readSettings(await api<unknown>('/settings', { method: 'PUT', json: body }));
    setSettingsError('');
    adopt(mergeSettings(saved, pending));
  } catch (e) {
    // Kept for the next change; the choice stays applied on this device.
    pending = mergePatch(body, pending);
    setSettingsError(errorText(e));
  }
}

/** Changes some settings: applied at once, saved on the server shortly after (several changes go together). */
export function updateSettings(patch: SettingsPatch) {
  adopt(mergeSettings(settings(), patch));
  pending = mergePatch(pending, patch);
  clearTimeout(timer);
  timer = setTimeout(() => void flush(), 400);
}

window.addEventListener('pagehide', () => void flush());

/** Reads the settings from the server (after signing in, and when the settings window opens). */
export async function loadSettings() {
  try {
    const saved = readSettings(await api<unknown>('/settings'));
    adopt(mergeSettings(saved, pending));
    setSettingsLoaded(true);
    setSettingsError('');
  } catch (e) {
    setSettingsError(errorText(e));
  }
}

/** What GET /api/desktop says; available is false in a browser elsewhere, on the phone, or off Windows. */
export type DesktopInfo = { available: boolean; version: string; installed: boolean; installDir: string; startWithWindows: boolean };

const [desktopInfo, setDesktopInfo] = createSignal<DesktopInfo>();
export { desktopInfo };

export async function loadDesktop() {
  try {
    const d = await api<Partial<DesktopInfo>>('/desktop');
    setDesktopInfo({
      available: d.available === true,
      version: typeof d.version === 'string' ? d.version : '',
      installed: d.installed === true,
      installDir: typeof d.installDir === 'string' ? d.installDir : '',
      startWithWindows: d.startWithWindows === true,
    });
  } catch {
    // Refused through the tunnel, or an older server: no desktop here.
    setDesktopInfo({ available: false, version: '', installed: false, installDir: '', startWithWindows: false });
  }
}
