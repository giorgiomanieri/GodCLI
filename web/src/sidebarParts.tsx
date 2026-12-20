import { createMemo, createSignal, For, onCleanup, Show } from 'solid-js';

import { ApiError } from '@/api';
import { ago, errorText, folderName } from '@/format';
import { fuzzy } from '@/fuzzy';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { loadSessions, sessionsOf } from '@/catalog';
import { archiveProject, archiveSessions, deleteSessions, showNotice, type BulkFailure } from '@/sessionActions';
import {
  clampWidth,
  clearSelection,
  COLOR_VALUES,
  currentWidth,
  descendantsOf,
  dropSelected,
  dropSelectedProjects,
  keyOf,
  maxWidth,
  MIN_WIDTH,
  nestSession,
  PROJECT_COLORS,
  projectColor,
  selected,
  selectedProjects,
  setProjectColor,
  setSidebarWidth,
  worktreesOf,
  type ProjectColor,
  type RowStatus,
} from '@/sidebarState';
import { sessionTitle } from '@/titles';
import type { Project, Session } from '@/types';
import { Modal, ProviderDot } from '@/ui';

// --- Sessions on screen, for Shift+click and drag and drop ---

const onScreen = new Map<string, Session>();

/** A row tells the sidebar which session it shows (until it goes away). */
export function registerRow(s: () => Session) {
  let k = '';
  const set = () => {
    if (k) onScreen.delete(k);
    k = keyOf(s());
    onScreen.set(k, s());
  };
  set();
  onCleanup(() => k && onScreen.delete(k));
  return set;
}

export const rowSession = (key: string) => onScreen.get(key);

/** The sessions the sidebar shows, top to bottom. */
export function orderedOnScreen(): Session[] {
  const out: Session[] = [];
  document.querySelectorAll<HTMLElement>('.sidebar [data-sess-key]').forEach((el) => {
    const s = onScreen.get(el.dataset.sessKey ?? '');
    if (s) out.push(s);
  });
  return out;
}

const projectsOnScreen = new Map<string, Project>();

/** A project row tells the sidebar which project it shows (until it goes away). */
export function registerProjectRow(p: () => Project) {
  let k = '';
  const set = () => {
    if (k) projectsOnScreen.delete(k);
    k = p().path;
    projectsOnScreen.set(k, p());
  };
  set();
  onCleanup(() => k && projectsOnScreen.delete(k));
  return set;
}

/** The projects the sidebar shows, top to bottom. */
export function projectsInOrder(): Project[] {
  const out: Project[] = [];
  document.querySelectorAll<HTMLElement>('.sidebar [data-proj-path]').forEach((el) => {
    const p = projectsOnScreen.get(el.dataset.projPath ?? '');
    if (p) out.push(p);
  });
  return out;
}

// --- Drag and drop: a row onto another row nests it there ---

export const DRAG_TYPE = 'application/x-godcli-session';
const [dragging, setDragging] = createSignal('');
export { dragging, setDragging };

/** Whether the dragged session may go under target (not itself, not one of its own). */
export function canDropOn(targetKey: string): boolean {
  const from = dragging();
  return !!from && from !== targetKey && !descendantsOf(from).has(targetKey);
}

/** Why the server refused to nest, in words. */
export function nestError(e: unknown): string {
  if (e instanceof ApiError && e.code === 'NEST_CYCLE') return t('sidebar.nest.cycle');
  if (e instanceof ApiError && e.code === 'NEST_TOO_DEEP') return t('sidebar.nest.tooDeep');
  return errorText(e);
}

export async function nestOrNotify(child: Session, parent: Session) {
  try {
    await nestSession(child, parent);
  } catch (e) {
    showNotice(t('sidebar.nest.failed', { message: nestError(e) }), 'error');
  }
}

// --- The star of a favourite ---

/** A star that marks a favourite: outline to add, filled when it is one. */
export function StarButton(props: { on: boolean; name: string; class?: string; onToggle: () => void }) {
  return (
    <button
      type="button"
      class={'icon-btn fav-btn ' + (props.class ?? '')}
      classList={{ on: props.on }}
      aria-pressed={props.on}
      aria-label={(props.on ? t('sidebar.fav.remove') : t('sidebar.fav.add')) + ': ' + props.name}
      title={props.on ? t('sidebar.fav.remove') : t('sidebar.fav.add')}
      onClick={(e) => {
        e.stopPropagation();
        props.onToggle();
      }}
    >
      <Icon name="star" size={14} class={props.on ? 'star-on' : ''} />
    </button>
  );
}

// --- Folder colours ---

export const colorValue = (c: ProjectColor | undefined) => (c ? COLOR_VALUES[c] : undefined);

/** The swatches under a project row: Nessuno and the eight colours. */
export function ColorPicker(props: { path: string; name: string; onDone: () => void }) {
  const current = () => projectColor(props.path) ?? '';
  const choose = async (c: ProjectColor | '') => {
    props.onDone();
    try {
      await setProjectColor(props.path, c);
    } catch (e) {
      showNotice(t('sessions.failed', { message: errorText(e) }), 'error');
    }
  };
  return (
    <div
      class="color-pick"
      role="group"
      aria-label={t('sidebar.color.aria', { name: props.name })}
      onKeyDown={(e) => e.key === 'Escape' && (e.stopPropagation(), props.onDone())}
    >
      <button type="button" class="swatch none" aria-pressed={current() === ''} title={t('sidebar.color.none')} aria-label={t('sidebar.color.none')} onClick={() => void choose('')}>
        <Icon name="close" size={12} />
      </button>
      <For each={PROJECT_COLORS}>
        {(c) => (
          <button
            type="button"
            class="swatch"
            style={{ '--swatch': COLOR_VALUES[c] }}
            aria-pressed={current() === c}
            title={t(('sidebar.color.' + c) as Key)}
            aria-label={t(('sidebar.color.' + c) as Key)}
            onClick={() => void choose(c)}
          />
        )}
      </For>
    </div>
  );
}

// --- "Annida sotto…" ---

const [picking, setPicking] = createSignal<{ session: Session; candidates: Session[] }>();
/** Opens the choice of a parent for s among the sessions of its project. */
export const openNestPicker = (session: Session, candidates: Session[]) => setPicking({ session, candidates });

export function NestPicker() {
  return <Show when={picking()}>{(p) => <NestPickerDialog session={p().session} candidates={p().candidates} onClose={() => setPicking(undefined)} />}</Show>;
}

function NestPickerDialog(props: { session: Session; candidates: Session[]; onClose: () => void }) {
  const [query, setQuery] = createSignal('');
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const name = sessionTitle(props.session);
  const options = createMemo(() => {
    const self = keyOf(props.session);
    const below = descendantsOf(self);
    const q = query().trim();
    return props.candidates.filter((c) => keyOf(c) !== self && !below.has(keyOf(c)) && (!q || fuzzy(q, c.title || c.id) !== null));
  });
  const pick = async (parent: Session) => {
    if (busy()) return;
    setBusy(true);
    setError('');
    try {
      await nestSession(props.session, parent);
      props.onClose();
    } catch (e) {
      setError(nestError(e));
      setBusy(false);
    }
  };
  return (
    <Modal label={t('sidebar.nest.title')} class="dialog nest-dialog" onClose={props.onClose}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="nest" size={18} />
        </span>
        <div class="grow">
          <h2>{t('sidebar.nest.title')}</h2>
          <p class="muted">{t('sidebar.nest.hint', { name })}</p>
        </div>
        <button type="button" class="icon-btn" onClick={props.onClose} aria-label={t('common.closeEsc')} title={t('common.closeEsc')}>
          <Icon name="close" size={18} />
        </button>
      </header>
      <label class="search-box">
        <Icon name="search" size={15} />
        <input type="search" placeholder={t('sidebar.nest.search')} aria-label={t('sidebar.nest.search')} value={query()} onInput={(e) => setQuery(e.currentTarget.value)} />
      </label>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <div class="dialog-body nest-options">
        <Show when={options().length} fallback={<p class="muted">{t('sidebar.nest.none')}</p>}>
          <ul class="nest-list">
            <For each={options()}>
              {(c) => (
                <li>
                  <button type="button" class="nest-option" disabled={busy()} onClick={() => void pick(c)}>
                    <ProviderDot provider={c.provider} />
                    <span class="grow nest-title">{c.title || c.id.slice(0, 8)}</span>
                    <span class="ts-ago">{ago(c.lastActivity)}</span>
                  </button>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </div>
    </Modal>
  );
}

// --- Selection bar and its actions ---

const [confirmDelete, setConfirmDelete] = createSignal(false);

export function SelectionBar() {
  const count = () => selected().size + selectedProjects().size;
  const list = () => [...selected().values()];
  const projectList = () => [...selectedProjects().values()];
  const [busy, setBusy] = createSignal(false);
  const archive = async () => {
    if (busy() || !count()) return;
    setBusy(true);
    const chosen = list();
    const chosenProjects = projectList();
    // A project is archived as its menu does it: out of the list, its files stay.
    for (const pr of chosenProjects) await archiveProject(pr);
    dropSelectedProjects(chosenProjects.map((pr) => pr.path));
    const failures = chosen.length ? await archiveSessions(chosen) : [];
    setBusy(false);
    if (chosen.length) reportBulk(chosen, failures, 'sidebar.select.archived', 'sidebar.select.archiveFailed');
    else {
      clearSelection();
      showNotice(t('sidebar.select.projectsArchived', { count: chosenProjects.length }));
    }
  };
  return (
    <div class="select-bar" role="toolbar" aria-label={t('sidebar.select.barAria')} title={t('sidebar.select.hint')}>
      <span class="select-count" aria-live="polite">
        {t('sidebar.select.count', { count: count() })}
      </span>
      <button type="button" class="icon-btn" onClick={clearSelection} aria-label={t('sidebar.select.cancel')} title={t('sidebar.select.cancel') + ' (Esc)'}>
        <Icon name="close" size={16} />
      </button>
      <div class="select-actions">
        <button type="button" class="btn sm" disabled={!count() || busy()} onClick={() => void archive()}>
          <Icon name="trash" size={14} />
          {t('sidebar.select.archive')}
        </button>
        <button type="button" class="btn sm danger" disabled={!count() || busy()} onClick={() => setConfirmDelete(true)}>
          <Icon name="trash" size={14} />
          {t('sidebar.select.delete')}
        </button>
      </div>
      <Show when={confirmDelete()}>
        <BulkDeleteDialog sessions={list()} projects={projectList()} onClose={() => setConfirmDelete(false)} />
      </Show>
    </div>
  );
}

/** Takes the sessions done out of the selection and says what happened; failed ones stay chosen. */
function reportBulk(chosen: Session[], failures: BulkFailure[], done: Key, failed: Key) {
  const bad = new Set(failures.map((f) => keyOf(f.session)));
  dropSelected(chosen.map(keyOf).filter((k) => !bad.has(k)));
  if (!failures.length) {
    clearSelection();
    showNotice(t(done, { count: chosen.length }));
    return;
  }
  const names = failures.map((f) => sessionTitle(f.session) + ' (' + f.message + ')').join('; ');
  showNotice(t(failed, { count: failures.length, list: names }), 'error');
}

function BulkDeleteDialog(props: { sessions: Session[]; projects: Project[]; onClose: () => void }) {
  const [busy, setBusy] = createSignal(false);
  const [failures, setFailures] = createSignal<BulkFailure[]>([]);
  const count = props.sessions.length + props.projects.length;
  const confirm = async () => {
    if (busy()) return;
    setBusy(true);
    // A chosen project takes all its sessions (its worktrees' too) with it, then leaves the list.
    const folders = (pr: Project) => [pr.path, ...worktreesOf(pr.path)];
    await Promise.all(props.projects.flatMap(folders).map((f) => loadSessions(f)));
    const all = new Map(props.sessions.map((s) => [keyOf(s), s]));
    for (const pr of props.projects) for (const f of folders(pr)) for (const s of sessionsOf(f)) all.set(keyOf(s), s);
    const out = await deleteSessions([...all.values()]);
    const bad = new Set(out.map((f) => keyOf(f.session)));
    for (const pr of props.projects) {
      const left = folders(pr).some((f) => sessionsOf(f).some((s) => bad.has(keyOf(s))));
      if (!left) await archiveProject(pr);
    }
    setBusy(false);
    dropSelectedProjects(props.projects.filter((pr) => !folders(pr).some((f) => sessionsOf(f).some((s) => bad.has(keyOf(s))))).map((pr) => pr.path));
    dropSelected([...all.keys()].filter((k) => !bad.has(k)));
    if (!out.length) {
      clearSelection();
      props.onClose();
      showNotice(t('sidebar.select.deleted', { count }));
      return;
    }
    setFailures(out);
  };
  return (
    <Modal label={t('sidebar.select.deleteTitle', { count })} class="dialog" onClose={props.onClose}>
      <header class="dialog-head">
        <span class="dialog-icon danger">
          <Icon name="trash" size={18} />
        </span>
        <div>
          <h2>{t('sidebar.select.deleteTitle', { count })}</h2>
        </div>
      </header>
      <p class="dialog-text">{t('sidebar.select.deleteText', { count })}</p>
      <Show when={props.projects.length}>
        <p class="dialog-text">{t('sidebar.select.deleteProjectsText', { count: props.projects.length })}</p>
      </Show>
      <ul class="bulk-list">
        <For each={props.projects.slice(0, 8)}>
          {(pr) => (
            <li>
              <Icon name="folder" size={13} /> {pr.name}
            </li>
          )}
        </For>
        <For each={props.sessions.slice(0, Math.max(0, 8 - props.projects.length))}>{(s) => <li>{sessionTitle(s)}</li>}</For>
        <Show when={count > 8}>
          <li class="muted">…</li>
        </Show>
      </ul>
      <Show when={failures().length}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <div class="banner-text">
            {t('sidebar.select.deleteFailed', { count: failures().length })}
            <ul class="bulk-list">
              <For each={failures()}>
                {(f) => (
                  <li>
                    {sessionTitle(f.session)}: {f.message}
                  </li>
                )}
              </For>
            </ul>
          </div>
        </div>
      </Show>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={props.onClose}>
          {failures().length ? t('common.close') : t('common.cancel')}
        </button>
        <Show when={!failures().length}>
          <button type="button" class="btn danger" disabled={busy()} onClick={() => void confirm()}>
            <Show when={busy()} fallback={<Icon name="trash" size={15} />}>
              <span class="spinner" aria-hidden="true" />
            </Show>
            {t('sidebar.select.deleteConfirm', { count })}
          </button>
        </Show>
      </footer>
    </Modal>
  );
}

// --- Width of the sidebar ---

/** The handle on the sidebar's right edge: drag it, or arrows when it has focus; double click resets. */
export function ResizeHandle(props: { aside: () => HTMLElement | undefined }) {
  const [now, setNow] = createSignal(0);
  const width = () => now() || currentWidth(props.aside());
  const onPointerDown = (e: PointerEvent) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const el = e.currentTarget as HTMLElement;
    el.setPointerCapture(e.pointerId);
    const startX = e.clientX;
    const startW = props.aside()?.getBoundingClientRect().width ?? width();
    document.body.classList.add('side-resizing');
    const move = (ev: PointerEvent) => {
      const w = clampWidth(startW + ev.clientX - startX);
      setNow(w);
      setSidebarWidth(w, false);
    };
    const up = (ev: PointerEvent) => {
      el.releasePointerCapture(ev.pointerId);
      el.removeEventListener('pointermove', move);
      el.removeEventListener('pointerup', up);
      el.removeEventListener('pointercancel', up);
      document.body.classList.remove('side-resizing');
      setSidebarWidth(clampWidth(startW + ev.clientX - startX));
    };
    el.addEventListener('pointermove', move);
    el.addEventListener('pointerup', up);
    el.addEventListener('pointercancel', up);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const step = e.shiftKey ? 48 : 16;
    let w: number | undefined;
    if (e.key === 'ArrowLeft') w = width() - step;
    else if (e.key === 'ArrowRight') w = width() + step;
    else if (e.key === 'Home') w = MIN_WIDTH;
    else if (e.key === 'End') w = maxWidth();
    else return;
    e.preventDefault();
    setNow(clampWidth(w));
    setSidebarWidth(w);
  };
  return (
    <div
      class="side-resize"
      role="separator"
      aria-orientation="vertical"
      aria-label={t('sidebar.resize')}
      aria-valuemin={MIN_WIDTH}
      aria-valuemax={maxWidth()}
      aria-valuenow={width()}
      tabIndex={0}
      title={t('sidebar.resizeTitle')}
      onPointerDown={onPointerDown}
      onKeyDown={onKeyDown}
      onDblClick={() => {
        setNow(0);
        setSidebarWidth(undefined);
      }}
    />
  );
}

/** "worktree <name>" next to a session that ran in a worktree of the project. */
export function WorktreeBadge(props: { cwd: string }) {
  return (
    <span class="wt-badge" title={props.cwd}>
      {t('sidebar.worktree', { name: folderName(props.cwd) })}
    </span>
  );
}

// --- Status dots ---

/** The dot of a session row: waits for an answer (red, the row blinks), works (orange, pulsing) or free (green), with its tooltip. */
export function StatusDot(props: { status: RowStatus | undefined }) {
  const label = () => (props.status ? t(`sidebar.status.${props.status}` as Key) : '');
  return (
    <Show when={props.status}>
      <span class={'status-dot ' + props.status} role="status" aria-label={label()} title={label()} />
    </Show>
  );
}

/** The dot of a project: the most pressing state among its sessions (waiting before working), with how many. */
export function ProjectStatusDot(props: { status: { state: 'waiting' | 'working'; count: number } | undefined }) {
  const label = () => (props.status ? t(`sidebar.projectStatus.${props.status.state}` as Key, { count: props.status.count }) : '');
  return (
    <Show when={props.status}>
      <span class={'status-dot proj ' + props.status!.state} role="status" aria-label={label()} title={label()} />
    </Show>
  );
}
