import { createEffect, createMemo, createSignal, For, Show } from 'solid-js';

import { hasSessions, loadMany, loadSessions, projects, projectsError, sessionsOf } from '@/catalog';
import { ago } from '@/format';
import { openArchived, openRemote, openSettings, requestDelete } from '@/dialogs';
import { fuzzy } from '@/fuzzy';
import { t } from '@/i18n';
import { Icon, Logo } from '@/icons';
import { LanguageMenu } from '@/LanguageMenu';
import { createRowMenu, InlineEdit, RowMenuList, type MenuEntry } from '@/RowMenu';
import { sessionOfHit, useSearch } from '@/search';
import { archiveProject, archiveSession, copySessionId, pinProject, pinSession, renameProject, renameSession } from '@/sessionActions';
import { Snippet } from '@/Snippet';
import { expandProject, goHome, isExpanded, logout, openPalette, selectSession, session, setHelp, startNew, toggleSidebar } from '@/store';
import { attentionFor } from '@/terminals';
import { UpdateNotice } from '@/UpdateNotice';
import { PROVIDERS, providerLabel, type Project, type SearchHit, type Session } from '@/types';
import { Kbd, ProviderDot } from '@/ui';

const LIMIT = 8;

function PinMark() {
  return (
    <span class="pin-mark" role="img" aria-label={t('sessions.pinned')} title={t('sessions.pinned')}>
      <Icon name="pin" size={12} />
    </span>
  );
}

function SessionRow(props: { session: Session }) {
  const menu = createRowMenu();
  const [renaming, setRenaming] = createSignal(false);
  const s = () => props.session;
  const name = () => s().title || s().id.slice(0, 8);
  const active = () => {
    const cur = session();
    return !!cur && cur.id === s().id && cur.provider === s().provider;
  };
  const entries = (): MenuEntry[] => [
    { icon: 'edit', label: t('sessions.rename'), run: () => setRenaming(true) },
    { icon: 'pin', label: s().pinned ? t('sessions.unpin') : t('sessions.pin'), run: () => void pinSession(s(), !s().pinned) },
    { icon: 'archive', label: t('sessions.archive'), run: () => void archiveSession(s(), true) },
    { icon: 'copy', label: t('sessions.copyId'), run: () => void copySessionId(s()) },
    { icon: 'trash', label: t('sessions.delete'), danger: true, separator: true, run: () => requestDelete(s()) },
  ];
  const commit = (value: string) => {
    setRenaming(false);
    if (value.trim() !== (s().customTitle || s().title).trim()) void renameSession(s(), value);
  };
  return (
    <li>
      <div class="sess-row" ref={menu.pop.root} onContextMenu={menu.atPointer}>
        <Show
          when={!renaming()}
          fallback={
            <div class="tree-edit">
              <InlineEdit value={s().customTitle || s().title} label={t('sessions.renameField')} onCommit={commit} onCancel={() => setRenaming(false)} />
            </div>
          }
        >
          <button
            class="tree-session"
            classList={{ active: active() }}
            aria-current={active() ? 'page' : undefined}
            onClick={() => selectSession(s())}
            title={s().title}
          >
            <ProviderDot provider={s().provider} />
            <Show when={s().pinned}>
              <PinMark />
            </Show>
            <span class="ts-title">{name()}</span>
            <Show when={attentionFor(s().provider, s().id)}>
              <span class="needs" title={t('sidebar.needsReply')} />
            </Show>
            <span class="ts-ago">{ago(s().lastActivity)}</span>
          </button>
          <button
            type="button"
            class="icon-btn row-action"
            ref={menu.pop.trigger}
            aria-haspopup="menu"
            aria-expanded={menu.pop.open()}
            aria-label={t('sessions.more', { name: name() })}
            title={t('sessions.menuAria')}
            onClick={menu.fromButton}
          >
            <Icon name="more" size={15} />
          </button>
        </Show>
        <RowMenuList menu={menu} entries={entries()} label={t('sessions.menuAria')} />
      </div>
    </li>
  );
}

/** A project and, when open (or matching the filter), its sessions. */
function ProjectRow(props: { project: Project; matches?: Session[] }) {
  const [choosing, setChoosing] = createSignal(false);
  const [showAll, setShowAll] = createSignal(false);
  const [renaming, setRenaming] = createSignal(false);
  const menu = createRowMenu();
  const path = () => props.project.path;
  const open = () => props.matches !== undefined || isExpanded(path());
  createEffect(() => open() && props.matches === undefined && void loadSessions(path()));
  const list = () => props.matches ?? sessionsOf(path());
  const loaded = () => props.matches !== undefined || hasSessions(path());
  const visible = () => (showAll() || props.matches ? list() : list().slice(0, LIMIT));
  const draft = () => {
    const s = session();
    return s && !s.id && s.cwd === path() ? s : undefined;
  };
  const entries = (): MenuEntry[] => [
    { icon: 'edit', label: t('sessions.rename'), run: () => setRenaming(true) },
    { icon: 'pin', label: props.project.pinned ? t('sessions.unpin') : t('sessions.pin'), run: () => void pinProject(props.project, !props.project.pinned) },
    { icon: 'archive', label: t('sessions.archive'), run: () => void archiveProject(props.project) },
  ];
  const commit = (value: string) => {
    setRenaming(false);
    if (value.trim() !== props.project.name.trim()) void renameProject(props.project, value);
  };
  return (
    <li class="tree-project">
      <div class="tree-row" ref={menu.pop.root} onContextMenu={menu.atPointer}>
        <Show
          when={!renaming()}
          fallback={
            <div class="tree-edit project">
              <InlineEdit value={props.project.name} label={t('projects.renameField')} onCommit={commit} onCancel={() => setRenaming(false)} />
            </div>
          }
        >
          <button class="tree-head" aria-expanded={open()} onClick={() => expandProject(path(), !isExpanded(path()))} title={path()}>
            <Icon name="chevron" size={14} class="chev" />
            <Icon name="folder" size={15} class="folder" />
            <span class="tree-name">{props.project.name}</span>
            <Show when={props.project.pinned}>
              <PinMark />
            </Show>
            <span class="count">{props.project.sessionCount}</span>
          </button>
          <button
            class="icon-btn row-action"
            aria-label={t('sidebar.newIn', { name: props.project.name })}
            title={t('common.newInFolder')}
            aria-expanded={choosing()}
            onClick={() => setChoosing(!choosing())}
          >
            <Icon name="plus" size={15} />
          </button>
          <button
            type="button"
            class="icon-btn row-action"
            ref={menu.pop.trigger}
            aria-haspopup="menu"
            aria-expanded={menu.pop.open()}
            aria-label={t('projects.more', { name: props.project.name })}
            title={t('sessions.menuAria')}
            onClick={menu.fromButton}
          >
            <Icon name="more" size={15} />
          </button>
        </Show>
        <RowMenuList menu={menu} entries={entries()} label={t('sessions.menuAria')} />
      </div>
      <Show when={choosing()}>
        <div class="pick-provider" role="group" aria-label={t('sidebar.newInWith', { name: props.project.name })}>
          <For each={PROVIDERS}>
            {(p) => (
              <button
                class="btn"
                onClick={() => {
                  setChoosing(false);
                  startNew(path(), p);
                }}
              >
                <ProviderDot provider={p} /> {providerLabel[p]}
              </button>
            )}
          </For>
        </div>
      </Show>
      <Show when={open()}>
        <ul class="tree-sessions">
          <Show when={draft()}>
            {(d) => (
              <li>
                <div class="tree-session active" aria-current="page">
                  <ProviderDot provider={d().provider} />
                  <span class="ts-title">{t('common.newSession')}</span>
                </div>
              </li>
            )}
          </Show>
          <Show when={!loaded()}>
            <li class="tree-note">{t('common.loading')}</li>
          </Show>
          <Show when={loaded() && !list().length && !draft()}>
            <li class="tree-note">{t('sidebar.noSessions')}</li>
          </Show>
          <For each={visible()}>{(s) => <SessionRow session={s} />}</For>
          <Show when={!props.matches && !showAll() && list().length > LIMIT}>
            <li>
              <button class="tree-more" onClick={() => setShowAll(true)}>
                {t('sidebar.showMore', { count: list().length - LIMIT })}
              </button>
            </li>
          </Show>
        </ul>
      </Show>
    </li>
  );
}

/** A match in the text of a conversation: title, project, when, and the words around the match. */
function HitRow(props: { hit: SearchHit }) {
  const h = () => props.hit;
  return (
    <li>
      <button class="tree-hit" onClick={() => selectSession(sessionOfHit(h()))} title={h().cwd}>
        <ProviderDot provider={h().provider} />
        <span class="hit-main">
          <span class="hit-title">{h().title || h().id.slice(0, 8)}</span>
          <span class="hit-meta">
            {h().projectName} · {ago(h().lastActivity)}
            <Show when={h().archived}> · {t('archive.tag')}</Show>
          </span>
          <Show when={h().snippet}>
            <span class="hit-snippet">
              <Snippet text={h().snippet} />
            </span>
          </Show>
        </span>
      </button>
    </li>
  );
}

/** Where to work: the primary action, a filter, and projects with their sessions. */
export function Sidebar() {
  const [query, setQuery] = createSignal('');
  createEffect(() => query().trim() && void loadMany(30));
  const search = useSearch(query);
  const rows = createMemo(() => {
    const q = query().trim();
    const list = projects() ?? [];
    if (!q) return list.map((project) => ({ project, matches: undefined as Session[] | undefined }));
    return list.flatMap((project) => {
      const byName = fuzzy(q, project.name) !== null;
      const found = sessionsOf(project.path).filter((s) => fuzzy(q, s.title || s.id) !== null);
      if (!byName && !found.length) return [];
      return [{ project, matches: found.length ? found : byName ? undefined : found }];
    });
  });
  const nothing = () => !rows().length && !search.results().length && !search.loading() && !search.indexing();
  return (
    <aside class="sidebar">
      <div class="side-top">
        <button class="brand" onClick={goHome} title={t('sidebar.home')}>
          <Logo size={22} />
          <span>GodCLI</span>
        </button>
        <button class="icon-btn" onClick={toggleSidebar} aria-label={t('sidebar.hide')} title={t('sidebar.hideTitle')}>
          <Icon name="sidebar" size={17} />
        </button>
      </div>
      <div class="side-actions">
        <button class="btn primary block new-btn" onClick={() => openPalette({ mode: 'new' })}>
          <Icon name="plus" />
          <span class="grow">{t('common.newSession')}</span>
          <Kbd keys="Ctrl+N" />
        </button>
        <label class="search-box">
          <Icon name="search" size={15} />
          <input
            type="search"
            placeholder={t('sidebar.filter')}
            aria-label={t('sidebar.filter')}
            value={query()}
            onInput={(e) => setQuery(e.currentTarget.value)}
            onKeyDown={(e) => e.key === 'Escape' && query() && (e.preventDefault(), setQuery(''))}
          />
        </label>
      </div>
      <nav class="tree" aria-label={t('sidebar.treeAria')}>
        <div class="tree-label">{t('common.projects')}</div>
        <Show when={projects()} fallback={<p class="tree-note">{t('sidebar.finding')}</p>}>
          <Show when={projectsError()}>
            <p class="tree-note error">{projectsError()}</p>
          </Show>
          <Show when={rows().length} fallback={<p class="tree-note">{query().trim() ? (nothing() ? t('sidebar.noMatch', { query: query().trim() }) : '') : t('sidebar.noProjects')}</p>}>
            <ul>
              <For each={rows()}>{(r) => <ProjectRow project={r.project} matches={r.matches} />}</For>
            </ul>
          </Show>
          <Show when={!query().trim()}>
            <button type="button" class="tree-archived" onClick={openArchived}>
              <Icon name="archive" size={15} />
              <span>{t('archive.title')}</span>
            </button>
          </Show>
        </Show>
        <Show when={search.active()}>
          <div class="tree-label search-label">{t('search.section')}</div>
          <Show when={search.indexing()}>
            <p class="tree-note" role="status">
              {t('search.indexing')}
            </p>
          </Show>
          <Show when={search.failed()}>
            <p class="tree-note error">{t('search.failed')}</p>
          </Show>
          <Show when={search.loading() && !search.results().length}>
            <p class="tree-note">{t('common.loading')}</p>
          </Show>
          <Show when={!search.loading() && !search.failed() && !search.indexing() && !search.results().length}>
            <p class="tree-note">{t('search.none')}</p>
          </Show>
          <ul class="search-hits">
            <For each={search.results()}>{(h) => <HitRow hit={h} />}</For>
          </ul>
        </Show>
      </nav>
      <UpdateNotice />
      <div class="side-foot">
        <button class="foot-btn" onClick={() => openPalette({ mode: 'all' })} title={t('sidebar.commandsTitle')}>
          <Icon name="command" size={15} />
          <span class="grow">{t('common.commands')}</span>
          <Kbd keys="Ctrl+K" />
        </button>
        <button class="icon-btn" onClick={() => openSettings()} aria-label={t('settings.title')} title={t('sidebar.settingsTitle')} aria-keyshortcuts="Control+Comma">
          <Icon name="settings" size={17} />
        </button>
        <button class="icon-btn" onClick={openRemote} aria-label={t('remote.title')} title={t('sidebar.remoteTitle')}>
          <Icon name="phone" size={17} />
        </button>
        <button class="icon-btn" onClick={() => setHelp(true)} aria-label={t('common.shortcuts')} title={t('sidebar.shortcutsTitle')}>
          <Icon name="keyboard" size={17} />
        </button>
        <LanguageMenu />
        <button class="icon-btn" onClick={() => void logout()} aria-label={t('sidebar.logout')} title={t('sidebar.logout')}>
          <Icon name="logout" size={17} />
        </button>
      </div>
    </aside>
  );
}
