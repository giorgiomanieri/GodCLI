import { createSignal } from 'solid-js';

import { useEvent } from '@/events';

/** The CLI waits for an answer only its terminal can take. */
export type Attention = { terminalId: string; reason: string };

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
    rememberTerminal(e.provider, e.sessionId, e.terminalId);
    setAttention((prev) => ({ ...prev, [key(e.provider, e.sessionId)]: { terminalId: e.terminalId, reason: e.reason } }));
  });
  // Once the CLI works or writes, the terminal question has been answered.
  useEvent('activity', (e) => e.state === 'working' && clearAttention(e.provider, e.sessionId));
  useEvent('messages', (e) => clearAttention(e.provider, e.sessionId));
}
