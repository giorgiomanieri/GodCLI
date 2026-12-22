import type { Message } from '@/types';

/** A model picked for a running session; after: the newest answer's id when it was sent. */
export type ModelPick = { model: string; after?: string };

export function lastAnswer(messages: Message[]): Message | undefined {
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i];
    if (m.role === 'assistant' && m.model && !m.model.startsWith('<')) return m;
  }
  return undefined;
}

/**
 * The model to show for a conversation: the one that wrote the newest answer (a /model in the
 * terminal changes it too), unless another was picked and has not answered yet. The fallback
 * serves a conversation with no answer.
 */
export function shownModel(messages: Message[], pick: ModelPick | undefined, fallback: string): string {
  const last = lastAnswer(messages);
  if (pick && (pick.after === undefined || pick.after === (last?.id ?? ''))) return pick.model;
  return last?.model || fallback;
}
