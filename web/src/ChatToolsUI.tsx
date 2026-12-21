import { createEffect, createSignal, For, on, onCleanup, onMount, Show } from 'solid-js';

import { type BackgroundTask, clearHits, findRanges, paintHits, revealRange } from '@/chatTools';
import { t } from '@/i18n';
import { Icon } from '@/icons';

/**
 * Find in chat (Ctrl+F): every hit in the loaded messages is painted, Enter and Shift+Enter
 * go to the next and previous one. Older pages are read first, so the whole session is searched.
 */
export function FindBar(props: {
  /** The messages column searched, and the scroller that shows a hit. */
  root: () => HTMLElement;
  scroller: () => HTMLElement;
  /** The tab is shown: only the shown tab paints its hits (the highlight names are page-wide). */
  shown: boolean;
  /** A new request to focus the bar, while it is open. */
  focusSeq: number;
  hasMore: () => boolean;
  loadAll: () => Promise<void>;
  onClose: () => void;
}) {
  let input!: HTMLInputElement;
  const [query, setQuery] = createSignal('');
  const [hits, setHits] = createSignal<Range[]>([]);
  const [index, setIndex] = createSignal(-1);
  const [loading, setLoading] = createSignal(false);

  const paint = () => {
    if (!props.shown) return clearHits();
    paintHits(hits(), hits()[index()]);
  };
  /** Searches again; `keep` stays on the current hit's position instead of going to the newest one. */
  const search = (keep: boolean) => {
    const found = findRanges(props.root(), query().trim());
    const was = index();
    setHits(found);
    setIndex(found.length ? (keep && was >= 0 ? Math.min(was, found.length - 1) : found.length - 1) : -1);
    paint();
    if (!keep && found.length) revealRange(props.scroller(), found[index()]);
  };

  let timer: ReturnType<typeof setTimeout> | undefined;
  const onInput = (value: string) => {
    setQuery(value);
    clearTimeout(timer);
    timer = setTimeout(async () => {
      if (value.trim() && props.hasMore()) {
        setLoading(true);
        try {
          await props.loadAll();
        } finally {
          setLoading(false);
        }
        await new Promise((r) => requestAnimationFrame(r));
      }
      if (query() === value) search(false);
    }, 180);
  };

  const go = (step: number) => {
    const n = hits().length;
    if (!n) return;
    const i = (index() + step + n) % n;
    setIndex(i);
    paint();
    revealRange(props.scroller(), hits()[i]);
  };

  // New or changed messages: the old ranges may point at replaced text.
  onMount(() => {
    let again: ReturnType<typeof setTimeout> | undefined;
    const watcher = new MutationObserver(() => {
      if (!query().trim()) return;
      clearTimeout(again);
      again = setTimeout(() => search(true), 250);
    });
    watcher.observe(props.root(), { childList: true, subtree: true, characterData: true });
    onCleanup(() => {
      watcher.disconnect();
      clearTimeout(again);
    });
    input.focus();
  });
  createEffect(on(() => props.focusSeq, () => (input.focus(), input.select()), { defer: true }));
  createEffect(on(() => props.shown, paint, { defer: true }));
  onCleanup(() => {
    clearTimeout(timer);
    clearHits();
  });

  const status = () => {
    if (loading()) return t('chattools.find.loading');
    if (!query().trim()) return '';
    return hits().length ? t('chattools.find.count', { n: index() + 1, total: hits().length }) : t('chattools.find.none');
  };

  return (
    <div class="chattools-find chattools-skip" role="search">
      <Icon name="search" size={15} />
      <input
        ref={input}
        class="chattools-find-input"
        type="search"
        value={query()}
        placeholder={t('chattools.find.placeholder')}
        aria-label={t('chattools.find.placeholder')}
        onInput={(e) => onInput(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            go(e.shiftKey ? -1 : 1);
          } else if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            props.onClose();
          }
        }}
      />
      <span class="chattools-find-status" aria-live="polite">
        {status()}
      </span>
      <button type="button" class="icon-btn chattools-up" disabled={!hits().length} onClick={() => go(-1)} aria-label={t('chattools.find.prev')} title={t('chattools.find.prev') + ' (Shift+Enter)'}>
        <Icon name="arrowDown" size={15} />
      </button>
      <button type="button" class="icon-btn" disabled={!hits().length} onClick={() => go(1)} aria-label={t('chattools.find.next')} title={t('chattools.find.next') + ' (Enter)'}>
        <Icon name="arrowDown" size={15} />
      </button>
      <button type="button" class="icon-btn" onClick={() => props.onClose()} aria-label={t('chattools.find.close')} title={t('chattools.find.close') + ' (Esc)'}>
        <Icon name="close" size={15} />
      </button>
    </div>
  );
}

/**
 * "Quote in reply": a small button over text selected in a reply; it puts the selection in the
 * composer as a blockquote.
 */
export function QuoteButton(props: { root: () => HTMLElement; onQuote: (text: string) => void }) {
  const [at, setAt] = createSignal<{ x: number; y: number; text: string }>();
  const read = () => {
    const sel = document.getSelection();
    if (!sel || sel.isCollapsed || !sel.rangeCount) return setAt(undefined);
    const range = sel.getRangeAt(0);
    const node = range.commonAncestorContainer;
    const el = node instanceof HTMLElement ? node : node.parentElement;
    if (!el || !props.root().contains(el) || !el.closest('.msg.assistant')) return setAt(undefined);
    const text = sel.toString().trim();
    if (!text) return setAt(undefined);
    const rect = range.getBoundingClientRect();
    setAt({ x: rect.left + rect.width / 2, y: rect.top, text });
  };
  const onSelection = () => queueMicrotask(read);
  const hide = () => setAt(undefined);
  document.addEventListener('selectionchange', onSelection);
  onMount(() => props.root().closest('.scroller')?.addEventListener('scroll', hide, { passive: true }));
  onCleanup(() => {
    document.removeEventListener('selectionchange', onSelection);
    props.root().closest('.scroller')?.removeEventListener('scroll', hide);
  });
  return (
    <Show when={at()}>
      {(p) => (
        <button
          type="button"
          class="btn sm chattools-quote chattools-skip"
          style={{ left: `${p().x}px`, top: `${p().y}px` }}
          // Keeps the selection: a press would otherwise clear it before the click.
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            props.onQuote(p().text);
            document.getSelection()?.removeAllRanges();
            setAt(undefined);
          }}
        >
          <Icon name="chat" size={14} />
          {t('chattools.quote.action')}
        </button>
      )}
    </Show>
  );
}

/** "Continue in the background" beside the running Bash command or agent (Alt+B). */
/** icon: the button is its icon only (its words stay in the tooltip). */
export function BackgroundButton(props: { onSend: () => Promise<void>; icon?: boolean }) {
  const [asked, setAsked] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));
  return (
    <button
      type="button"
      class="btn sm ghost chattools-bg"
      classList={{ asked: asked(), 'icon-only': !!props.icon }}
      disabled={asked()}
      title={t('chattools.bg.action') + ' (Alt+B)'}
      aria-label={t('chattools.bg.action')}
      onClick={async () => {
        setAsked(true);
        // Past this the command did not move, and it can be asked again.
        timer = setTimeout(() => setAsked(false), 4000);
        await props.onSend();
      }}
    >
      <Icon name="download" size={14} />
      <Show when={!props.icon}>
        <span class="chattools-bg-label">{asked() ? t('chattools.bg.requested') : t('chattools.bg.action')}</span>
      </Show>
    </button>
  );
}

/** The background commands and agents still running, under the messages. */
export function BackgroundStrip(props: { tasks: BackgroundTask[] }) {
  return (
    <Show when={props.tasks.length}>
      <div class="chattools-strip chattools-skip" role="status">
        <span class="chattools-strip-title">{t('chattools.bg.strip')}</span>
        <For each={props.tasks}>
          {(task) => (
            <span class="chattools-task" title={task.full}>
              <Icon name={task.kind === 'agent' ? 'bot' : 'terminal'} size={13} />
              <span class="chattools-task-kind">{task.kind === 'agent' ? t('chattools.bg.agent') : t('chattools.bg.shell')}</span>
              <span class="chattools-task-label">{task.label}</span>
            </span>
          )}
        </For>
      </div>
    </Show>
  );
}
