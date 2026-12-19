import { createEffect, createMemo, createSignal, For, on, onCleanup, Show, type JSX } from 'solid-js';

import { ApiError } from '@/api';
import { DiffView } from '@/DiffView';
import { ago, errorText } from '@/format';
import { formatDate, t } from '@/i18n';
import { Icon } from '@/icons';
import { baseName, parentOf, wsApi, type Branch, type Commit, type CommitDetail, type GitFile, type GitStatus } from '@/workspaceApi';
import { askConfirm, askName } from '@/WorkspaceDialogs';
import { forgetFiles, openInFiles, request } from '@/workspaceState';

type View = 'changes' | 'history' | 'branches';
type Selected = { path: string; staged: boolean; untracked: boolean };

const LETTER: Record<GitFile['kind'], string> = { modified: 'M', added: 'A', deleted: 'D', renamed: 'R', untracked: 'U', conflicted: '!' };

/** A failed git call: git's own words, or ours for the codes we know. */
function gitError(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === 'LOCAL_ONLY') return t('ws.localOnly');
    if (e.code === 'NO_REMOTE') return t('ws.git.noRemote');
    if (e.code === 'REF_INVALID') return t('ws.git.badRef');
    if (e.code === 'MESSAGE_INVALID') return t('ws.git.badMessage');
  }
  return errorText(e);
}

/** The Git view of a session: changes and commit, history, branches, sync with the remote. */
export function GitPane(props: { root: string; tabKey: string; visible: boolean }) {
  const [view, setView] = createSignal<View>('changes');
  const [status, setStatus] = createSignal<GitStatus>();
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal('');
  const [selected, setSelected] = createSignal<Selected>();
  const [diff, setDiff] = createSignal<{ diff: string; truncated: boolean }>();
  const [message, setMessage] = createSignal('');
  const [commits, setCommits] = createSignal<Commit[]>([]);
  const [more, setMore] = createSignal(false);
  const [detail, setDetail] = createSignal<CommitDetail>();
  const [branches, setBranches] = createSignal<Branch[]>([]);
  let messageEl: HTMLTextAreaElement | undefined;

  const refresh = async () => {
    try {
      setStatus(await wsApi.status(props.root));
    } catch (e) {
      setError(gitError(e));
    }
  };

  /** Runs one git action at a time; the answer is the new status when there is one. */
  const run = async (name: string, fn: () => Promise<GitStatus | void>) => {
    if (busy()) return false;
    setBusy(name);
    setError('');
    try {
      const st = await fn();
      if (st) setStatus(st);
      return true;
    } catch (e) {
      setError(gitError(e));
      return false;
    } finally {
      setBusy('');
    }
  };

  const staged = createMemo(() => status()?.files.filter((f) => f.staged) ?? []);
  const unstaged = createMemo(() => status()?.files.filter((f) => f.unstaged) ?? []);

  const loadDiff = async (s: Selected | undefined) => {
    setDiff(undefined);
    if (!s) return;
    try {
      const d = await wsApi.diff(props.root, s.path, s.staged, s.untracked);
      if (selected() === s) setDiff(d);
    } catch (e) {
      if (selected() === s) setDiff({ diff: '', truncated: false }), setError(gitError(e));
    }
  };
  createEffect(on(selected, (s) => void loadDiff(s)));
  // The selected file's diff follows the status (staged, committed, discarded).
  createEffect(
    on(status, (st) => {
      const s = selected();
      if (!s || !st) return;
      const f = st.files.find((x) => x.path === s.path && (s.staged ? x.staged : x.unstaged));
      if (!f) setSelected(undefined);
      else void loadDiff(s);
    }, { defer: true }),
  );

  const loadHistory = async (reset: boolean) => {
    const skip = reset ? 0 : commits().length;
    await run('history', async () => {
      const h = await wsApi.log(props.root, skip);
      setCommits(reset ? h.commits : [...commits(), ...h.commits]);
      setMore(h.more);
    });
  };
  const showCommit = async (c: Commit) => {
    setDetail(undefined);
    try {
      setDetail(await wsApi.show(props.root, c.hash));
    } catch (e) {
      setError(gitError(e));
    }
  };
  const loadBranches = () =>
    run('branches', async () => {
      setBranches((await wsApi.branches(props.root)).branches);
    });

  createEffect(
    on(view, (v) => {
      if (v === 'history') void loadHistory(true);
      else if (v === 'branches') void loadBranches();
    }, { defer: true }),
  );
  createEffect(on(() => props.visible, (v) => v && void refresh()));
  const onFocus = () => props.visible && void refresh();
  window.addEventListener('focus', onFocus);
  onCleanup(() => window.removeEventListener('focus', onFocus));

  const commit = async () => {
    const msg = message().trim();
    if (!msg || !staged().length) return;
    const ok = await run('commit', async () => {
      const r = await wsApi.commit(props.root, msg);
      return r.status;
    });
    if (ok) {
      setMessage('');
      if (view() === 'history') void loadHistory(true);
    }
  };

  const discard = async (files: GitFile[]) => {
    if (!files.length) return;
    const one = files.length === 1;
    const ok = await askConfirm({
      title: one ? t('ws.git.discardOne', { name: baseName(files[0].path) }) : t('ws.git.discardMany', { count: files.length }),
      text: t('ws.git.discardText'),
      confirm: t('ws.git.discard'),
      danger: true,
    });
    if (!ok) return;
    await run('discard', () => wsApi.discard(props.root, files.map((f) => f.path)));
    forgetFiles(props.root);
  };

  const net = (op: 'fetch' | 'pull' | 'push') =>
    run(op, async () => {
      const st = await wsApi.net(props.root, op);
      if (op === 'pull') forgetFiles(props.root);
      return st;
    });

  const newBranch = async () => {
    const name = await askName({ title: t('ws.git.newBranch'), label: t('ws.git.branchName'), confirm: t('ws.create') });
    if (!name) return;
    if (await run('branch', () => wsApi.createBranch(props.root, name))) void loadBranches();
  };
  const checkout = async (b: Branch) => {
    if (await run('checkout', () => wsApi.checkout(props.root, b.name, b.remote))) {
      forgetFiles(props.root);
      void loadBranches();
    }
  };
  const deleteBranch = async (b: Branch) => {
    const ok = await askConfirm({ title: t('ws.git.deleteBranch', { name: b.name }), text: t('ws.git.deleteBranchText'), confirm: t('ws.delete'), danger: true });
    if (ok && (await run('branch', () => wsApi.deleteBranch(props.root, b.name)))) void loadBranches();
  };

  createEffect(
    on(request, (r) => {
      if (!r || r.tabKey !== props.tabKey || r.req.kind !== 'git') return;
      const a = r.req.action;
      if (a === 'commit') {
        setView('changes');
        queueMicrotask(() => messageEl?.focus());
      } else if (a === 'history') setView('history');
      else if (a === 'branches') setView('branches');
      else if (a === 'newBranch') {
        setView('branches');
        void newBranch();
      } else void net(a);
    }),
  );

  const open = (path: string, line?: number) => openInFiles(path, line, undefined, props.tabKey);

  function FileRow(p: { f: GitFile; staged: boolean }) {
    const isSel = () => selected()?.path === p.f.path && selected()?.staged === p.staged;
    const pick = () => setSelected({ path: p.f.path, staged: p.staged, untracked: p.f.kind === 'untracked' });
    return (
      <div class="ws-git-row" classList={{ selected: isSel() }}>
        <button type="button" class="ws-git-file" onClick={pick} onDblClick={() => p.f.kind !== 'deleted' && open(p.f.path)} title={p.f.orig ? p.f.orig + ' → ' + p.f.path : p.f.path}>
          <span class={'ws-git-letter ' + p.f.kind}>{LETTER[p.f.kind]}</span>
          <span class="ws-row-name" classList={{ strike: p.f.kind === 'deleted' }}>
            {baseName(p.f.path)}
          </span>
          <span class="ws-row-dir">{parentOf(p.f.path)}</span>
        </button>
        <div class="ws-git-actions">
          <Show when={p.f.kind !== 'deleted'}>
            <button type="button" class="icon-btn sm" onClick={() => open(p.f.path)} aria-label={t('ws.openFile')} title={t('ws.openFile')}>
              <Icon name="file" size={13} />
            </button>
          </Show>
          <Show when={!p.staged}>
            <button type="button" class="icon-btn sm" onClick={() => void discard([p.f])} aria-label={t('ws.git.discard')} title={t('ws.git.discard')}>
              <Icon name="eraser" size={13} />
            </button>
          </Show>
          <button
            type="button"
            class="icon-btn sm"
            onClick={() => void run('stage', () => (p.staged ? wsApi.unstage(props.root, [p.f.path]) : wsApi.stage(props.root, [p.f.path])))}
            aria-label={p.staged ? t('ws.git.unstage') : t('ws.git.stage')}
            title={p.staged ? t('ws.git.unstage') : t('ws.git.stage')}
          >
            <Icon name={p.staged ? 'close' : 'plus'} size={13} />
          </button>
        </div>
      </div>
    );
  }

  function Group(p: { title: string; files: GitFile[]; staged: boolean; actions: JSX.Element }) {
    return (
      <section class="ws-git-group">
        <header class="ws-git-group-head">
          <span>
            {p.title} <span class="muted">{p.files.length}</span>
          </span>
          <span class="grow" />
          {p.actions}
        </header>
        <For each={p.files}>{(f) => <FileRow f={f} staged={p.staged} />}</For>
      </section>
    );
  }

  const st = () => status();
  const detailOpen = () => (view() === 'changes' && !!selected()) || (view() === 'history' && !!detail());

  return (
    <div class="ws-git" classList={{ 'has-detail': detailOpen() }}>
      <Show when={st()} fallback={<div class="ws-placeholder"><span class="spinner" aria-hidden="true" /></div>}>
        {(s) => (
          <Show
            when={s().repo}
            fallback={
              <div class="ws-placeholder ws-welcome">
                <Icon name="alert" size={26} />
                <p>{s().gitMissing ? t('ws.git.missing') : t('ws.git.notRepo')}</p>
              </div>
            }
          >
            <header class="ws-git-head">
              <button type="button" class="btn ghost sm ws-branch" onClick={() => setView('branches')} title={t('ws.git.branches')}>
                <BranchIcon />
                <span class="ws-branch-name">{s().detached ? t('ws.git.detached', { head: s().head }) : s().branch}</span>
              </button>
              <Show when={s().upstream}>
                <span class="ws-sync" title={t('ws.git.syncTitle', { upstream: s().upstream })}>
                  ↑{s().ahead} ↓{s().behind}
                </span>
              </Show>
              <span class="grow" />
              <button type="button" class="btn sm" disabled={!!busy()} onClick={() => void net('fetch')} title={t('ws.git.fetchTitle')}>
                <Show when={busy() === 'fetch'} fallback={<Icon name="refresh" size={14} />}>
                  <span class="spinner" aria-hidden="true" />
                </Show>
                <span class="seg-label">Fetch</span>
              </button>
              <button type="button" class="btn sm" disabled={!!busy() || !s().upstream} onClick={() => void net('pull')} title={t('ws.git.pullTitle')}>
                <Show when={busy() === 'pull'} fallback={<Icon name="arrowDown" size={14} />}>
                  <span class="spinner" aria-hidden="true" />
                </Show>
                <span class="seg-label">Pull{s().behind ? ' ' + s().behind : ''}</span>
              </button>
              <button type="button" class="btn sm" disabled={!!busy() || !s().hasHead || s().detached} onClick={() => void net('push')} title={t('ws.git.pushTitle')}>
                <Show when={busy() === 'push'} fallback={<Icon name="send" size={14} />}>
                  <span class="spinner" aria-hidden="true" />
                </Show>
                <span class="seg-label">Push{s().ahead ? ' ' + s().ahead : ''}</span>
              </button>
              <button type="button" class="icon-btn sm" onClick={() => void refresh()} aria-label={t('ws.refresh')} title={t('ws.refresh')}>
                <Icon name="refresh" size={15} />
              </button>
            </header>
            <div class="ws-git-tabs">
              <div class="seg small" role="group" aria-label={t('ws.git.viewAria')}>
                <button type="button" aria-pressed={view() === 'changes'} onClick={() => setView('changes')}>
                  {t('ws.git.changes')} <span class="muted">{s().files.length}</span>
                </button>
                <button type="button" aria-pressed={view() === 'history'} onClick={() => setView('history')}>
                  {t('ws.git.history')}
                </button>
                <button type="button" aria-pressed={view() === 'branches'} onClick={() => setView('branches')}>
                  {t('ws.git.branches')}
                </button>
              </div>
            </div>
            <Show when={error()}>
              <div class="banner error ws-banner" role="alert">
                <Icon name="alert" size={16} />
                <pre class="banner-text ws-git-error">{error()}</pre>
                <button type="button" class="icon-btn sm" aria-label={t('common.close')} onClick={() => setError('')}>
                  <Icon name="close" size={12} />
                </button>
              </div>
            </Show>
            <div class="ws-git-body">
              <Show when={view() === 'changes'}>
                <div class="ws-git-list">
                  <div class="ws-commit">
                    <textarea
                      ref={messageEl}
                      class="input ws-commit-msg"
                      rows={3}
                      value={message()}
                      onInput={(e) => setMessage(e.currentTarget.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                          e.preventDefault();
                          void commit();
                        }
                      }}
                      placeholder={t('ws.git.messagePlaceholder')}
                      aria-label={t('ws.git.message')}
                    />
                    <button type="button" class="btn primary sm" disabled={!!busy() || !message().trim() || !staged().length} onClick={() => void commit()} title={t('ws.git.commitTitle')}>
                      <Show when={busy() === 'commit'} fallback={<Icon name="check" size={14} />}>
                        <span class="spinner" aria-hidden="true" />
                      </Show>
                      {staged().length ? t('ws.git.commitCount', { count: staged().length }) : t('ws.git.commit')}
                    </button>
                    <Show when={!staged().length && unstaged().length}>
                      <p class="ws-note muted">{t('ws.git.stageFirst')}</p>
                    </Show>
                  </div>
                  <Show when={s().files.length} fallback={<p class="ws-empty muted">{t('ws.git.clean')}</p>}>
                    <Show when={staged().length}>
                      <Group
                        title={t('ws.git.staged')}
                        files={staged()}
                        staged={true}
                        actions={
                          <button type="button" class="btn ghost sm" disabled={!!busy()} onClick={() => void run('stage', () => wsApi.unstage(props.root, [], true))}>
                            {t('ws.git.unstageAll')}
                          </button>
                        }
                      />
                    </Show>
                    <Show when={unstaged().length}>
                      <Group
                        title={t('ws.git.unstaged')}
                        files={unstaged()}
                        staged={false}
                        actions={
                          <>
                            <button type="button" class="btn ghost sm danger" disabled={!!busy()} onClick={() => void discard(unstaged())}>
                              {t('ws.git.discardAll')}
                            </button>
                            <button type="button" class="btn ghost sm" disabled={!!busy()} onClick={() => void run('stage', () => wsApi.stage(props.root, [], true))}>
                              {t('ws.git.stageAll')}
                            </button>
                          </>
                        }
                      />
                    </Show>
                    <Show when={s().truncated}>
                      <p class="ws-note muted">{t('ws.truncated')}</p>
                    </Show>
                  </Show>
                </div>
                <div class="ws-git-detail">
                  <Show when={selected()} fallback={<p class="ws-empty muted">{t('ws.git.pickFile')}</p>}>
                    {(sel) => (
                      <>
                        <div class="ws-detail-head">
                          <button type="button" class="icon-btn sm ws-back" onClick={() => setSelected(undefined)} aria-label={t('ws.back')}>
                            <Icon name="arrowLeft" size={15} />
                          </button>
                          <span class="ws-file-path">{sel().path}</span>
                          <span class="muted">{sel().staged ? t('ws.git.staged') : t('ws.git.unstaged')}</span>
                        </div>
                        <Show when={diff()} fallback={<div class="ws-placeholder"><span class="spinner" aria-hidden="true" /></div>}>
                          {(d) => <DiffView diff={d().diff} truncated={d().truncated} onOpen={(_p, line) => open(sel().path, line)} />}
                        </Show>
                      </>
                    )}
                  </Show>
                </div>
              </Show>
              <Show when={view() === 'history'}>
                <div class="ws-git-list">
                  <For each={commits()} fallback={<p class="ws-empty muted">{busy() === 'history' ? t('common.loading') : t('ws.git.noCommits')}</p>}>
                    {(c) => (
                      <button type="button" class="ws-commit-row" classList={{ selected: detail()?.hash === c.hash }} onClick={() => void showCommit(c)}>
                        <span class="ws-commit-subject">{c.subject}</span>
                        <span class="ws-commit-meta">
                          <code>{c.short}</code> · {c.author} · {ago(new Date(c.time).toISOString())}
                        </span>
                      </button>
                    )}
                  </For>
                  <Show when={more()}>
                    <button type="button" class="btn sm ws-more" disabled={!!busy()} onClick={() => void loadHistory(false)}>
                      {t('ws.git.loadMore')}
                    </button>
                  </Show>
                </div>
                <div class="ws-git-detail">
                  <Show when={detail()} fallback={<p class="ws-empty muted">{t('ws.git.pickCommit')}</p>}>
                    {(d) => (
                      <>
                        <div class="ws-detail-head">
                          <button type="button" class="icon-btn sm ws-back" onClick={() => setDetail(undefined)} aria-label={t('ws.back')}>
                            <Icon name="arrowLeft" size={15} />
                          </button>
                          <span class="ws-file-path">{d().subject}</span>
                        </div>
                        <div class="ws-commit-info">
                          <p class="muted">
                            <code>{d().hash.slice(0, 12)}</code> · {d().author} &lt;{d().email}&gt; · {formatDate(d().time)}
                          </p>
                          <Show when={d().body}>
                            <pre class="ws-commit-body">{d().body}</pre>
                          </Show>
                        </div>
                        <DiffView diff={d().diff} truncated={d().truncated} />
                      </>
                    )}
                  </Show>
                </div>
              </Show>
              <Show when={view() === 'branches'}>
                <div class="ws-git-list ws-branches">
                  <div class="ws-branches-tools">
                    <button type="button" class="btn sm" disabled={!!busy() || !s().hasHead} onClick={() => void newBranch()}>
                      <Icon name="plus" size={14} />
                      {t('ws.git.newBranch')}
                    </button>
                  </div>
                  <BranchList title={t('ws.git.local')} list={branches().filter((b) => !b.remote)} busy={!!busy()} onCheckout={checkout} onDelete={deleteBranch} />
                  <BranchList title={t('ws.git.remote')} list={branches().filter((b) => b.remote)} busy={!!busy()} onCheckout={checkout} />
                </div>
              </Show>
            </div>
          </Show>
        )}
      </Show>
    </div>
  );
}

function BranchIcon() {
  return (
    <svg class="icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <circle cx="6.5" cy="5.5" r="2" />
      <circle cx="6.5" cy="18.5" r="2" />
      <circle cx="17.5" cy="7.5" r="2" />
      <path d="M6.5 7.5v9M17.5 9.5c0 4-6 3.5-10 7" />
    </svg>
  );
}

function BranchList(p: { title: string; list: Branch[]; busy: boolean; onCheckout: (b: Branch) => void; onDelete?: (b: Branch) => void }) {
  return (
    <Show when={p.list.length}>
      <section class="ws-git-group">
        <header class="ws-git-group-head">
          <span>
            {p.title} <span class="muted">{p.list.length}</span>
          </span>
        </header>
        <For each={p.list}>
          {(b) => (
            <div class="ws-git-row ws-branch-row" classList={{ current: b.current }}>
              <span class="ws-branch-mark">{b.current ? <Icon name="check" size={13} /> : null}</span>
              <span class="ws-branch-text">
                <span class="ws-row-name">{b.name}</span>
                <span class="ws-row-dir">
                  {[b.track, b.subject, b.time ? ago(new Date(b.time).toISOString()) : ''].filter(Boolean).join(' · ')}
                </span>
              </span>
              <div class="ws-git-actions visible">
                <Show when={!b.current}>
                  <button type="button" class="btn ghost sm" disabled={p.busy} onClick={() => p.onCheckout(b)}>
                    {t('ws.git.switch')}
                  </button>
                </Show>
                <Show when={p.onDelete && b.merged}>
                  <button type="button" class="icon-btn sm" disabled={p.busy} onClick={() => p.onDelete?.(b)} aria-label={t('ws.delete')} title={t('ws.git.deleteMerged')}>
                    <Icon name="trash" size={13} />
                  </button>
                </Show>
              </div>
            </div>
          )}
        </For>
      </section>
    </Show>
  );
}
