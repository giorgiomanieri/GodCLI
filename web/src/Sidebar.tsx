import { createEffect, createMemo, createSignal, For, on, onCleanup, onMount, Show } from 'solid-js';

import { byPinnedRecent, hasSessions, loadMany, loadSessions, projects, projectsError, refreshCatalog, sessionsOf } from '@/catalog';
import { ApiError } from '@/api';
import { CloudMark } from '@/CloudMark';
import { cloudRunsOf, openCloudRuns } from '@/cloudRuns';
import { CloudRunsHost } from '@/CloudRunsDialog';
import { ago } from '@/format';
import { openArchived, openContext, openDialog, openSettings, requestDelete } from '@/dialogs';
import { fuzzy } from '@/fuzzy';
import { t } from '@/i18n';
import { Icon, Logo } from '@/icons';
import { createRowMenu, InlineEdit, RowMenuList, type MenuEntry } from '@/RowMenu';
import { sessionOfHit, useSearch } from '@/search';
import { archiveProject, archiveSession, copyProjectPath, copySessionId, pinProject, pinSession, renameProject, renameSession, showNotice } from '@/sessionActions';
import { errorText } from '@/format';
import { isMainSession, setMainSession, useMainSessions } from '@/mainSession';
import { isShared, loadShare, outsideCloud, setProjectShared } from '@/share';
import { Snippet } from '@/Snippet';
import { expandProject, goHome, isExpanded, openPalette, selectSession, session, setView, startChoosing, toggleSidebar } from '@/store';
import { UpdateNotice } from '@/UpdateNotice';
import { WorktreesHost } from '@/WorktreesDialog';
import { askChoice } from '@/WorkspaceDialogs';
import { openWorktrees } from '@/worktreesApi';
import { AccountMenus } from '@/AccountSwitch';
import { AgentBadge } from '@/AgentBadge';
import { providerLabel, type Project, type SearchHit, type Session } from '@/types';
import { activeTab } from '@/tabs';
import { Kbd, ProviderDot } from '@/ui';
import { useEvent } from '@/events';
import { hasSubagentAtWork, watchSubagents } from '@/subagentBusy';
import { loadRowIcons, pickRowIcon, projectIconKey, reloadRowIcons, rowIcon, sessionIconKey } from '@/rowIcons';
import { RowIconPickerHost } from '@/RowIconPicker';
import {
  buildTree,
  clearSelection,
  collapsed,
  isRunning,
  isProjectSelected,
  isSelected,
  keyOf,
  mainOf,
  parentOf,
  projectColor,
  projectSort,
  projectStatus,
  runningSessions,
  selectAll,
  selecting,
  selectMode,
  selectOnlyProject,
  selectProjectRange,
  selectRange,
  sessionStatus,
  setAnchor,
  setProjectSort,
  setSidebarFilter,
  sidebarFilter,
  sortProjects,
  startNested,
  startSelecting,
  toggleCollapsed,
  toggleProjectSelected,
  toggleSelected,
  unnestSession,
  useLiveActivity,
  worktreesOf,
  type SidebarFilter,
  type TreeRow,
  loadSidebarState,
} from '@/sidebarState';
import {
  canDropOn,
  ColorPicker,
  colorValue,
  dragging,
  DRAG_TYPE,
  NestPicker,
  nestOrNotify,
  openNestPicker,
  orderedOnScreen,
  ProjectStatusDot,
  projectsInOrder,
  registerProjectRow,
  registerRow,
  ResizeHandle,
  rowSession,
  BulkDeleteHost,
  selectionCount,
  selectionEntries,
  setDragging,
  StarButton,
  StatusDot,
  WorktreeBadge,
} from '@/sidebarParts';

const LIMIT = 8;

type Row = { project: Project; matches?: Session[]; worktrees: string[]; only?: (s: Session) => boolean };

/** Indent of one nesting level, in pixels. */
const NEST_STEP = 18;

/**
 * One session: a click opens it (Ctrl/Cmd+click and Shift+click select instead), the star
 * makes it a favourite, a drop of another row nests that one here.
 */
function SessionRow(props: { row: TreeRow; project: string; candidates: () => Session[] }) {
  const menu = createRowMenu();
  const [renaming, setRenaming] = createSignal(false);
  const [over, setOver] = createSignal(false);
  const s = () => props.row.session;
  const key = () => keyOf(s());
  const update = registerRow(s);
  createEffect(() => (s(), update()));
  const name = () => s().title || s().id.slice(0, 8);
  const nested = () => parentOf().has(key());
  const open = () => !collapsed().has(key());
  const active = () => {
    const cur = session();
    return !!cur && cur.id === s().id && cur.provider === s().provider;
  };
  const claude = () => s().provider === 'claude';
  const isMain = () => isMainSession(s().provider, s().id);
  const toggleMain = async () => {
    const on = !isMain();
    try {
      await setMainSession(s().provider, s().id, on);
      showNotice(on ? t('main.done', { name: name() }) : t('main.undone'));
    } catch (e) {
      showNotice(t('sessions.failed', { message: errorText(e) }), 'error');
    }
  };
  // A row among several chosen: its menu acts on the whole selection.
  const entries = (): MenuEntry[] => (isSelected(s()) && selectionCount() > 1 ? selectionEntries() : rowEntries());
  const rowEntries = (): MenuEntry[] => [
    { icon: 'chat', label: t('sidebar.session.open'), run: () => selectSession(s()) },
    { icon: 'edit', label: t('sessions.rename'), run: () => setRenaming(true) },
    { icon: 'file', label: t('ctx.menu'), run: () => openContext(s().cwd, s().customTitle || s().title) },
    { icon: 'pin', label: s().pinned ? t('tabs.unpin') : t('tabs.pin'), run: () => void pinSession(s(), !s().pinned) },
    { icon: 'edit', label: t('rowIcon.menu'), run: () => pickRowIcon(sessionIconKey(s().provider, s().id), name()) },
    { icon: 'shield', label: isMain() ? t('main.unset') : t('main.set'), run: () => void toggleMain() },
    // As in CodeCLI, for Claude only: the session opens on its terminal.
    ...(claude()
      ? ([
          {
            icon: 'terminal',
            label: t('sidebar.session.terminal'),
            run: () => {
              selectSession(s());
              setView('terminal');
            },
          },
          { icon: 'nest', label: t('sidebar.session.nested'), run: () => startNested(s()) },
        ] as MenuEntry[])
      : []),
    { icon: 'nest', label: t('sidebar.nest.under'), separator: true, run: () => openNestPicker(s(), props.candidates()) },
    ...(nested() ? [{ icon: 'nest', label: t('sidebar.nest.remove'), run: () => void unnestSession(s()).catch((e) => showNotice(t('sessions.failed', { message: errorText(e) }), 'error')) } as MenuEntry] : []),
    { icon: 'checkSquare', label: t('sidebar.select.start'), run: () => startSelecting(s()) },
    { icon: 'trash', label: t('sessions.archive'), run: () => void archiveSession(s(), true) },
    { icon: 'copy', label: t('sessions.copyId'), run: () => void copySessionId(s()) },
    { icon: 'trash', label: t('sessions.delete'), danger: true, separator: true, run: () => requestDelete(s()) },
  ];
  const commit = (value: string) => {
    setRenaming(false);
    if (value.trim() !== (s().customTitle || s().title).trim()) void renameSession(s(), value);
  };
  const onClick = (e: MouseEvent) => {
    if (e.ctrlKey || e.metaKey) {
      e.preventDefault();
      toggleSelected(s());
    } else if (e.shiftKey) {
      e.preventDefault();
      selectRange(s(), orderedOnScreen(), session());
    } else if (selectMode()) toggleSelected(s());
    else {
      // A plain click opens the session and lets go of what was chosen.
      if (selecting()) clearSelection();
      // The session opened is where a later Shift+click range starts.
      setAnchor(s());
      selectSession(s());
    }
  };
  const depth = () => props.row.depth;
  return (
    <li>
      <div
        class="sess-row"
        classList={{ waiting: sessionStatus(s()) === 'waiting', selected: isSelected(s()), nested: depth() > 0, 'drop-over': over(), dragged: dragging() === key() }}
        style={{ '--depth': depth(), '--nest-step': NEST_STEP + 'px', '--indent': depth() * NEST_STEP + 'px' }}
        data-sess-key={key()}
        ref={menu.pop.root}
        onContextMenu={menu.atPointer}
        draggable={!renaming()}
        onDragStart={(e) => {
          e.dataTransfer?.setData(DRAG_TYPE, key());
          e.dataTransfer?.setData('text/plain', name());
          if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move';
          setDragging(key());
        }}
        onDragEnd={() => setDragging('')}
        onDragOver={(e) => {
          if (!canDropOn(key())) return;
          e.preventDefault();
          if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          const from = rowSession(e.dataTransfer?.getData(DRAG_TYPE) || dragging());
          setDragging('');
          if (from && keyOf(from) !== key()) void nestOrNotify(from, s());
        }}
        title={over() ? t('sidebar.nest.dropHere') : undefined}
      >
        <Show
          when={!renaming()}
          fallback={
            <div class="tree-edit">
              <InlineEdit value={s().customTitle || s().title} label={t('sessions.renameField')} onCommit={commit} onCancel={() => setRenaming(false)} />
            </div>
          }
        >
          <Show when={props.row.children}>
            <button
              type="button"
              class="nest-toggle"
              aria-expanded={open()}
              aria-label={open() ? t('sidebar.nest.collapse', { count: props.row.children }) : t('sidebar.nest.expand', { count: props.row.children })}
              title={open() ? t('sidebar.nest.collapse', { count: props.row.children }) : t('sidebar.nest.expand', { count: props.row.children })}
              onClick={() => toggleCollapsed(key())}
            >
              <Icon name="chevron" size={12} />
            </button>
          </Show>
          <button
            class="tree-session"
            classList={{ active: active() }}
            aria-current={active() ? 'page' : undefined}
            aria-pressed={selecting() ? isSelected(s()) : undefined}
            onMouseDown={(e) => e.shiftKey && e.preventDefault()}
            onClick={onClick}
            onDblClick={(e) => {
              // A double click renames in place (the first click already opened the session).
              if (selectMode() || e.ctrlKey || e.metaKey || e.shiftKey) return;
              e.preventDefault();
              setRenaming(true);
            }}
            title={`${s().title} · ${providerLabel[s().provider]}`}
          >
            {/* One dot per row: the session's state (the agent's mark is beside the time). */}
            <span class="dot-slot">
              <StatusDot status={sessionStatus(s())} />
            </span>
            <span class="ts-kind" classList={{ sub: depth() > 0 }} aria-hidden="true">
              <Show when={rowIcon(sessionIconKey(s().provider, s().id))} fallback={<Icon name="chat" size={depth() > 0 ? 11 : 13} />}>
                {(ic) => <span class="row-emoji" classList={{ sub: depth() > 0 }}>{ic()}</span>}
              </Show>
            </span>
            <span class="ts-title">{name()}</span>
            <Show when={isMain()}>
              <span class="ts-subagent" role="img" aria-label={t('main.badge')} title={t('main.badge')}>
                <Icon name="shield" size={13} />
              </span>
            </Show>
            <Show when={hasSubagentAtWork(key())}>
              <span class="ts-subagent" role="img" aria-label={t('sidebar.subagentAtWork')} title={t('sidebar.subagentAtWork')}>
                <Icon name="bot" size={13} />
              </span>
            </Show>
            <Show when={s().cwd !== props.project}>
              <WorktreeBadge cwd={s().cwd} />
            </Show>
            <Show when={props.row.children && !open()}>
              <span class="nest-count" title={t('sidebar.nest.count', { count: props.row.children })}>
                {props.row.children}
              </span>
            </Show>
            {/* The session's agent, beside the time. */}
            <span class="ts-agent">
              <AgentBadge provider={s().provider} model={s().model} />
            </span>
            <span class="ts-ago">{ago(s().lastActivity)}</span>
          </button>
          <button
            type="button"
            class="icon-btn sess-pin-btn"
            classList={{ on: !!s().pinned }}
            aria-pressed={!!s().pinned}
            aria-label={(s().pinned ? t('tabs.unpin') : t('tabs.pin')) + ': ' + name()}
            title={s().pinned ? t('tabs.unpin') : t('tabs.pin')}
            onClick={(e) => {
              e.stopPropagation();
              void pinSession(s(), !s().pinned);
            }}
          >
            <Icon name="pin" size={13} />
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

/** A project and, when open (or matching the filter), its sessions, with those of its worktrees, as a tree. */
/**
 * only, from the Favourites and Running tabs, keeps the sessions it accepts (undefined: all);
 * there the project shows open until closed by hand, as in CodeCLI.
 */
function ProjectRow(props: { project: Project; matches?: Session[]; worktrees: string[]; filtered?: boolean; only?: (s: Session) => boolean }) {
  const [coloring, setColoring] = createSignal(false);
  const [showAll, setShowAll] = createSignal(false);
  const [renaming, setRenaming] = createSignal(false);
  const [dropTop, setDropTop] = createSignal(false);
  const [closedHere, setClosedHere] = createSignal(false);
  const menu = createRowMenu();
  const path = () => props.project.path;
  const updateOnScreen = registerProjectRow(() => props.project);
  createEffect(on(() => props.project, updateOnScreen, { defer: true }));
  const folders = () => [path(), ...props.worktrees];
  const open = () => props.matches !== undefined || (props.filtered ? !closedHere() : isExpanded(path()));
  const toggle = () => (props.filtered ? setClosedHere(!closedHere()) : expandProject(path(), !isExpanded(path())));
  createEffect(() => open() && props.matches === undefined && folders().forEach((f) => void loadSessions(f)));
  const all = createMemo(() => {
    if (props.matches) return props.matches;
    const list = !props.worktrees.length
      ? sessionsOf(path())
      : folders()
          .flatMap((f) => sessionsOf(f))
          .sort(byPinnedRecent);
    return props.only ? list.filter(props.only) : list;
  });
  const status = () => projectStatus(folders(), folders().flatMap((f) => sessionsOf(f)));
  /** Selection mode with every session of the project ticked (loaded first when needed). */
  const selectSessions = async () => {
    await Promise.all(folders().map((f) => loadSessions(f)));
    if (!props.filtered) expandProject(path(), true);
    else setClosedHere(false);
    selectAll(all());
  };
  const loaded = () => props.matches !== undefined || folders().every((f) => hasSessions(f));
  const tree = createMemo(() => buildTree(all(), collapsed()));
  /** The first LIMIT families; Mostra altre shows the rest. */
  const visible = createMemo(() => {
    const rows = tree();
    if (showAll() || props.matches) return rows;
    let roots = 0;
    return rows.filter((r) => (r.depth === 0 ? ++roots <= LIMIT : roots <= LIMIT));
  });
  const hiddenRoots = () => tree().filter((r) => r.depth === 0).length - LIMIT;
  const color = () => projectColor(path());
  const count = () => props.project.sessionCount + props.worktrees.reduce((n, w) => n + (projects()?.find((p) => p.path === w)?.sessionCount ?? 0), 0);
  const draft = () => {
    const s = session();
    return s && !s.id && folders().includes(s.cwd) ? s : undefined;
  };
  const entries = (): MenuEntry[] => (isProjectSelected(props.project) && selectionCount() > 1 ? selectionEntries() : projectEntries());
  /** Shares the project: one outside the cloud folder is copied there first, and goes on there. */
  const shareToCloud = async () => {
    // Outside the cloud the folder is copied: what git ignores (builds, node_modules) too?
    let all = false;
    if (outsideCloud(path())) {
      const a = await askChoice({ title: t('share.copyAllTitle'), text: t('share.copyAllText'), confirm: t('share.copyAllYes'), alt: t('share.copyAllNo'), icon: 'cloud' });
      if (!a) return;
      all = a === 'yes';
    }
    showNotice(t('share.copying'));
    return setProjectShared(path(), true, all).then(
      (st) => {
        if (st.path.toLowerCase() !== path().toLowerCase()) {
          refreshCatalog();
          showNotice(t('share.copied', { path: st.path }));
        } else showNotice(t('share.onNotice', { count: st.count }));
      },
      (e) =>
        showNotice(
          e instanceof ApiError && e.code === 'PROJECT_RUNNING' ? t('share.running') : e instanceof ApiError && e.code === 'COPY_FAILED' ? t('share.copyFailed', { error: e.message.replace(/^.*?: /, '') }) : errorText(e),
          'error',
        ),
    );
  };
  const projectEntries = (): MenuEntry[] => [
    { icon: 'plus', label: t('sidebar.project.newSession'), run: () => startChoosing(path()) },
    { icon: 'star', label: props.project.pinned ? t('sidebar.fav.remove') : t('sidebar.fav.add'), run: () => void pinProject(props.project, !props.project.pinned) },
    { icon: 'checkSquare', label: t('sidebar.project.selectThis'), run: () => (startSelecting(), !isProjectSelected(props.project) && toggleProjectSelected(props.project)) },
    { icon: 'checkSquare', label: t('sidebar.project.select'), run: () => void selectSessions() },
    { icon: 'copy', label: t('sidebar.project.copyPath'), run: () => void copyProjectPath(props.project) },
    { icon: 'edit', label: t('rowIcon.menu'), run: () => pickRowIcon(projectIconKey(path()), props.project.name) },
    { icon: 'file', label: t('ctx.menu'), run: () => openContext(path(), props.project.name) },
    {
      icon: 'cloud',
      label: isShared(path()) ? t('share.menuOff') : t('share.menuOn'),
      run: () => (isShared(path()) ? void setProjectShared(path(), false).then(() => showNotice(t('share.offNotice')), (e) => showNotice(errorText(e), 'error')) : void shareToCloud()),
    },
    // Shared before the copy existed, outside the cloud folder: its folder can still go there.
    ...(isShared(path()) && outsideCloud(path()) ? [{ icon: 'cloud', label: t('share.menuCopy'), run: () => void shareToCloud() } as MenuEntry] : []),
    { icon: 'branch', label: t('wt.menu'), run: () => openWorktrees(path(), props.project.name) },
    { icon: 'cloud', label: t('cr.menu'), run: () => openCloudRuns(path(), props.project.name) },
    { icon: 'palette', label: t('sidebar.color.menu'), run: () => setColoring(true) },
    { icon: 'edit', label: t('sessions.rename'), separator: true, run: () => setRenaming(true) },
    // CodeCLI's "Remove from list" hides the project (its files stay): GodCLI's archive, which the Archive dialog undoes.
    { icon: 'trash', label: t('sidebar.project.remove'), danger: true, run: () => void archiveProject(props.project) },
  ];
  const commit = (value: string) => {
    setRenaming(false);
    // An empty name goes back to the folder's own; any other asks whether the folder follows.
    if (value.trim() !== props.project.name.trim()) {
      if (value.trim()) openDialog({ kind: 'renameProject', project: props.project, name: value });
      else void renameProject(props.project, value);
    }
  };
  /** A nested session dropped on the project's row goes back to the top level. */
  const canUnnest = () => !!dragging() && parentOf().has(dragging()) && all().some((s) => keyOf(s) === dragging());
  return (
    <li class="tree-project" classList={{ colored: !!color(), 'proj-selected': isProjectSelected(props.project) }} style={{ '--proj-color': colorValue(color()) }}>
      <div
        class="tree-row"
        classList={{ 'drop-over': dropTop() }}
        ref={menu.pop.root}
        onContextMenu={menu.atPointer}
        onDragOver={(e) => {
          if (!canUnnest()) return;
          e.preventDefault();
          setDropTop(true);
        }}
        onDragLeave={() => setDropTop(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDropTop(false);
          const from = rowSession(e.dataTransfer?.getData(DRAG_TYPE) || dragging());
          setDragging('');
          if (from) void unnestSession(from).catch((err) => showNotice(t('sessions.failed', { message: errorText(err) }), 'error'));
        }}
        title={dropTop() ? t('sidebar.nest.dropTop') : undefined}
      >
        <Show
          when={!renaming()}
          fallback={
            <div class="tree-edit project">
              <InlineEdit value={props.project.name} label={t('projects.renameField')} onCommit={commit} onCancel={() => setRenaming(false)} />
            </div>
          }
        >
          <button
            class="tree-head"
            data-proj-path={path()}
            aria-expanded={open()}
            onMouseDown={(e) => e.shiftKey && e.preventDefault()}
            onDblClick={(e) => {
              // A double click opens or closes the project (the first click already chose it).
              if (e.ctrlKey || e.metaKey || e.shiftKey || selectMode()) return;
              e.preventDefault();
              toggle();
            }}
            onClick={(e) => {
              // Enter or Space on the row opens or closes it, as before.
              if (e.detail === 0) {
                toggle();
                return;
              }
              // A click chooses the project; Ctrl/Cmd+click adds or takes it away; Shift+click
              // chooses every project from the last one chosen to this one. The arrow opens it.
              if (e.ctrlKey || e.metaKey) {
                e.preventDefault();
                toggleProjectSelected(props.project);
                return;
              }
              if (e.shiftKey) {
                e.preventDefault();
                selectProjectRange(props.project, projectsInOrder(), session()?.cwd);
                return;
              }
              if (selectMode()) toggleProjectSelected(props.project);
              else selectOnlyProject(props.project);
            }}
            title={path()}
          >
            <span
              class="chev-hit"
              aria-hidden="true"
              onClick={(e) => {
                e.stopPropagation();
                toggle();
              }}
              onDblClick={(e) => e.stopPropagation()}
            >
              <Icon name="chevron" size={14} class="chev" />
            </span>
            <Show when={rowIcon(projectIconKey(path()))} fallback={<Icon name="folder" size={15} class="folder" />}>
              {(ic) => <span class="row-emoji folder">{ic()}</span>}
            </Show>
            <span class="tree-name">{props.project.name}</span>
            <CloudMark path={path()} />
            <Show when={!open()}>
              <ProjectStatusDot status={status()} />
            </Show>
            <span class="count">{props.only ? all().length : count()}</span>
          </button>
          <StarButton on={!!props.project.pinned} name={props.project.name} class="proj-fav" onToggle={() => void pinProject(props.project, !props.project.pinned)} />
          <button
            class="icon-btn row-action"
            aria-label={t('sidebar.newIn', { name: props.project.name })}
            title={t('common.newInFolder')}
            onClick={() => startChoosing(path())}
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
      <Show when={coloring()}>
        <ColorPicker path={path()} name={props.project.name} onDone={() => setColoring(false)} />
      </Show>
      <Show when={open()}>
        <ul class="tree-sessions">
          <Show when={draft()}>
            {(d) => (
              <li>
                <div class="tree-session active" aria-current="page">
                  <Show when={!activeTab()?.choose}>
                    <ProviderDot provider={d().provider} />
                  </Show>
                  <span class="ts-title">{t('common.newSession')}</span>
                </div>
              </li>
            )}
          </Show>
          <Show when={cloudRunsOf(path()) !== undefined && !props.matches}>
            <li class="tree-cloud" classList={{ live: !!cloudRunsOf(path()) }}>
              <button class="tree-session" onClick={() => openCloudRuns(path(), props.project.name)} title={cloudRunsOf(path()) ? t('cr.busy', { count: cloudRunsOf(path())! }) : t('cr.row')}>
                <Icon name="cloud" size={14} />
                <span class="ts-title">{t('cr.row')}</span>
                <Show when={cloudRunsOf(path())}>{(n) => <span class="count">{n()}</span>}</Show>
              </button>
            </li>
          </Show>
          <Show when={!loaded()}>
            <li class="tree-note">{t('common.loading')}</li>
          </Show>
          <Show when={loaded() && !all().length && !draft()}>
            <li class="tree-note">{t('sidebar.noSessions')}</li>
          </Show>
          <For each={visible()}>{(r) => <SessionRow row={r} project={path()} candidates={all} />}</For>
          <Show when={!props.matches && !showAll() && hiddenRoots() > 0}>
            <li>
              <button class="tree-more" onClick={() => setShowAll(true)}>
                {t('sidebar.showMore', { count: hiddenRoots() })}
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
  onMount(() => onCleanup(watchSubagents()));
  useEvent('catalog_changed', refreshCatalog);
  useEvent('session_replaced', () => {
    refreshCatalog();
    void loadSidebarState();
    void reloadRowIcons();
  });
  onMount(() => void loadRowIcons());
  useEvent('session_started', (e) => e.previousSessionId && void reloadRowIcons());
  const [query, setQuery] = createSignal('');
  createEffect(() => query().trim() && void loadMany(30));
  const search = useSearch(query);
  useLiveActivity();
  // The same row object while nothing of it changed, so <For> keeps the project's row (and
  // what it is doing: a rename, the agent picker) when the activity of a session moves.
  let lastRows = new Map<string, Row>();
  const stable = (list: Row[]): Row[] => {
    const next = new Map<string, Row>();
    const out = list.map((r) => {
      const old = lastRows.get(r.project.path);
      const same = old && old.project === r.project && old.only === r.only && old.matches === r.matches && old.worktrees.join('|') === r.worktrees.join('|');
      const row = same ? old : r;
      next.set(r.project.path, row);
      return row;
    });
    lastRows = next;
    return out;
  };
  const rows = createMemo((): Row[] => {
    const q = query().trim();
    const list = projects() ?? [];
    if (!q) {
      // A worktree of a listed project shows inside that project, not as a project of its own.
      const listed = new Set(list.map((p) => p.path));
      const all = sortProjects(list, projectSort())
        .filter((project) => !mainOf(project.path, listed))
        .map((project): Row => ({ project, matches: undefined, worktrees: worktreesOf(project.path).filter((w) => listed.has(w)) }));
      const has = (r: Row, folders: Set<string>) => [r.project.path, ...r.worktrees].some((f) => folders.has(f.toLowerCase()));
      switch (sidebarFilter()) {
        case 'favourites': {
          // Only projects are favourites now: a session is pinned among the tabs instead.
          return stable(all.filter((r) => r.project.pinned));
        }
        case 'running': {
          const folders = new Set(runningSessions().map((r) => r.cwd.toLowerCase()));
          return stable(all.filter((r) => has(r, folders)).map((r) => ({ ...r, only: isRunning })));
        }
        default:
          return stable(all);
      }
    }
    return list.flatMap((project) => {
      const byName = fuzzy(q, project.name) !== null;
      const found = sessionsOf(project.path).filter((s) => fuzzy(q, s.title || s.id) !== null);
      if (!byName && !found.length) return [];
      return [{ project, matches: found.length ? found : byName ? undefined : found, worktrees: [] as string[] }];
    });
  });
  let aside: HTMLElement | undefined;
  // Which projects share their sessions: at start, then now and then (another computer may share one).
  onMount(() => {
    void loadShare();
    const timer = setInterval(() => void loadShare(), 60_000);
    onCleanup(() => clearInterval(timer));
  });
  // Esc leaves the selection (when no dialog is over the page).
  onMount(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented || !selecting() || document.querySelector('[data-modal]')) return;
      e.preventDefault();
      clearSelection();
    };
    window.addEventListener('keydown', onKey);
    onCleanup(() => window.removeEventListener('keydown', onKey));
  });
  const nothing = () => !rows().length && !search.results().length && !search.loading() && !search.indexing();
  const running = () => runningSessions().length;
  const filtered = () => !query().trim() && sidebarFilter() !== 'all';
  useMainSessions();
  const sortMenu = createRowMenu();
  const sortEntries = (): MenuEntry[] => [
    { icon: 'clock', label: t('sidebar.sort.date'), checked: projectSort() === 'date', run: () => setProjectSort('date') },
    { icon: 'sortAZ', label: t('sidebar.sort.name'), checked: projectSort() === 'name', run: () => setProjectSort('name') },
  ];
  const empty = () => {
    if (query().trim()) return nothing() ? t('sidebar.noMatch', { query: query().trim() }) : '';
    if (sidebarFilter() === 'favourites') return t('sidebar.filters.noneFav');
    if (sidebarFilter() === 'running') return t('sidebar.filters.noneRunning');
    return t('sidebar.noProjects');
  };
  const TABS: { id: SidebarFilter; label: () => string }[] = [
    { id: 'all', label: () => t('sidebar.filters.all') },
    { id: 'favourites', label: () => t('sidebar.filters.favourites') },
    { id: 'running', label: () => t('sidebar.filters.running') },
  ];
  return (
    <aside class="sidebar" ref={aside}>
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
        <button class="btn primary block new-btn" onClick={() => startChoosing()}>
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
        <div class="side-filters" role="group" aria-label={t('sidebar.filters.aria')}>
          <For each={TABS}>
            {(tab) => (
              <button type="button" class="side-filter" aria-pressed={sidebarFilter() === tab.id} onClick={() => setSidebarFilter(tab.id)}>
                <span class="side-filter-label">{tab.label()}</span>
                <Show when={tab.id === 'running' && running() > 0}>
                  <span class="side-filter-count" aria-label={t('sidebar.filters.runningCount', { count: running() })}>
                    {running()}
                  </span>
                </Show>
              </button>
            )}
          </For>
        </div>
      </div>
      <BulkDeleteHost />
      <RowIconPickerHost />
      <nav class="tree" classList={{ selecting: selectMode() }} aria-label={t('sidebar.treeAria')}>
        <div class="tree-label tree-label-row" ref={sortMenu.pop.root}>
          <span>{t('common.projects')}</span>
          <button
            type="button"
            class="icon-btn sort-btn"
            ref={sortMenu.pop.trigger}
            aria-haspopup="menu"
            aria-expanded={sortMenu.pop.open()}
            aria-label={t('sidebar.sort.aria')}
            title={projectSort() === 'name' ? t('sidebar.sort.byName') : t('sidebar.sort.byDate')}
            onClick={sortMenu.fromButton}
          >
            <Icon name="sort" size={14} />
          </button>
          <RowMenuList menu={sortMenu} entries={sortEntries()} label={t('sidebar.sort.aria')} />
          <button type="button" class="icon-btn sort-btn" onClick={openArchived} aria-label={t('archive.title')} title={t('archive.title')}>
            <Icon name="trash" size={14} />
          </button>
        </div>
        <Show when={projects()} fallback={<p class="tree-note">{t('sidebar.finding')}</p>}>
          <Show when={projectsError()}>
            <p class="tree-note error">{projectsError()}</p>
          </Show>
          <Show when={rows().length} fallback={<p class="tree-note">{empty()}</p>}>
            <ul>
              <For each={rows()}>{(r) => <ProjectRow project={r.project} matches={r.matches} worktrees={r.worktrees} filtered={filtered()} only={r.only} />}</For>
            </ul>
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
      <NestPicker />
      <WorktreesHost />
      <CloudRunsHost />
      <UpdateNotice />
      <div class="side-foot">
        <AccountMenus />
        <button class="icon-btn foot-settings" onClick={() => openSettings()} aria-label={t('settings.title')} title={t('sidebar.settingsTitle')} aria-keyshortcuts="Control+Comma">
          <Icon name="settings" size={17} />
        </button>
      </div>
      <ResizeHandle aside={() => aside} />
    </aside>
  );
}
