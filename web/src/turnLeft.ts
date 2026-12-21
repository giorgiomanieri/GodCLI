import { createSignal } from 'solid-js';

import { useEvent } from '@/events';
import type { Message } from '@/types';

/** The steps a turn's plan left undone, kept on this device so they stay under the answer. */
export type TurnLeft = { at: number; steps: string[] };

const KEY = 'godcli.turnLeft';
const MAX_PER_SESSION = 20;

function readAll(): Record<string, TurnLeft[]> {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '{}');
    return v && typeof v === 'object' ? v : {};
  } catch {
    return {};
  }
}

const [all, setAll] = createSignal<Record<string, TurnLeft[]>>(readAll());

function save(sessionId: string, steps: string[]) {
  const now = Date.now();
  const cur = { ...all() };
  // Every open tab hears the same event: one record per turn.
  const list = (cur[sessionId] ?? []).filter((r) => now - r.at > 10_000);
  cur[sessionId] = [...list, { at: now, steps }].slice(-MAX_PER_SESSION);
  setAll(cur);
  try {
    localStorage.setItem(KEY, JSON.stringify(cur));
  } catch {
    // storage refused: kept for this page only
  }
}

/** Listens for turns that end with steps undone (one listener per chat is enough; repeats are merged). */
export function useTurnLeftEvents() {
  useEvent('turn_plan', (e) => {
    if (!e.ended || !e.sessionId) return;
    const steps = (e.left ?? []).map((s) => s.text).filter(Boolean);
    if (steps.length) save(e.sessionId, steps);
  });
}

const time = (m: Message) => (m.timestamp ? Date.parse(m.timestamp) : NaN);

/**
 * Which answer each record goes under: the last answer of the agent written before the turn
 * ended (a few seconds of slack, as the transcript lags the hook). Keyed by message id.
 */
export function turnLeftByMessage(sessionId: string | undefined, messages: Message[]): Map<string, string[]> {
  const out = new Map<string, string[]>();
  if (!sessionId) return out;
  for (const r of all()[sessionId] ?? []) {
    let target = '';
    for (const m of messages) {
      const ts = time(m);
      if (Number.isNaN(ts) || ts > r.at + 15_000) break;
      if (m.kind === 'text' && m.role === 'user') target = '';
      else if (m.kind === 'text') target = m.id;
    }
    if (target) out.set(target, [...(out.get(target) ?? []), ...r.steps]);
  }
  return out;
}
