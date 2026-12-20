import { createResource, createSignal, For, Match, Show, Switch } from 'solid-js';
import { Portal } from 'solid-js/web';

import { ApiError } from '@/api';
import { refreshCatalog } from '@/catalog';
import { ago, errorText, folderName } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { showNotice } from '@/sessionActions';
import { startNew } from '@/store';
import { PROVIDERS, providerLabel } from '@/types';
import { Modal, ProviderDot } from '@/ui';
import {
  closeWorktrees,
  createWorktree,
  listWorktrees,
  mergeWorktree,
  openWorktree,
  removeWorktree,
  validBranch,
  worktreeFolder,
  worktreesOf,
  type Worktree,
  type WorktreeListing,
  WorktreeConflict,
} from '@/worktreesApi';

/** Mounted once: the Worktrees panel of the project chosen with openWorktrees. */
export function WorktreesHost() {
  return (
    <Show when={worktreesOf()} keyed>
      {(p) => (
        <Portal>
          <WorktreesDialog path={p.path} name={p.name} onClose={closeWorktrees} />
        </Portal>
      )}
    </Show>
  );
}

type View = { kind: 'list' } | { kind: 'new' } | { kind: 'merge'; w: Worktree } | { kind: 'remove'; w: Worktree };

/** The message of a failed call; the local-only refusal in the user's language. */
const failure = (e: unknown) =>
  e instanceof ApiError && e.code === 'LOCAL_ONLY' ? t('wt.localOnly') : e instanceof ApiError && e.code === 'NOT_A_GIT_REPOSITORY' ? t('wt.notGit') : errorText(e);

function WorktreesDialog(props: { path: string; name: string; onClose: () => void }) {
  const [view, setView] = createSignal<View>({ kind: 'list' });
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [conflicts, setConflicts] = createSignal<string[]>([]);
  const [resource, { refetch }] = createResource(() => props.path, listWorktrees);
  // Reading a resource in error throws: read it only when it holds a listing.
  const listing = Object.assign(() => (resource.error ? undefined : resource()), {
    get loading() {
      return resource.loading;
    },
    get error() {
      return resource.error as unknown;
    },
  });
  const back = () => {
    setError('');
    setConflicts([]);
    setView({ kind: 'list' });
  };
  /** Runs one change, then reloads the list and the sidebar. */
  const act = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError('');
    try {
      await fn();
      back();
      void refetch();
      refreshCatalog();
    } catch (e) {
      setError(failure(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal label={t('wt.title', { name: props.name })} class="dialog wt-dialog" onClose={props.onClose}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="branch" size={18} />
        </span>
        <div class="grow">
          <h2>{t('wt.title', { name: props.name })}</h2>
          <p class="wt-path">{listing()?.root ?? props.path}</p>
        </div>
        <Show when={view().kind === 'list'}>
          <button type="button" class="icon-btn" title={t('wt.refresh')} aria-label={t('wt.refresh')} onClick={() => void refetch()}>
            <Icon name="refresh" size={16} />
          </button>
        </Show>
      </header>
      <Show when={error()}>
        <div class="wt-error" role="alert">
          {conflicts().length ? t('wt.conflict') : error()}
          <Show when={conflicts().length}>
            <ul class="wt-files">
              <For each={conflicts()}>{(f) => <li>{f}</li>}</For>
            </ul>
          </Show>
        </div>
      </Show>
      <Switch>
        <Match when={view().kind === 'list'}>
          <WorktreeList
            listing={listing()}
            loading={listing.loading}
            loadError={listing.error ? failure(listing.error) : ''}
            busy={busy()}
            onOpen={(w) =>
              void act(async () => {
                await openWorktree(props.path, w.path);
                showNotice(t('wt.opened'));
              })
            }
            onSession={(w, p) => {
              props.onClose();
              startNew(w.path, p);
            }}
            onMerge={(w) => setView({ kind: 'merge', w })}
            onRemove={(w) => setView({ kind: 'remove', w })}
          />
          <footer class="dialog-foot">
            <button type="button" class="btn" onClick={props.onClose}>
              {t('common.close')}
            </button>
            <button type="button" class="btn primary" disabled={!listing()} onClick={() => setView({ kind: 'new' })}>
              <Icon name="plus" size={14} /> {t('wt.new')}
            </button>
          </footer>
        </Match>
        <Match when={view().kind === 'new' && listing()}>
          {(l) => (
            <NewWorktree
              listing={l()}
              busy={busy()}
              onCancel={back}
              onCreate={(branch, base) =>
                void act(async () => {
                  await createWorktree(props.path, branch, base);
                  showNotice(t('wt.created', { branch }));
                })
              }
            />
          )}
        </Match>
        <Match when={(() => { const v = view(); return v.kind === 'merge' ? v : undefined; })()} keyed>
          {(v) => (
            <MergeWorktree
              w={v.w}
              target={listing()?.baseBranch ?? ''}
              busy={busy()}
              onCancel={back}
              onMerge={(o) => {
                setBusy(true);
                setError('');
                setConflicts([]);
                mergeWorktree(props.path, v.w.path, o)
                  .then((r) => {
                    const m = r.merge;
                    if (m.cleanupError) showNotice(t('wt.mergedRemoveFailed', { message: m.cleanupError }), 'error');
                    else showNotice(t('wt.merged', { branch: m.mergedBranch, target: m.targetBranch }));
                    back();
                    void refetch();
                    refreshCatalog();
                  })
                  .catch((e) => {
                    setError(failure(e));
                    setConflicts(e instanceof WorktreeConflict ? e.files : []);
                  })
                  .finally(() => setBusy(false));
              }}
            />
          )}
        </Match>
        <Match when={(() => { const v = view(); return v.kind === 'remove' ? v : undefined; })()} keyed>
          {(v) => (
            <RemoveWorktree
              w={v.w}
              busy={busy()}
              onCancel={back}
              onRemove={(force, deleteBranch) =>
                void act(async () => {
                  await removeWorktree(props.path, v.w.path, force, deleteBranch);
                  showNotice(t('wt.removed', { branch: v.w.branch || folderName(v.w.path) }));
                })
              }
            />
          )}
        </Match>
      </Switch>
    </Modal>
  );
}

const branchOf = (w: Worktree) => (w.isDetached || !w.branch ? t('wt.detached') : w.branch);

function WorktreeList(props: {
  listing: WorktreeListing | undefined;
  loading: boolean;
  loadError: string;
  busy: boolean;
  onOpen: (w: Worktree) => void;
  onSession: (w: Worktree, p: (typeof PROVIDERS)[number]) => void;
  onMerge: (w: Worktree) => void;
  onRemove: (w: Worktree) => void;
}) {
  const [choosing, setChoosing] = createSignal('');
  return (
    <div class="dialog-body wt-body">
      <Show when={props.loadError}>
        <p class="wt-error" role="alert">
          {props.loadError}
        </p>
      </Show>
      <Show when={props.listing} fallback={<p class="dialog-text">{props.loading ? t('wt.loading') : ''}</p>}>
        {(l) => (
          <>
            <ul class="wt-list">
              <For each={l().worktrees}>
                {(w) => (
                  <li class="wt-row" classList={{ main: w.isMain }}>
                    <div class="wt-line">
                      <Icon name="branch" size={14} />
                      <span class="wt-branch">{branchOf(w)}</span>
                      <Show when={w.isMain}>
                        <span class="chip">{t('wt.main')}</span>
                      </Show>
                      <Show when={w.isCurrent && !w.isMain}>
                        <span class="chip">{t('wt.current')}</span>
                      </Show>
                      <Show when={w.isLocked}>
                        <span class="wt-tag">{t('wt.locked')}</span>
                      </Show>
                      <Show when={w.isPrunable}>
                        <span class="wt-tag warn">{t('wt.prunable')}</span>
                      </Show>
                      <Show when={w.projectArchived}>
                        <span class="wt-tag">{t('wt.archived')}</span>
                      </Show>
                    </div>
                    <div class="wt-meta">
                      <span classList={{ 'wt-dirty': w.changedFiles > 0 }}>{w.changedFiles > 0 ? t('wt.changes', { count: w.changedFiles }) : t('wt.clean')}</span>
                      <Show when={w.ahead > 0}>
                        <span>↑ {t('wt.ahead', { count: w.ahead })}</span>
                      </Show>
                      <Show when={w.behind > 0}>
                        <span>↓ {t('wt.behind', { count: w.behind })}</span>
                      </Show>
                      <Show when={w.lastCommitSubject}>
                        <span class="wt-commit" title={w.lastCommitSubject}>
                          {w.lastCommitSubject}
                          <Show when={w.lastCommitDate}> · {ago(w.lastCommitDate)}</Show>
                        </span>
                      </Show>
                    </div>
                    <div class="wt-path" title={w.path}>
                      {w.path}
                    </div>
                    <Show when={!w.isPrunable}>
                      <div class="wt-actions">
                        <button type="button" class="btn" aria-expanded={choosing() === w.path} onClick={() => setChoosing(choosing() === w.path ? '' : w.path)}>
                          <Icon name="plus" size={14} /> {t('wt.session')}
                        </button>
                        <Show when={!w.isMain && (!w.linkedProject || w.projectArchived)}>
                          <button type="button" class="btn" disabled={props.busy} onClick={() => props.onOpen(w)}>
                            <Icon name="folder" size={14} /> {t('wt.open')}
                          </button>
                        </Show>
                        <Show when={!w.isMain && !w.isDetached && w.branch}>
                          <button type="button" class="btn" disabled={props.busy} onClick={() => props.onMerge(w)}>
                            {t('wt.merge')}
                          </button>
                        </Show>
                        <Show when={!w.isMain}>
                          <button type="button" class="btn danger" disabled={props.busy} onClick={() => props.onRemove(w)}>
                            <Icon name="trash" size={14} /> {t('wt.remove')}
                          </button>
                        </Show>
                      </div>
                    </Show>
                    <Show when={w.isPrunable}>
                      <div class="wt-actions">
                        <button type="button" class="btn danger" disabled={props.busy} onClick={() => props.onRemove(w)}>
                          <Icon name="trash" size={14} /> {t('wt.remove')}
                        </button>
                      </div>
                    </Show>
                    <Show when={choosing() === w.path}>
                      <div class="pick-provider wt-pick" role="group" aria-label={t('wt.sessionWith', { name: folderName(w.path) })}>
                        <For each={PROVIDERS}>
                          {(p) => (
                            <button type="button" class="btn" onClick={() => props.onSession(w, p)}>
                              <ProviderDot provider={p} /> {providerLabel[p]}
                            </button>
                          )}
                        </For>
                      </div>
                    </Show>
                  </li>
                )}
              </For>
            </ul>
            <Show when={l().worktrees.length < 2}>
              <p class="dialog-text">{t('wt.empty')}</p>
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}

function NewWorktree(props: { listing: WorktreeListing; busy: boolean; onCancel: () => void; onCreate: (branch: string, base: string) => void }) {
  let input!: HTMLInputElement;
  const [branch, setBranch] = createSignal('');
  const [base, setBase] = createSignal(props.listing.baseBranch || props.listing.branches[0] || '');
  const name = () => branch().trim();
  const ok = () => validBranch(name());
  const exists = () => props.listing.branches.includes(name());
  const sep = props.listing.root.includes('\\') ? '\\' : '/';
  const folder = () => props.listing.root + '-worktrees' + sep + worktreeFolder(name());
  queueMicrotask(() => input?.focus());
  return (
    <form
      class="dialog-body"
      onSubmit={(e) => {
        e.preventDefault();
        if (ok() && !props.busy) props.onCreate(name(), exists() ? '' : base());
      }}
    >
      <label class="field">
        {t('wt.branch')}
        <input ref={input} class="input" value={branch()} onInput={(e) => setBranch(e.currentTarget.value)} spellcheck={false} maxLength={200} placeholder="feature/…" />
        <span class="field-hint" classList={{ 'field-error': !!name() && !ok() }}>
          {name() && !ok() ? t('wt.branchInvalid') : t('wt.branchHint')}
        </span>
      </label>
      <Show when={!exists() && props.listing.branches.length > 0}>
        <label class="field">
          {t('wt.base')}
          <select class="input" value={base()} onChange={(e) => setBase(e.currentTarget.value)}>
            <For each={props.listing.branches}>{(b) => <option value={b}>{b}</option>}</For>
          </select>
        </label>
      </Show>
      <Show when={ok()}>
        <p class="field-hint wt-path">{t('wt.folder', { path: folder() })}</p>
      </Show>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={props.onCancel}>
          {t('wt.back')}
        </button>
        <button type="submit" class="btn primary" disabled={!ok() || props.busy}>
          {t('wt.create')}
        </button>
      </footer>
    </form>
  );
}

function MergeWorktree(props: {
  w: Worktree;
  target: string;
  busy: boolean;
  onCancel: () => void;
  onMerge: (o: { squash: boolean; message: string; removeAfterMerge: boolean }) => void;
}) {
  const [squash, setSquash] = createSignal(false);
  const [message, setMessage] = createSignal('');
  const [removeAfter, setRemoveAfter] = createSignal(false);
  const dflt = () => (squash() ? "Squash merge branch '" : "Merge branch '") + props.w.branch + "'";
  return (
    <form
      class="dialog-body"
      onSubmit={(e) => {
        e.preventDefault();
        if (!props.busy) props.onMerge({ squash: squash(), message: message().trim(), removeAfterMerge: removeAfter() });
      }}
    >
      <h3 class="wt-sub">{t('wt.mergeTitle', { branch: props.w.branch, target: props.target })}</h3>
      <p class="dialog-text">{t('wt.mergeText')}</p>
      <Show when={props.w.changedFiles > 0}>
        <p class="wt-error">{t('wt.dirtyBlock')}</p>
      </Show>
      <div class="seg" role="group">
        <button type="button" aria-pressed={!squash()} onClick={() => setSquash(false)}>
          {t('wt.mergeCommit')}
        </button>
        <button type="button" aria-pressed={squash()} onClick={() => setSquash(true)}>
          {t('wt.squash')}
        </button>
      </div>
      <label class="field">
        {t('wt.message')}
        <input class="input" value={message()} onInput={(e) => setMessage(e.currentTarget.value)} maxLength={500} placeholder={dflt()} />
        <span class="field-hint">{t('wt.messageHint', { text: dflt() })}</span>
      </label>
      <label class="wt-check">
        <input type="checkbox" checked={removeAfter()} onChange={(e) => setRemoveAfter(e.currentTarget.checked)} />
        {t('wt.removeAfter')}
      </label>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={props.onCancel}>
          {t('wt.back')}
        </button>
        <button type="submit" class="btn primary" disabled={props.busy || props.w.changedFiles > 0}>
          {t('wt.merge')}
        </button>
      </footer>
    </form>
  );
}

function RemoveWorktree(props: { w: Worktree; busy: boolean; onCancel: () => void; onRemove: (force: boolean, deleteBranch: boolean) => void }) {
  const [force, setForce] = createSignal(false);
  const [deleteBranch, setDeleteBranch] = createSignal(false);
  const dirty = () => props.w.changedFiles > 0;
  const label = () => props.w.branch || folderName(props.w.path);
  return (
    <div class="dialog-body">
      <h3 class="wt-sub">{t('wt.removeTitle', { branch: label() })}</h3>
      <p class="dialog-text">{t('wt.removeText', { path: props.w.path })}</p>
      <Show when={dirty()}>
        <p class="wt-error">{t('wt.removeDirty', { count: props.w.changedFiles })}</p>
        <label class="wt-check">
          <input type="checkbox" checked={force()} onChange={(e) => setForce(e.currentTarget.checked)} />
          {t('wt.force')}
        </label>
      </Show>
      <Show when={props.w.branch && !props.w.isDetached}>
        <label class="wt-check">
          <input type="checkbox" checked={deleteBranch()} onChange={(e) => setDeleteBranch(e.currentTarget.checked)} />
          {t('wt.deleteBranch', { branch: props.w.branch })}
        </label>
      </Show>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={props.onCancel}>
          {t('wt.back')}
        </button>
        <button type="button" class="btn stop" disabled={props.busy || (dirty() && !force())} onClick={() => props.onRemove(force(), deleteBranch())}>
          {t('wt.remove')}
        </button>
      </footer>
    </div>
  );
}
