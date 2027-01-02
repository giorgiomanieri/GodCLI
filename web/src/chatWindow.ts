import type { Message, Page } from '@/types';

/** How many messages the chat always shows: the person's and the agent's written ones, not the steps of the work. */
export const KEEP_LAST = 10;

/** A message the person or the agent wrote; not a step of the work, a slash command or the summary of a compaction. */
export const isSpoken = (m: Message & { isCompactSummary?: boolean; commandName?: string }) =>
  m.kind === 'text' && (m.role === 'user' || m.role === 'assistant') && !m.isCompactSummary && !m.commandName;

/** Where the last `count` spoken entries of a list start (0 when it has fewer). */
export function keepFrom<T>(list: T[], spoken: (x: T) => boolean, count = KEEP_LAST): number {
  let left = count;
  for (let i = list.length - 1; i >= 0; i--) if (spoken(list[i]) && --left === 0) return i;
  return 0;
}

/** How many spoken messages "older messages" adds, with the steps of the work among them. */
export const OLDER_MESSAGES = 20;
const OLDER_PAGE = 200;

/**
 * The messages before the newest `offset` ones, back to the OLDER_MESSAGES-th spoken one (or the first of all).
 * The server pages by row, steps of the work included, so one page can hold no spoken message: it reads on.
 */
export async function readOlder(read: (limit: number, offset: number) => Promise<Page>, offset: number): Promise<{ messages: Message[]; hasMore: boolean }> {
  let messages: Message[] = [];
  for (;;) {
    const page = await read(OLDER_PAGE, offset + messages.length);
    messages = [...page.messages, ...messages];
    const from = keepFrom(messages, isSpoken, OLDER_MESSAGES);
    const hasMore = from > 0 || (page.hasMore && page.messages.length > 0);
    if (!hasMore || messages.filter(isSpoken).length >= OLDER_MESSAGES) return { messages: messages.slice(from), hasMore };
  }
}
