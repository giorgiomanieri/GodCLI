import { api } from '@/api';
import type { Provider } from '@/types';

/** One entry of the "/" menu (internal/composer). */
export type SlashCommand = {
  /** What goes in the message box: "/compact", "/plugin:name", "$skill". */
  name: string;
  description?: string;
  kind: 'builtin' | 'project' | 'user' | 'skill' | 'plugin' | 'prompt';
  plugin?: string;
  /** It takes text after its name: picking it fills the box instead of sending. */
  args?: boolean;
};

export type PermissionMode = 'default' | 'auto' | 'acceptEdits' | 'plan' | 'bypassPermissions';

/** A session's permission mode, or with no session the one new sessions start with. */
export type ModeState = {
  modes: PermissionMode[];
  mode: PermissionMode;
  /** Its CLI runs, in runningMode (the mode changes at its next start). */
  running: boolean;
  runningMode?: PermissionMode;
  /** The CLI closes at the end of its turn to take the new mode. */
  restarting?: boolean;
};

const enc = encodeURIComponent;
const query = (params: Record<string, string | undefined>) => {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v) q.set(k, v);
  const s = q.toString();
  return s ? '?' + s : '';
};

export const composerApi = {
  commands: (provider: Provider, sessionId?: string, cwd?: string) =>
    api<{ commands: SlashCommand[] }>(`/composer/${enc(provider)}/commands` + query({ sessionId, cwd })),
  mode: (provider: Provider, sessionId?: string) => api<ModeState>(`/composer/${enc(provider)}/mode` + query({ sessionId })),
  setMode: (provider: Provider, sessionId: string | undefined, mode: PermissionMode) =>
    api<ModeState>(`/composer/${enc(provider)}/mode` + query({ sessionId }), { method: 'PUT', json: { mode } }),
};

/* ---------- Prompt history ---------- */

/**
 * What was sent in each chat, for the arrow keys in the message box (newest
 * last). Kept per chat — the composer's session key — in this browser only,
 * as CodeCLI does: what is retyped on one device is rarely what was typed on
 * another, and the transcript travels anyway.
 */
const HISTORY_KEY = 'godcli-input-history';
const MAX_ENTRIES = 100;
/** Chats beyond this are dropped oldest-written first. */
const MAX_SCOPES = 100;

type HistoryStore = Record<string, string[]>;

function readStore(): HistoryStore {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(HISTORY_KEY) ?? '{}');
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: HistoryStore = {};
    for (const [scope, list] of Object.entries(parsed)) {
      if (Array.isArray(list)) out[scope] = list.filter((x): x is string => typeof x === 'string');
    }
    return out;
  } catch {
    return {};
  }
}

function writeStore(store: HistoryStore) {
  try {
    localStorage.setItem(HISTORY_KEY, JSON.stringify(store));
  } catch {
    // Full or blocked storage: the history is a convenience.
  }
}

export function readHistory(scope: string): string[] {
  return readStore()[scope] ?? [];
}

export function recordHistory(scope: string, text: string) {
  if (!text.trim()) return;
  const store = readStore();
  const list = store[scope] ?? [];
  if (list[list.length - 1] === text) return;
  // Written again at the end of the key order: the eviction below keeps the recent chats.
  delete store[scope];
  store[scope] = [...list, text].slice(-MAX_ENTRIES);
  const scopes = Object.keys(store);
  for (const stale of scopes.slice(0, Math.max(0, scopes.length - MAX_SCOPES))) delete store[stale];
  writeStore(store);
}

/** A new chat got its session id: its history follows it. */
export function moveHistory(from: string, to: string) {
  const store = readStore();
  const list = store[from];
  if (!list) return;
  delete store[from];
  store[to] = [...(store[to] ?? []), ...list].slice(-MAX_ENTRIES);
  writeStore(store);
}

/* ---------- How often each command is picked ---------- */

const USAGE_KEY = 'godcli-command-usage';

export function commandUsage(provider: Provider): Record<string, number> {
  try {
    const all = JSON.parse(localStorage.getItem(USAGE_KEY) ?? '{}') as Record<string, Record<string, number>>;
    const mine = all?.[provider];
    return mine && typeof mine === 'object' ? mine : {};
  } catch {
    return {};
  }
}

export function countCommand(provider: Provider, name: string) {
  try {
    const all = JSON.parse(localStorage.getItem(USAGE_KEY) ?? '{}') as Record<string, Record<string, number>>;
    const mine = { ...(all?.[provider] ?? {}) };
    mine[name] = (mine[name] ?? 0) + 1;
    localStorage.setItem(USAGE_KEY, JSON.stringify({ ...all, [provider]: mine }));
  } catch {
    // Not counted: the menu just keeps its order.
  }
}

/* ---------- Matching ---------- */

/**
 * The commands matching what follows "/": by name prefix first, then inside
 * the name, then in the description (CodeCLI's order). A query with ":" (a
 * plugin's or Codex's namespace) takes prefixes only.
 */
export function filterCommands(list: SlashCommand[], q: string): SlashCommand[] {
  const query = q.toLowerCase();
  if (!query) return list;
  const bare = (c: SlashCommand) => c.name.slice(1).toLowerCase();
  const prefix = list.filter((c) => bare(c).startsWith(query));
  if (prefix.length || query.includes(':')) return prefix;
  const inside = list.filter((c) => bare(c).includes(query));
  if (inside.length) return inside;
  return list.filter((c) => (c.description ?? '').toLowerCase().includes(query));
}

/** What the caret is completing: a command after "/" or "$", a file after "@". */
export type Trigger = { kind: 'command' | 'file'; start: number; query: string };

/**
 * Looks at the text before the caret. A "/" (or Codex's "$") opens commands
 * at the start of the box or after a space; "@" opens files the same way. Not
 * inside a ``` block.
 */
export function findTrigger(text: string, caret: number, provider: Provider): Trigger | null {
  const before = text.slice(0, caret);
  if ((before.match(/```/g)?.length ?? 0) % 2 === 1) return null;
  const cmd = (provider === 'codex' ? /(?:^|\s)([/$][^\s/$@]*)$/ : /(?:^|\s)(\/[^\s/@]*)$/).exec(before);
  if (cmd) return { kind: 'command', start: before.length - cmd[1].length, query: cmd[1].slice(1) };
  const file = /(?:^|\s)@([^\s@]*)$/.exec(before);
  if (file) return { kind: 'file', start: before.length - file[1].length - 1, query: file[1] };
  return null;
}

/** A project file as Claude reads it in a message: @path, quoted when it has spaces. */
export function mention(path: string): string {
  return '@' + (/\s/.test(path) ? `"${path}"` : path);
}
