import { createEffect, createMemo, createSignal, For, Show } from 'solid-js';

import { hasSessions, loadMany, loadSessions, projects, projectsError, sessionsOf } from '@/catalog';
import { ago } from '@/format';
import { openAgents, openRemote } from '@/dialogs';
import { fuzzy } from '@/fuzzy';
import { t } from '@/i18n';
import { Icon, Logo } from '@/icons';
import { LanguageMenu } from '@/LanguageMenu';
import { expandProject, goHome, isExpanded, logout, openPalette, selectSession, session, setHelp, startNew, toggleSidebar } from '@/store';
import { attentionFor } from '@/terminals';
import { UpdateNotice } from '@/UpdateNotice';
import { PROVIDERS, providerLabel, type Project, type Session } from '@/types';
import { Kbd, ProviderDot } from '@/ui';

const LIMIT = 8;

function SessionRow(props: { session: Session }) {
  const active = () => {
    const s = session();
    return !!s && s.id === props.session.id && s.provider === props.session.provider;
  };
  return (
    <li>
      <button
        class="tree-session"
        classList={{ active: active() }}
        aria-current={active() ? 'page' : undefined}
        onClick={() => selectSession(props.session)}
        title={props.session.title}
      >
        <ProviderDot provider={props.session.provider} />
        <span class="ts-title">{props.session.title || props.session.id.slice(0, 8)}</span>
        <Show when={attentionFor(props.session.provider, props.session.id)}>
          <span class="needs" title={t('sidebar.needsReply')} />
        </Show>
        <span class="ts-ago">{ago(props.session.lastActivity)}</span>
      </button>
    </li>
  );
}

/** A project and, when open (or matching the filter), its sessions. */
function ProjectRow(props: { project: Project; matches?: Session[] }) {
  const [choosing, setChoosing] = createSignal(false);
  const [showAll, setShowAll] = createSignal(false);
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
  return (
    <li class="tree-project">
      <div class="tree-row">
        <button class="tree-head" aria-expanded={open()} onClick={() => expandProject(path(), !isExpanded(path()))} title={path()}>
          <Icon name="chevron" size={14} class="chev" />
          <Icon name="folder" size={15} class="folder" />
          <span class="tree-name">{props.project.name}</span>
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

/** Where to work: the primary action, a filter, and projects with their sessions. */
export function Sidebar() {
  const [query, setQuery] = createSignal('');
  createEffect(() => query().trim() && void loadMany(30));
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
          <Show when={rows().length} fallback={<p class="tree-note">{query().trim() ? t('sidebar.noMatch', { query: query().trim() }) : t('sidebar.noProjects')}</p>}>
            <ul>
              <For each={rows()}>{(r) => <ProjectRow project={r.project} matches={r.matches} />}</For>
            </ul>
          </Show>
        </Show>
      </nav>
      <UpdateNotice />
      <div class="side-foot">
        <button class="foot-btn" onClick={() => openPalette({ mode: 'all' })} title={t('sidebar.commandsTitle')}>
          <Icon name="command" size={15} />
          <span class="grow">{t('common.commands')}</span>
          <Kbd keys="Ctrl+K" />
        </button>
        <button class="icon-btn" onClick={openAgents} aria-label={t('common.agentsAndModels')} title={t('sidebar.agentsTitle')}>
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
