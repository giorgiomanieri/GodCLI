import { createMemo, createSignal, For, onMount, Show } from 'solid-js';

import { errorText } from '@/format';
import { fuzzy } from '@/fuzzy';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { Modal } from '@/ui';
import { baseName, parentOf } from '@/workspaceApi';
import { projectFiles } from '@/workspaceState';

/** Ctrl+P: a project file by a few letters of its name. */
export function QuickOpen(props: { root: string; onOpen: (path: string) => void; onClose: () => void }) {
  const [files, setFiles] = createSignal<string[]>();
  const [error, setError] = createSignal('');
  const [query, setQuery] = createSignal('');
  const [at, setAt] = createSignal(0);
  let input!: HTMLInputElement;
  let list!: HTMLDivElement;
  onMount(() => {
    input.focus();
    projectFiles(props.root)
      .then(setFiles)
      .catch((e) => setError(errorText(e)));
  });
  const shown = createMemo(() => {
    const all = files() ?? [];
    const q = query().trim();
    if (!q) return all.slice(0, 100);
    const scored: { p: string; s: number }[] = [];
    for (const p of all) {
      const byName = fuzzy(q, baseName(p));
      const s = byName !== null ? byName + 100 : fuzzy(q, p);
      if (s !== null) scored.push({ p, s });
    }
    return scored
      .sort((a, b) => b.s - a.s)
      .slice(0, 100)
      .map((x) => x.p);
  });
  const choose = (p: string | undefined) => {
    if (!p) return;
    props.onClose();
    props.onOpen(p);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const n = shown().length;
    if (e.key === 'ArrowDown') setAt(n ? (at() + 1) % n : 0);
    else if (e.key === 'ArrowUp') setAt(n ? (at() - 1 + n) % n : 0);
    else if (e.key === 'Enter') choose(shown()[at()]);
    else return;
    e.preventDefault();
    queueMicrotask(() => list.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }));
  };
  return (
    <Modal label={t('ws.quickOpen')} class="ws-quick" onClose={props.onClose}>
      <div class="ws-quick-input">
        <Icon name="search" size={16} />
        <input
          ref={input}
          class="ws-filter-input"
          value={query()}
          onInput={(e) => {
            setQuery(e.currentTarget.value);
            setAt(0);
          }}
          onKeyDown={onKeyDown}
          placeholder={t('ws.quickOpenPlaceholder')}
          aria-label={t('ws.quickOpen')}
          role="combobox"
          aria-expanded="true"
          aria-controls="ws-quick-list"
          spellcheck={false}
        />
      </div>
      <div ref={list} id="ws-quick-list" class="ws-quick-list" role="listbox">
        <Show when={!error()} fallback={<p class="ws-empty error">{error()}</p>}>
          <Show when={files()} fallback={<p class="ws-empty muted">{t('common.loading')}</p>}>
            <For each={shown()} fallback={<p class="ws-empty muted">{t('ws.noMatch')}</p>}>
              {(p, i) => (
                <button type="button" class="ws-row flat" role="option" aria-selected={i() === at()} onMouseMove={() => setAt(i())} onClick={() => choose(p)} title={p}>
                  <Icon name="file" size={14} class="ws-ico-file" />
                  <span class="ws-row-name">{baseName(p)}</span>
                  <span class="ws-row-dir">{parentOf(p)}</span>
                </button>
              )}
            </For>
          </Show>
        </Show>
      </div>
    </Modal>
  );
}
