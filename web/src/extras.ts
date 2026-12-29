import { createSignal, onCleanup } from 'solid-js';

import { api } from '@/api';
import { subscribe, useReconnect } from '@/events';
import type { Provider } from '@/types';

/** A message waiting for its session's turn to end. */
export type Queued = { id: number; provider: Provider; sessionId: string; text: string; images: string[]; createdAt: string; afterAnswer?: boolean; limited?: boolean };
/** A message to send at a time. */
export type Scheduled = {
  id: number;
  provider: Provider;
  sessionId: string;
  text: string;
  at: string;
  status: 'pending' | 'sending' | 'sent' | 'failed' | 'cancelled';
  late: boolean;
  error?: string;
  createdAt: string;
  sentAt?: string;
};

/** The provider and id of a composer's session key ("claude:<id>"); undefined for a new session. */
export function sessionOfKey(key: string): { provider: Provider; sessionId: string } | undefined {
  const at = key.indexOf(':');
  if (at < 0 || key.endsWith(':new')) return undefined;
  const provider = key.slice(0, at);
  const sessionId = key.slice(at + 1);
  if ((provider !== 'claude' && provider !== 'codex') || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(sessionId)) return undefined;
  return { provider, sessionId };
}

const enc = encodeURIComponent;
const sessionPath = (p: Provider, id: string) => `/extras/sessions/${enc(p)}/${enc(id)}/queue`;

export const queueApi = {
  list: (p: Provider, id: string) => api<{ items: Queued[]; error: string; busy: boolean }>(sessionPath(p, id)),
  add: (p: Provider, id: string, text: string, images: string[] = []) => api<Queued>(sessionPath(p, id), { method: 'POST', json: { text, images } }),
  order: (p: Provider, id: string, ids: number[]) => api<{ items: Queued[] }>(sessionPath(p, id), { method: 'PUT', json: { ids } }),
  edit: (qid: number, text: string) => api<Queued>(`/extras/queue/${qid}`, { method: 'PATCH', json: { text } }),
  remove: (qid: number) => api<null>(`/extras/queue/${qid}`, { method: 'DELETE' }),
};

export const scheduledApi = {
  list: (p: Provider, id: string) => api<{ items: Scheduled[] }>(`/extras/scheduled?provider=${enc(p)}&sessionId=${enc(id)}`),
  add: (p: Provider, id: string, text: string, at: Date) =>
    api<Scheduled>('/extras/scheduled', { method: 'POST', json: { provider: p, sessionId: id, text, at: at.toISOString() } }),
  edit: (sid: number, patch: { text?: string; at?: Date }) =>
    api<Scheduled>(`/extras/scheduled/${sid}`, { method: 'PATCH', json: { text: patch.text, at: patch.at?.toISOString() } }),
  remove: (sid: number) => api<null>(`/extras/scheduled/${sid}`, { method: 'DELETE' }),
};

export const draftApi = {
  get: (key: string) => api<{ text: string; updatedAt: string }>(`/extras/drafts?key=${enc(key)}`),
  put: (key: string, text: string) => api<null>('/extras/drafts', { method: 'PUT', json: { key, text } }),
};

/**
 * The queued and scheduled messages of the composer's session, kept fresh: read
 * again after this page changes them, when the session's turn changes, after
 * a reconnect, and every 15 s while the page is visible (another device may
 * have changed them).
 */
export function useSessionExtras(key: () => string) {
  const [queue, setQueue] = createSignal<Queued[]>([]);
  const [queueError, setQueueError] = createSignal('');
  const [scheduled, setScheduled] = createSignal<Scheduled[]>([]);
  let seq = 0;

  const refresh = async () => {
    const s = sessionOfKey(key());
    const mine = ++seq;
    if (!s) {
      setQueue([]);
      setScheduled([]);
      setQueueError('');
      return;
    }
    try {
      const [q, sc] = await Promise.all([queueApi.list(s.provider, s.sessionId), scheduledApi.list(s.provider, s.sessionId)]);
      if (mine !== seq) return;
      setQueue(q.items);
      setQueueError(q.error);
      setScheduled(sc.items);
    } catch {
      // offline or signed out: the lists stay as they were
    }
  };

  const onSession = (e: { provider: Provider; sessionId: string }) => {
    const s = sessionOfKey(key());
    if (s && s.provider === e.provider && s.sessionId === e.sessionId) void refresh();
  };
  onCleanup(subscribe('activity', onSession));
  onCleanup(subscribe('session_started', onSession));
  useReconnect(() => void refresh());
  const timer = setInterval(() => {
    if (document.visibilityState === 'visible' && (queue().length || scheduled().length)) void refresh();
  }, 15000);
  onCleanup(() => clearInterval(timer));

  return { queue, setQueue, queueError, scheduled, setScheduled, refresh };
}

// --- voice ---

export type VoiceConfig = {
  baseUrl: string;
  apiKeySet: boolean;
  sttModel: string;
  ttsEnabled: boolean;
  ttsModel: string;
  ttsVoice: string;
  ttsFormat: string;
  configured: boolean;
};
export type VoicePatch = Partial<Omit<VoiceConfig, 'apiKeySet' | 'configured'>> & { apiKey?: string; clearApiKey?: boolean };

const [voice, setVoice] = createSignal<VoiceConfig>();
let voiceLoading: Promise<void> | undefined;

/** The voice provider's configuration (loaded once; undefined until then). */
export { voice };

export function loadVoice(force = false): Promise<void> {
  if (voiceLoading && !force) return voiceLoading;
  const loading = api<VoiceConfig>('/extras/voice')
    .then((v) => {
      setVoice(v);
    })
    .catch(() => {
      voiceLoading = undefined;
    });
  voiceLoading = loading;
  return loading;
}

export async function saveVoice(patch: VoicePatch): Promise<VoiceConfig> {
  const next = await api<VoiceConfig>('/extras/voice', { method: 'PUT', json: patch });
  setVoice(next);
  return next;
}

/** Turns a recording into text with the configured provider. */
export async function transcribe(audio: Blob): Promise<string> {
  const type = audio.type || 'audio/webm';
  const ext = type.includes('ogg') ? 'ogg' : type.includes('mp4') ? 'mp4' : type.includes('wav') ? 'wav' : 'webm';
  const form = new FormData();
  form.append('file', new File([audio], `dictation.${ext}`, { type }));
  const res = await api<{ text: string }>('/extras/voice/transcribe', { method: 'POST', body: form });
  return res.text;
}

const [speaking, setSpeaking] = createSignal<string>();
let player: HTMLAudioElement | undefined;
let playerUrl = '';

/** The id of what is being read aloud now. */
export { speaking };

export function stopSpeaking() {
  player?.pause();
  if (playerUrl) URL.revokeObjectURL(playerUrl);
  player = undefined;
  playerUrl = '';
  setSpeaking(undefined);
}

/** Reads a text aloud with the provider's voice; id names it (one at a time). */
export async function speak(id: string, text: string): Promise<void> {
  stopSpeaking();
  setSpeaking(id);
  try {
    const res = await fetch('/api/extras/voice/speech', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    });
    if (!res.ok) {
      const body = res.headers.get('Content-Type')?.includes('json') ? await res.json() : null;
      throw new Error(body?.error ?? res.statusText);
    }
    if (speaking() !== id) return;
    playerUrl = URL.createObjectURL(await res.blob());
    player = new Audio(playerUrl);
    player.onended = () => stopSpeaking();
    await player.play();
  } catch (e) {
    stopSpeaking();
    throw e;
  }
}
