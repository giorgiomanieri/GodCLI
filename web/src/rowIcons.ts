import { createSignal } from 'solid-js';

import { api } from '@/api';

/** The catalog of icons a sidebar row can take, by group (emoji: they show the same everywhere). */
export const ICON_GROUPS: { id: string; icons: string[] }[] = [
  { id: 'work', icons: ['💻', '🖥️', '⌨️', '🧪', '🔬', '🛠️', '🔧', '⚙️', '🧩', '📦', '🚀', '🐛', '🔒', '🔑', '📡', '🗄️'] },
  { id: 'docs', icons: ['📁', '📂', '🗂️', '📄', '📝', '📚', '📊', '📈', '🗒️', '📌', '📎', '🔖', '🧾', '📐', '🗺️', '✉️'] },
  { id: 'roles', icons: ['🎬', '🎭', '🎨', '🎵', '🔊', '👁️', '🧠', '🤖', '👥', '🧑‍💻', '🕵️', '🧭', '🎯', '🏗️', '🧱', '🎮'] },
  { id: 'nature', icons: ['🌍', '🌦️', '☀️', '🌙', '⭐', '🔥', '💧', '❄️', '🌋', '🌱', '🌳', '🍃', '⛰️', '🌊', '⚡', '🌈'] },
  { id: 'marks', icons: ['🔴', '🟠', '🟡', '🟢', '🔵', '🟣', '⚫', '⚪', '✅', '❗', '❓', '💡', '🏷️', '💎', '❤️', '🏁'] },
];

const [icons, setIcons] = createSignal<Record<string, string>>({});
let loaded = false;

/** Reads the chosen icons once (the sidebar calls it when it opens). */
export async function loadRowIcons() {
  if (loaded) return;
  loaded = true;
  try {
    setIcons((await api<Record<string, string>>('/sidebar/icons')) ?? {});
  } catch {
    loaded = false;
  }
}

/** Reads them again: a session that goes on under a new id (after /clear) was given its icon there. */
export function reloadRowIcons() {
  loaded = false;
  return loadRowIcons();
}

/** The icon chosen for a row ("" when it keeps its own). */
export const rowIcon = (key: string) => icons()[key] ?? '';

/** Chooses a row's icon; "" gives it back its own. */
export async function setRowIcon(key: string, icon: string) {
  const before = icons();
  const next = { ...before };
  if (icon) next[key] = icon;
  else delete next[key];
  setIcons(next);
  try {
    await api('/sidebar/icons', { method: 'PUT', json: { key, icon } });
  } catch (e) {
    setIcons(before);
    throw e;
  }
}

/** Row keys. */
export const projectIconKey = (path: string) => 'project:' + path.toLowerCase();
export const sessionIconKey = (provider: string, id: string) => 'session:' + provider + ':' + id;
export const worktreeIconKey = (path: string) => 'worktree:' + path.toLowerCase();

/** The row whose icon is being chosen. */
const [picking, setPicking] = createSignal<{ key: string; name: string }>();
export { picking };
export const pickRowIcon = (key: string, name: string) => setPicking({ key, name });
export const closeRowIconPicker = () => setPicking(undefined);
