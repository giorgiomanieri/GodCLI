import { createEffect, createMemo, createSignal, For, Show } from 'solid-js';

import { hasSessions, loadMany, loadSessions, projects, projectsError, sessionsOf } from '@/catalog';
import { ago } from '@/format';
import { openAgents } from '@/dialogs';
import { fuzzy } from '@/fuzzy';
import { Icon, Logo } from '@/icons';
import { expandProject, goHome, isExpanded, logout, openPalette, selectSession, session, setHelp, startNew, toggleSidebar } from '@/store';
import { attentionFor } from '@/terminals';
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
          <span class="needs" title="Ti serve una risposta" />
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
          aria-label={'Nuova sessione in ' + props.project.name}
          title="Nuova sessione in questa cartella"
          aria-expanded={choosing()}
          onClick={() => setChoosing(!choosing())}
        >
          <Icon name="plus" size={15} />
        </button>
      </div>
      <Show when={choosing()}>
        <div class="pick-provider" role="group" aria-label={'Nuova sessione in ' + props.project.name + ' con'}>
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
                  <span class="ts-title">Nuova sessione</span>
                </div>
              </li>
            )}
          </Show>
          <Show when={!loaded()}>
            <li class="tree-note">Carico…</li>
          </Show>
          <Show when={loaded() && !list().length && !draft()}>
            <li class="tree-note">Nessuna sessione</li>
          </Show>
          <For each={visible()}>{(s) => <SessionRow session={s} />}</For>
          <Show when={!props.matches && !showAll() && list().length > LIMIT}>
            <li>
              <button class="tree-more" onClick={() => setShowAll(true)}>
                Mostra altre {list().length - LIMIT}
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
        <button class="brand" onClick={goHome} title="Schermata iniziale">
          <Logo size={22} />
          <span>GodCLI</span>
        </button>
        <button class="icon-btn" onClick={toggleSidebar} aria-label="Nascondi progetti e sessioni" title="Nascondi (Ctrl+B)">
          <Icon name="sidebar" size={17} />
        </button>
      </div>
      <div class="side-actions">
        <button class="btn primary block new-btn" onClick={() => openPalette({ mode: 'new' })}>
          <Icon name="plus" />
          <span class="grow">Nuova sessione</span>
          <Kbd keys="Ctrl+N" />
        </button>
        <label class="search-box">
          <Icon name="search" size={15} />
          <input
            type="search"
            placeholder="Filtra progetti e sessioni"
            aria-label="Filtra progetti e sessioni"
            value={query()}
            onInput={(e) => setQuery(e.currentTarget.value)}
            onKeyDown={(e) => e.key === 'Escape' && query() && (e.preventDefault(), setQuery(''))}
          />
        </label>
      </div>
      <nav class="tree" aria-label="Progetti e sessioni">
        <div class="tree-label">Progetti</div>
        <Show when={projects()} fallback={<p class="tree-note">Cerco i progetti…</p>}>
          <Show when={projectsError()}>
            <p class="tree-note error">{projectsError()}</p>
          </Show>
          <Show when={rows().length} fallback={<p class="tree-note">{query().trim() ? 'Nessun risultato per “' + query().trim() + '”' : 'Nessun progetto trovato'}</p>}>
            <ul>
              <For each={rows()}>{(r) => <ProjectRow project={r.project} matches={r.matches} />}</For>
            </ul>
          </Show>
        </Show>
      </nav>
      <div class="side-foot">
        <button class="foot-btn" onClick={() => openPalette({ mode: 'all' })} title="Cerca sessioni, progetti e comandi">
          <Icon name="command" size={15} />
          <span class="grow">Comandi</span>
          <Kbd keys="Ctrl+K" />
        </button>
        <button class="icon-btn" onClick={openAgents} aria-label="Agenti e modelli" title="Agenti: versioni, aggiornamenti e modelli">
          <Icon name="settings" size={17} />
        </button>
        <button class="icon-btn" onClick={() => setHelp(true)} aria-label="Scorciatoie da tastiera" title="Scorciatoie da tastiera (?)">
          <Icon name="keyboard" size={17} />
        </button>
        <button class="icon-btn" onClick={() => void logout()} aria-label="Esci" title="Esci">
          <Icon name="logout" size={17} />
        </button>
      </div>
    </aside>
  );
}
