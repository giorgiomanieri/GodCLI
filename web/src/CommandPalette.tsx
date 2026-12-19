import { createEffect, createMemo, createSignal, For, on, onMount, Show } from 'solid-js';

import { allSessions, loadMany, loadSessions, projects, recentSessions, sessionsOf } from '@/catalog';
import { ago, folderName } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { actionItems, projectItems, rank, sessionItems, type PaletteItem } from '@/paletteItems';
import { sessionOfHit, useSearch } from '@/search';
import { Snippet } from '@/Snippet';
import { closePalette, lastProvider, openPalette, selectSession, startNew, type PaletteMode } from '@/store';
import { PROVIDERS, providerLabel, type Provider } from '@/types';
import { Kbd, Modal, ProviderBadge } from '@/ui';
import { workspaceItems } from '@/workspacePalette';
import { browserItems } from '@/browserPalette';
import { taskmasterItems } from '@/taskmasterPalette';
import { usageItems } from '@/usagePalette';
import { openDialog } from '@/dialogs';
import { listPlugins, type Plugin } from '@/plugins';

/** Ctrl+K: one box to find any session, project or command; also the "new session" chooser. */
export function CommandPalette(props: { mode: PaletteMode }) {
  const [query, setQuery] = createSignal('');
  const [active, setActive] = createSignal(0);
  const [provider, setProvider] = createSignal<Provider>(props.mode.mode === 'new' && props.mode.provider ? props.mode.provider : lastProvider());
  let list!: HTMLUListElement;

  const [plugins, setPlugins] = createSignal<Plugin[]>([]);
  onMount(() => {
    listPlugins().then(setPlugins, () => setPlugins([]));
    void loadMany(25);
    if (props.mode.mode === 'project') void loadSessions(props.mode.path);
  });

  const items = createMemo((): PaletteItem[] => {
    const m = props.mode;
    if (m.mode === 'new') {
      return (projects() ?? []).map((p) => ({ id: 'n:' + p.path, section: t('palette.recentFolders'), label: p.name, detail: p.path, icon: 'folder', run: () => startNew(p.path, provider()) }));
    }
    if (m.mode === 'project') {
      const actions: PaletteItem[] = PROVIDERS.map((p) => ({ id: 'pn:' + p, section: t('palette.actions'), label: t('common.newAgent', { agent: providerLabel[p] }), icon: 'plus', provider: p, run: () => startNew(m.path, p) }));
      return [...actions, ...sessionItems(sessionsOf(m.path), t('common.sessions'), selectSession)];
    }
    const searching = !!query().trim();
    return [
      ...actionItems(),
      ...workspaceItems(),
      ...browserItems(),
      ...taskmasterItems(),
      ...usageItems(),
      ...plugins()
        .filter((p) => p.enabled && (p.status === 'ready' || p.status === 'running' || p.status === 'starting'))
        .map((p): PaletteItem => ({ id: 'plg:' + p.name, section: t('palette.plugins'), label: t('palette.openPlugin', { name: p.displayName || p.name }), detail: p.description, icon: 'panel', run: () => openDialog({ kind: 'plugin', name: p.name, title: p.displayName || p.name }) })),
      ...sessionItems(searching ? allSessions() : recentSessions(6), searching ? t('common.sessions') : t('common.recentSessions'), selectSession),
      ...projectItems(projects() ?? []),
    ];
  });
  const ranking = createMemo(() => rank(items(), query()));
  const search = useSearch(() => (props.mode.mode === 'all' ? query() : ''));
  /** Matches in the text of the conversations, after the ones by name (a session already listed is not repeated). */
  const hitItems = createMemo((): PaletteItem[] => {
    const ranked = new Set(ranking().map((i) => i.id));
    return search
      .results()
      .filter((h) => !ranked.has('s:' + h.provider + ':' + h.id))
      .map((h) => ({
        id: 'h:' + h.provider + ':' + h.id,
        section: t('search.section'),
        label: h.title || h.id.slice(0, 8),
        detail: h.projectName + ' · ' + ago(h.lastActivity),
        snippet: h.snippet,
        icon: 'chat' as const,
        provider: h.provider,
        run: () => selectSession(sessionOfHit(h)),
      }));
  });
  const shown = createMemo(() => [...ranking(), ...hitItems()]);

  createEffect(on(query, () => setActive(0), { defer: true }));
  createEffect(() => list.querySelector<HTMLElement>('[data-index="' + active() + '"]')?.scrollIntoView({ block: 'nearest' }));

  const run = (item: PaletteItem) => {
    closePalette();
    item.run();
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const n = shown().length;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActive((i) => (n ? (i + 1) % n : 0));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActive((i) => (n ? (i - 1 + n) % n : 0));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const item = shown()[active()];
      if (item) run(item);
    } else if (e.key === 'Tab' && props.mode.mode === 'new') {
      e.preventDefault();
      setProvider((p) => PROVIDERS[(PROVIDERS.indexOf(p) + 1) % PROVIDERS.length]);
    } else if (e.key === 'Backspace' && !query() && props.mode.mode !== 'all') {
      e.preventDefault();
      openPalette({ mode: 'all' });
    }
  };

  const placeholder = () => {
    const m = props.mode;
    if (m.mode === 'new') return t('palette.phNew');
    if (m.mode === 'project') return t('palette.phProject');
    return t('palette.phAll');
  };
  const scope = () => {
    const m = props.mode;
    if (m.mode === 'new') return t('common.newSession');
    if (m.mode === 'project') return folderName(m.path);
    return '';
  };
  const showSections = () => !query().trim();
  const hitSection = () => t('search.section');

  return (
    <Modal label={t('common.commands')} class="palette" onClose={closePalette}>
      <div class="palette-head">
        <Show when={scope()} fallback={<Icon name="search" size={18} />}>
          <span class="palette-scope">{scope()}</span>
        </Show>
        <input
          class="palette-input"
          placeholder={placeholder()}
          value={query()}
          onInput={(e) => setQuery(e.currentTarget.value)}
          onKeyDown={onKeyDown}
          role="combobox"
          aria-expanded="true"
          aria-controls="palette-list"
          aria-activedescendant={shown().length ? 'pi-' + active() : undefined}
          aria-label={placeholder()}
          spellcheck={false}
          autocomplete="off"
        />
        <Show when={props.mode.mode === 'new'}>
          <div class="seg" role="group" aria-label={t('palette.agent')}>
            <For each={PROVIDERS}>
              {(p) => (
                <button aria-pressed={provider() === p} onClick={() => setProvider(p)} tabIndex={-1}>
                  <span class={'dot ' + p} aria-hidden="true" />
                  {providerLabel[p]}
                </button>
              )}
            </For>
          </div>
        </Show>
      </div>
      <ul class="palette-list" id="palette-list" role="listbox" aria-label={t('palette.results')} ref={list}>
        <For each={shown()} fallback={<li class="palette-empty">{t('palette.empty')}</li>}>
          {(item, i) => (
            <>
              <Show when={(showSections() || item.section === hitSection()) && (i() === 0 || shown()[i() - 1]?.section !== item.section)}>
                <li class="palette-section" role="presentation">
                  {item.section}
                </li>
              </Show>
              <li
                id={'pi-' + i()}
                data-index={i()}
                role="option"
                aria-selected={active() === i()}
                class="palette-item"
                classList={{ active: active() === i() }}
                onMouseMove={() => active() !== i() && setActive(i())}
                onClick={() => run(item)}
              >
                <span class="pi-icon">
                  <Icon name={item.icon} />
                </span>
                <span class="pi-text" classList={{ 'has-snippet': !!item.snippet }}>
                  <span class="pi-label">{item.label}</span>
                  <Show when={item.detail}>
                    <span class="pi-detail">{item.detail}</span>
                  </Show>
                  <Show when={item.snippet}>
                    <span class="pi-snippet">
                      <Snippet text={item.snippet ?? ''} />
                    </span>
                  </Show>
                </span>
                <Show when={item.provider}>{(p) => <ProviderBadge provider={p()} />}</Show>
                <Show when={item.shortcut}>{(k) => <Kbd keys={k()} />}</Show>
              </li>
            </>
          )}
        </For>
        <Show when={search.active() && search.indexing()}>
          <li class="palette-section" role="presentation">
            {t('search.indexing')}
          </li>
        </Show>
      </ul>
      <footer class="palette-foot">
        <span>
          <Kbd keys="↑" />
          <Kbd keys="↓" /> {t('palette.choose')}
        </span>
        <span>
          <Kbd keys="Enter" /> {t('palette.open')}
        </span>
        <Show when={props.mode.mode === 'new'}>
          <span>
            <Kbd keys="Tab" /> {t('palette.switchAgent')}
          </span>
        </Show>
        <Show when={props.mode.mode !== 'all'}>
          <span>
            <Kbd keys="⌫" /> {t('palette.back')}
          </span>
        </Show>
        <span>
          <Kbd keys="Esc" /> {t('palette.close')}
        </span>
      </footer>
    </Modal>
  );
}
