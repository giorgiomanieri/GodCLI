import { createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';

import { sessionsOf } from '@/catalog';
import { api } from '@/api';
import type { SearchHit, SearchResponse, Session } from '@/types';

const MIN_CHARS = 2;
const DEBOUNCE = 200;

/** The text of every conversation: asks the server once the query has rested for 200 ms (2 characters or more). */
export function useSearch(query: () => string) {
  const [results, setResults] = createSignal<SearchHit[]>([]);
  const [indexing, setIndexing] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  const [failed, setFailed] = createSignal(false);
  const term = createMemo(() => {
    const q = query().trim();
    return Array.from(q).length >= MIN_CHARS ? q : '';
  });
  const active = () => term() !== '';

  createEffect(
    on(term, (q) => {
      setFailed(false);
      if (!q) {
        setResults([]);
        setIndexing(false);
        setLoading(false);
        return;
      }
      let stale = false;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const run = async () => {
        setLoading(true);
        try {
          const res = await api<SearchResponse>('/search?q=' + encodeURIComponent(q) + '&limit=30');
          if (stale) return;
          setResults(res.results ?? []);
          setIndexing(!!res.indexing);
          setFailed(false);
          // The first index is still being built: look again soon.
          if (res.indexing) timer = setTimeout(() => void run(), 2500);
        } catch {
          if (stale) return;
          setResults([]);
          setFailed(true);
        } finally {
          if (!stale) setLoading(false);
        }
      };
      setLoading(true);
      timer = setTimeout(() => void run(), DEBOUNCE);
      onCleanup(() => {
        stale = true;
        clearTimeout(timer);
      });
    }),
  );

  return { results, indexing, loading, failed, active };
}

/** The session a search result stands for: the catalog's copy when it is loaded, else one built from the result. */
export function sessionOfHit(h: SearchHit): Session {
  const known = sessionsOf(h.cwd).find((s) => s.provider === h.provider && s.id === h.id);
  return known ?? { provider: h.provider, id: h.id, title: h.title, cwd: h.cwd, model: '', firstTimestamp: '', lastActivity: h.lastActivity };
}
