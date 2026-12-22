import type { Message } from '@/types';

/** How many messages the chat always shows: the person's and the agent's written ones, not the steps of the work. */
export const KEEP_LAST = 10;

export const isSpoken = (m: Message) => m.kind === 'text' && (m.role === 'user' || m.role === 'assistant');

/** Where the last KEEP_LAST spoken entries of a list start (0 when it has fewer). */
export function keepFrom<T>(list: T[], spoken: (x: T) => boolean): number {
  let left = KEEP_LAST;
  for (let i = list.length - 1; i >= 0; i--) if (spoken(list[i]) && --left === 0) return i;
  return 0;
}
