import { createSignal, onCleanup } from 'solid-js';

import type { ActivityState, Message, PermissionRequest, Provider } from '@/types';

/** The events the server pushes on /api/events. */
/** A question read from a CLI's screen: a menu, a field to fill, a link and a code. */
export type ScreenPrompt = {
  /** A running turn asks to do something. */
  approval?: boolean;
  title: string;
  lines: string[];
  options: { label: string; description?: string }[];
  selected: number;
  input: boolean;
  links: string[];
};
/** A question the CLI asks in its terminal that the chat can answer (trusting a new folder, signing in…). */
export type TerminalQuestion = { id: string; kind: 'trust'; folder: string } | { id: string; kind: 'prompt'; folder: string; prompt: ScreenPrompt };

export type ServerEvent =
  | { type: 'messages'; provider: Provider; sessionId: string; messages: Message[]; total: number }
  | { type: 'permission'; request: PermissionRequest }
  | { type: 'permission_resolved'; id: string; sessionId: string }
  /** The questions a session waited on no longer hold it; they stay open. */
  | { type: 'permission_later'; provider: Provider; sessionId: string }
  | { type: 'activity'; provider: Provider; sessionId: string; state: ActivityState; tool?: string; error?: string }
  | { type: 'session_started'; provider: Provider; sessionId: string; terminalId: string; previousSessionId?: string; reason?: string }
  | { type: 'attention'; provider: Provider; sessionId: string; terminalId: string; reason: string; cwd?: string; question?: TerminalQuestion }
  /** A click on a Windows notification: show that session. */
  | { type: 'open_session'; provider: Provider; sessionId: string }
  /** The queued or scheduled messages of a session changed. */
  | { type: 'extras'; topic: 'queue' | 'scheduled'; provider: Provider; sessionId: string; late?: boolean; sent?: boolean; error?: string }
  /** Sessions left the lists or came back to them. */
  | { type: 'catalog_changed' }
  /** A session took the place of another after an agent switch; sent again when the old one is archived. */
  | { type: 'session_replaced'; provider: Provider; sessionId: string; previousProvider: Provider; previousSessionId: string }
  /** The work queue of a project (<project>/.godcli/coda) changed. */
  | { type: 'coda'; project: string }
  /** What GodCLI installs by itself on a new computer moved on. */
  | { type: 'setup' }
  /** The cloud runs of a project, or its cloud session, changed. */
  | { type: 'cloud_runs'; project: string }
  /** A turn ended: its plan (<project>/.godcli/turno) is gone; left are the steps it did not finish. */
  | { type: 'turn_plan'; provider: Provider; sessionId: string; ended: boolean; left: { text: string; state: string }[] }
  /** "Auto" effort: the level Haiku picked for a Claude prompt. */
  | { type: 'effort'; provider: Provider; sessionId: string; effort: string; why?: string };

export type EventType = ServerEvent['type'];
export type EventOf<T extends EventType> = Extract<ServerEvent, { type: T }>;

const KNOWN: ReadonlySet<string> = new Set<EventType>(['messages', 'permission', 'permission_resolved', 'permission_later', 'activity', 'session_started', 'attention', 'open_session', 'extras', 'coda', 'setup', 'cloud_runs', 'effort', 'turn_plan', 'catalog_changed', 'session_replaced']);

function parse(data: unknown): ServerEvent | undefined {
  if (typeof data !== 'string') return undefined;
  try {
    const value: unknown = JSON.parse(data);
    if (value && typeof value === 'object' && 'type' in value && typeof value.type === 'string' && KNOWN.has(value.type)) {
      return value as ServerEvent;
    }
  } catch {
    // not JSON: ignored
  }
  return undefined;
}

type Listener = (event: ServerEvent) => void;

const listeners = new Set<Listener>();
const reconnectListeners = new Set<() => void>();
const [connected, setConnected] = createSignal(false);
let socket: WebSocket | undefined;
let watched: { provider: Provider; sessionId: string } | undefined;
/** The session of a chat beside that one (the skill creator's), followed too. */
let beside: { provider: Provider; sessionId: string } | undefined;
let attempt = 0;
let retryTimer: ReturnType<typeof setTimeout> | undefined;
let everOpened = false;

/** True while the shared socket is open. */
export { connected };

function sendWatch() {
  if (socket?.readyState !== WebSocket.OPEN) return;
  socket.send(JSON.stringify(watched ? { type: 'watch', ...watched } : { type: 'watch' }));
  socket.send(JSON.stringify({ type: 'watch', side: true, ...beside }));
}

function connect() {
  if (socket) return;
  const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
  const ws = new WebSocket(`${scheme}://${location.host}/api/events`);
  socket = ws;
  ws.onopen = () => {
    attempt = 0;
    setConnected(true);
    sendWatch();
    if (everOpened) reconnectListeners.forEach((fn) => fn());
    everOpened = true;
  };
  ws.onmessage = (message) => {
    const event = parse(message.data);
    if (event) listeners.forEach((fn) => fn(event));
  };
  ws.onclose = () => {
    socket = undefined;
    setConnected(false);
    // 0.5 s, 1 s, 2 s … up to 30 s, with some jitter so many tabs do not reconnect together.
    const delay = Math.min(30000, 500 * 2 ** attempt) * (0.75 + Math.random() * 0.5);
    attempt++;
    clearTimeout(retryTimer);
    retryTimer = setTimeout(connect, delay);
  };
}

/** Shows the server which session this page displays; without a session it stops. Sent again after every reconnect. */
export function watch(provider?: Provider, sessionId?: string, side = false) {
  const next = provider && sessionId ? { provider, sessionId } : undefined;
  if (side) beside = next;
  else watched = next;
  connect();
  sendWatch();
}

/** Stops watching, but only if the session given is still the one watched. */
export function unwatch(provider: Provider, sessionId: string, side = false) {
  const now = side ? beside : watched;
  if (now?.provider === provider && now.sessionId === sessionId) watch(undefined, undefined, side);
}

/** Calls handler for every event of one type; returns the function that stops it. */
export function subscribe<T extends EventType>(type: T, handler: (event: EventOf<T>) => void): () => void {
  connect();
  const listener: Listener = (event) => {
    if (event.type === type) handler(event as EventOf<T>);
  };
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** subscribe() for the life of the current Solid component. */
export function useEvent<T extends EventType>(type: T, handler: (event: EventOf<T>) => void) {
  onCleanup(subscribe(type, handler));
}

/** Calls fn each time the socket comes back after a drop (events may have been missed meanwhile), for the life of the component. */
export function useReconnect(fn: () => void) {
  reconnectListeners.add(fn);
  onCleanup(() => reconnectListeners.delete(fn));
}
