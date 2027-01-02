import { createEffect, createSignal, on } from 'solid-js';

import { api, ApiError } from '@/api';
import { readOlder } from '@/chatWindow';
import { mergeMessages } from '@/conversationState';
import { errorText } from '@/format';
import type { Message, Page } from '@/types';

const PAGE = 50;

/** A paged list of messages (offset counted from the newest), for subagents. */
export function usePagedMessages(path: () => string) {
  const [messages, setMessages] = createSignal<Message[]>([]);
  const [hasMore, setHasMore] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  const [error, setError] = createSignal('');

  const load = async (offset: number) => {
    const base = path();
    setLoading(true);
    setError('');
    try {
      const read = (limit: number, from: number) => api<Page>(base + '?limit=' + limit + '&offset=' + from);
      const page = offset ? await readOlder(read, offset) : await read(PAGE, 0);
      if (path() !== base) return;
      // The newest page adds what is new at the end; older pages go before.
      const first = offset === 0 && !messages().length;
      setMessages((current) => mergeMessages(current, page.messages, offset === 0 ? 'append' : 'prepend'));
      if (first || offset > 0) setHasMore(page.hasMore);
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 404)) setError(errorText(e));
    } finally {
      setLoading(false);
    }
  };

  createEffect(
    on(path, () => {
      setMessages([]);
      setHasMore(false);
      void load(0);
    }),
  );

  return { messages, hasMore, loading, error, refresh: () => load(0), older: () => load(messages().length) };
}
