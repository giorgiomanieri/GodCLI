import { createEffect, createMemo, createSignal, For, on, onCleanup, onMount, Show } from 'solid-js';

import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { baseName, parentOf, wsApi, type SearchResults } from '@/workspaceApi';

/** Search in the content of the project's files; a click opens the file at the line. */
export function SearchPanel(props: { root: string; focus: number; onOpen: (path: string, line: number, col: number) => void }) {
  const [query, setQuery] = createSignal('');
  const [caseSensitive, setCase] = createSignal(false);
  const [regex, setRegex] = createSignal(false);
  const [results, setResults] = createSignal<SearchResults>();
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  let input!: HTMLInputElement;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let ctl: AbortController | undefined;

  const run = async () => {
    ctl?.abort();
    const q = query();
    if (q.trim().length < 2) {
      setResults(undefined);
      setError('');
      return;
    }
    const mine = new AbortController();
    ctl = mine;
    setBusy(true);
    try {
      const r = await wsApi.search(props.root, q, caseSensitive(), regex(), mine.signal);
      if (ctl === mine) {
        setResults(r);
        setError('');
      }
    } catch (e) {
      if (ctl === mine && !mine.signal.aborted) setError(errorText(e));
    } finally {
      if (ctl === mine) setBusy(false);
    }
  };
  createEffect(
    on([query, caseSensitive, regex], () => {
      clearTimeout(timer);
      timer = setTimeout(() => void run(), 300);
    }, { defer: true }),
  );
  onCleanup(() => {
    clearTimeout(timer);
    ctl?.abort();
  });
  onMount(() => input.focus());
  createEffect(on(() => props.focus, () => input.focus(), { defer: true }));

  const groups = createMemo(() => {
    const out: { path: string; items: SearchResults['results'] }[] = [];
    for (const m of results()?.results ?? []) {
      const last = out[out.length - 1];
      if (last && last.path === m.path) last.items.push(m);
      else out.push({ path: m.path, items: [m] });
    }
    return out;
  });

  /** The line with the match marked (when the query is plain text, its length is known). */
  const parts = (text: string, col: number) => {
    const at = Math.max(0, col - 1);
    const len = regex() ? 0 : query().length;
    const chars = Array.from(text);
    return [chars.slice(0, at).join(''), chars.slice(at, at + len).join(''), chars.slice(at + len).join('')];
  };

  return (
    <div class="ws-search">
      <div class="ws-search-box">
        <div class="ws-filter">
          <Icon name="search" size={14} />
          <input
            ref={input}
            class="ws-filter-input"
            value={query()}
            onInput={(e) => setQuery(e.currentTarget.value)}
            onKeyDown={(e) => e.key === 'Enter' && void run()}
            placeholder={t('ws.searchPlaceholder')}
            aria-label={t('ws.searchPlaceholder')}
            spellcheck={false}
          />
          <Show when={busy()}>
            <span class="spinner sm" aria-hidden="true" />
          </Show>
        </div>
        <button type="button" class="ws-toggle" aria-pressed={caseSensitive()} onClick={() => setCase(!caseSensitive())} title={t('ws.matchCase')} aria-label={t('ws.matchCase')}>
          Aa
        </button>
        <button type="button" class="ws-toggle" aria-pressed={regex()} onClick={() => setRegex(!regex())} title={t('ws.useRegex')} aria-label={t('ws.useRegex')}>
          .*
        </button>
      </div>
      <Show when={error()}>
        <p class="ws-note error">{error()}</p>
      </Show>
      <Show when={results()}>
        {(r) => (
          <p class="ws-note muted">
            {t('ws.searchCount', { count: r().results.length, files: groups().length })}
            {r().truncated ? ' · ' + t('ws.searchTruncated') : ''}
          </p>
        )}
      </Show>
      <div class="ws-search-results">
        <For each={groups()}>
          {(g) => (
            <section class="ws-search-group">
              <header class="ws-search-file" title={g.path}>
                <Icon name="file" size={13} />
                <span class="ws-row-name">{baseName(g.path)}</span>
                <span class="ws-row-dir">{parentOf(g.path)}</span>
              </header>
              <For each={g.items}>
                {(m) => {
                  const [a, b, c] = parts(m.text, m.col);
                  return (
                    <button type="button" class="ws-search-hit" onClick={() => props.onOpen(m.path, m.line, m.col)}>
                      <span class="ws-search-line">{m.line}</span>
                      <span class="ws-search-text">
                        {a.trimStart()}
                        <mark>{b}</mark>
                        {c}
                      </span>
                    </button>
                  );
                }}
              </For>
            </section>
          )}
        </For>
      </div>
    </div>
  );
}
