import { createSignal } from 'solid-js';

import { type TerminalQuestion, useEvent } from '@/events';

/** The CLI waits for an answer only its terminal can take. */
export type Attention = { terminalId: string; reason: string; question?: TerminalQuestion };

const key = (provider: string, id: string) => provider + ':' + id;
const [terminals, setTerminals] = createSignal<Record<string, string>>({});
const [attention, setAttention] = createSignal<Record<string, Attention>>({});

/** The terminal running a session, as last told by the server. */
export const terminalFor = (provider: string, id: string): string | undefined => terminals()[key(provider, id)];

export function rememberTerminal(provider: string, id: string, terminalId: string) {
  if (terminalFor(provider, id) !== terminalId) setTerminals((prev) => ({ ...prev, [key(provider, id)]: terminalId }));
}

export function forgetTerminal(provider: string, id: string) {
  const k = key(provider, id);
  if (!(k in terminals())) return;
  const { [k]: _, ...rest } = terminals();
  setTerminals(rest);
}

const newKey = (provider: string, cwd: string) => key(provider, 'new:' + cwd.replace(/\\/g, '/').toLowerCase());

/** A question in the terminal of a new session for a folder, still being sent. */
export const attentionForNew = (provider: string, cwd: string): Attention | undefined => attention()[newKey(provider, cwd)];

export function clearAttentionForNew(provider: string, cwd: string) {
  clearAttention(provider, 'new:' + cwd.replace(/\\/g, '/').toLowerCase());
}

export const attentionFor = (provider: string, id: string): Attention | undefined => attention()[key(provider, id)];

export function clearAttention(provider: string, id: string) {
  const k = key(provider, id);
  if (!(k in attention())) return;
  const { [k]: _, ...rest } = attention();
  setAttention(rest);
}

/** Keeps the session → terminal map and the attention requests up to date, for the life of the component. */
export function useTerminalEvents() {
  useEvent('session_started', (e) => rememberTerminal(e.provider, e.sessionId, e.terminalId));
  useEvent('attention', (e) => {
    // A new session (its first send still waiting) has no id yet: it is known by folder.
    if (!e.sessionId) {
      if (e.cwd) setAttention((prev) => ({ ...prev, [newKey(e.provider, e.cwd ?? '')]: { terminalId: e.terminalId, reason: e.reason, question: e.question } }));
      return;
    }
    rememberTerminal(e.provider, e.sessionId, e.terminalId);
    setAttention((prev) => ({ ...prev, [key(e.provider, e.sessionId)]: { terminalId: e.terminalId, reason: e.reason, question: e.question } }));
  });
  // Once the CLI works or writes, the terminal question has been answered. Codex writes the
  // command it asks to run while it asks: its question goes when its turn works or ends.
  useEvent('activity', (e) => (e.state === 'working' || (e.provider === 'codex' && e.state === 'idle')) && clearAttention(e.provider, e.sessionId));
  useEvent('session_started', (e) => {
    // The new session's CLI got going: its folder question has been answered.
    for (const k of Object.keys(attention())) if (k.startsWith(e.provider + ':new:') && attention()[k].terminalId === e.terminalId) clearAttention(e.provider, k.slice(e.provider.length + 1));
  });
  useEvent('messages', (e) => {
    if (e.provider !== 'codex' || !attentionFor(e.provider, e.sessionId)?.question) clearAttention(e.provider, e.sessionId);
  });
}
