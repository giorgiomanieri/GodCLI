import { createEffect, createMemo, createSignal, For, on, onMount, Show } from 'solid-js';

import { allSessions, loadMany, loadProjects, loadSessions, projects, recentSessions, sessionsOf } from '@/catalog';
import { api } from '@/api';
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
  /* ----- Browsing the folders of this computer, for a session in a folder no session used yet ----- */
  type FolderList = { path: string; parent?: string; home: string; roots?: { name: string; path: string }[]; clouds?: { name: string; path: string; kind: string }[]; dirs: { name: string; path: string }[] };
  const [home, setHome] = createSignal('');
  /** The folders Dropbox, OneDrive, Google Drive and the like keep in sync here. */
  const [clouds, setClouds] = createSignal<NonNullable<FolderList['clouds']>>([]);
  const cloudItems = (): PaletteItem[] =>
    clouds().map((c) => ({ id: 'c:' + c.path, section: t('cloud.services'), label: c.name, detail: c.path, icon: 'cloud', keepOpen: true, run: () => openFolder(c.path) }));
  const [listing, setListing] = createSignal<FolderList>();
  const sep = () => (home().includes('\\') ? '\\' : '/');
  const pathLike = (q: string) => /^[a-zA-Z]:[\\/]/.test(q) || q.startsWith('/') || q.startsWith('~');
  const browsing = () => props.mode.mode === 'new' && pathLike(query().trim());
  /** The typed path split into the folder to list and the start of a name in it. */
  const typed = createMemo(() => {
    let q = query().trim();
    if (q.startsWith('~') && home()) q = home() + q.slice(1);
    const cut = Math.max(q.lastIndexOf('/'), q.lastIndexOf('\\'));
    return { dir: q.slice(0, cut + 1), rest: q.slice(cut + 1).toLowerCase() };
  });
  createEffect(
    on(
      () => (browsing() ? typed().dir : ''),
      (dir) => {
        if (!dir) return;
        const want = dir;
        api<FolderList>('/folders?path=' + encodeURIComponent(dir)).then(
          (l) => typed().dir === want && setListing(l),
          () => typed().dir === want && setListing(undefined),
        );
      },
    ),
  );
  const openFolder = (path: string) => setQuery(path.endsWith(sep()) ? path : path + sep());
  const startIn = (path: string) => {
    void api('/projects', { method: 'POST', json: { path } })
      .then(() => loadProjects())
      .catch(() => undefined);
    startNew(path, provider());
  };
  const folderItems = (): PaletteItem[] => {
    const l = listing();
    const section = t('palette.folders');
    if (!l) return [];
    const out: PaletteItem[] = [];
    const rest = typed().rest;
    if (!rest) out.push({ id: 'f:here', section, label: t('palette.startHere'), detail: l.path, icon: 'plus', run: () => startIn(l.path) });
    if (l.parent && !rest) out.push({ id: 'f:up', section, label: t('palette.parent'), detail: l.parent, icon: 'folder', keepOpen: true, run: () => openFolder(l.parent ?? '') });
    for (const d of l.dirs) {
      if (rest && !d.name.toLowerCase().includes(rest)) continue;
      out.push({ id: 'f:' + d.path, section, label: d.name, detail: d.path, icon: 'folder', keepOpen: true, run: () => openFolder(d.path) });
    }
    if (!rest) out.push(...cloudItems());
    for (const r of l.roots ?? []) {
      if (!rest) out.push({ id: 'r:' + r.path, section: t('palette.drives'), label: r.name, detail: r.path, icon: 'folder', keepOpen: true, run: () => openFolder(r.path) });
    }
    return out;
  };

  onMount(() => {
    listPlugins().then(setPlugins, () => setPlugins([]));
    void loadMany(25);
    if (props.mode.mode === 'project') void loadSessions(props.mode.path);
    if (props.mode.mode === 'new') void api<FolderList>('/folders').then((l) => (setHome(l.home), setClouds(l.clouds ?? [])), () => undefined);
  });

  const items = createMemo((): PaletteItem[] => {
    const m = props.mode;
    if (m.mode === 'new') {
      if (browsing()) return folderItems();
      const recent: PaletteItem[] = (projects() ?? []).map((p) => ({ id: 'n:' + p.path, section: t('palette.recentFolders'), label: p.name, detail: p.path, icon: 'folder', run: () => startNew(p.path, provider()) }));
      const browse: PaletteItem = { id: 'n:browse', section: t('palette.computer'), label: t('palette.browse'), detail: t('palette.browseDetail'), icon: 'search', keepOpen: true, run: () => home() && openFolder(home()) };
      return [...recent, ...cloudItems(), browse];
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
      ...usageItems(),
      ...plugins()
        .filter((p) => p.enabled && (p.status === 'ready' || p.status === 'running' || p.status === 'starting'))
        .map((p): PaletteItem => ({ id: 'plg:' + p.name, section: t('palette.plugins'), label: t('palette.openPlugin', { name: p.displayName || p.name }), detail: p.description, icon: 'panel', run: () => openDialog({ kind: 'plugin', name: p.name, title: p.displayName || p.name }) })),
      ...sessionItems(searching ? allSessions() : recentSessions(6), searching ? t('common.sessions') : t('common.recentSessions'), selectSession),
      ...projectItems(projects() ?? []),
    ];
  });
  const ranking = createMemo(() => (browsing() ? items() : rank(items(), query())));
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
    if (!item.keepOpen) closePalette();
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
