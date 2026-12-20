import { createResource, createSignal, For, Show } from 'solid-js';

import { api, ApiError } from '@/api';
import { closeDialog, openArchived, requestDelete } from '@/dialogs';
import { ago, errorText, folderName } from '@/format';
import { lang, t } from '@/i18n';
import { Icon } from '@/icons';
import { deleteSession, restoreProject, restoreSession, showNotice } from '@/sessionActions';
import { selectSession } from '@/store';
import { sessionTitle } from '@/titles';
import type { ArchivedList, Project, Session, TrashPurged } from '@/types';
import { Modal, ProviderDot } from '@/ui';

/** "Elimina…": says plainly that the files go for good, and what happens when the session is still open. */
export function DeleteSessionDialog(props: { session: Session; back?: boolean }) {
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const title = sessionTitle(props.session);
  const leave = () => (props.back ? openArchived() : closeDialog());
  const confirm = async () => {
    if (busy()) return;
    setBusy(true);
    setError('');
    try {
      await deleteSession(props.session);
      leave();
    } catch (e) {
      setError(e instanceof ApiError && (e.code === 'SESSION_RUNNING' || e.status === 409) ? t('sessions.running') : errorText(e));
      setBusy(false);
    }
  };
  return (
    <Modal label={t('sessions.deleteTitle')} class="dialog" onClose={leave}>
      <header class="dialog-head">
        <span class="dialog-icon danger">
          <Icon name="trash" size={18} />
        </span>
        <div>
          <h2>{t('sessions.deleteTitle')}</h2>
          <p class="muted">{title}</p>
        </div>
      </header>
      <p class="dialog-text">{t('sessions.deleteText', { title })}</p>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={leave}>
          {t('common.cancel')}
        </button>
        <button type="button" class="btn danger" disabled={busy()} onClick={() => void confirm()}>
          <Show when={busy()} fallback={<Icon name="trash" size={15} />}>
            <span class="spinner" aria-hidden="true" />
          </Show>
          {t('sessions.deleteConfirm')}
        </button>
      </footer>
    </Modal>
  );
}

/** "Cestino": projects and sessions in the trash, each with Ripristina and when it goes for good; a
 *  session can be opened or deleted now, and the whole trash emptied. */
export function ArchivedPanel() {
  const [data, { mutate, refetch }] = createResource(() => api<ArchivedList>('/archived'));
  const [error, setError] = createSignal('');
  const [confirming, setConfirming] = createSignal(false);
  const [emptying, setEmptying] = createSignal(false);
  const keepDays = () => data()?.keepDays ?? 30;
  /** "si elimina tra 12 giorni" from when the item went to the trash. */
  const purgeIn = (at?: number) => {
    if (!at) return '';
    const days = Math.max(0, Math.ceil((at + keepDays() * 86_400_000 - Date.now()) / 86_400_000));
    return t('archive.purgeIn', { when: new Intl.RelativeTimeFormat(lang(), { numeric: 'auto' }).format(days, 'day') });
  };
  const emptyTrash = async () => {
    if (emptying()) return;
    setEmptying(true);
    setError('');
    try {
      const out = await api<TrashPurged>('/trash/empty', { method: 'POST' });
      setConfirming(false);
      showNotice(t('archive.emptied', { count: out.sessions }) + (out.kept ? ' ' + t('archive.emptyKept', { count: out.kept }) : ''));
      await refetch();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setEmptying(false);
    }
  };
  const projects = () => data()?.projects ?? [];
  const sessions = () => data()?.sessions ?? [];

  const restoreProjectRow = async (p: Project) => {
    const before = data();
    mutate((d) => d && { ...d, projects: d.projects.filter((x) => x.path !== p.path) });
    setError('');
    try {
      await restoreProject(p);
    } catch (e) {
      mutate(before);
      setError(errorText(e));
    }
  };
  const restoreSessionRow = async (s: Session) => {
    const before = data();
    mutate((d) => d && { ...d, sessions: d.sessions.filter((x) => !(x.id === s.id && x.provider === s.provider)) });
    setError('');
    try {
      await restoreSession(s);
    } catch (e) {
      mutate(before);
      setError(errorText(e));
    }
  };
  const open = (s: Session) => {
    closeDialog();
    selectSession(s);
  };

  return (
    <Modal label={t('archive.title')} class="dialog archive-dialog" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="trash" size={18} />
        </span>
        <div class="grow">
          <h2>{t('archive.title')}</h2>
          <p class="muted">{t('archive.hint', { days: keepDays() })}</p>
        </div>
        <Show when={projects().length || sessions().length}>
          <button type="button" class="btn sm danger" disabled={emptying()} onClick={() => setConfirming(true)}>
            <Icon name="trash" size={14} />
            {t('archive.emptyTrash')}
          </button>
        </Show>
        <button type="button" class="icon-btn" onClick={closeDialog} aria-label={t('common.closeEsc')} title={t('common.closeEsc')}>
          <Icon name="close" size={18} />
        </button>
      </header>
      <Show when={error() || data.error}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error() || errorText(data.error)}</span>
        </div>
      </Show>
      <Show when={confirming()}>
        <div class="banner error" role="alertdialog" aria-label={t('archive.emptyTrash')}>
          <Icon name="alert" size={18} />
          <span class="banner-text grow">{t('archive.emptyConfirm')}</span>
          <button type="button" class="btn sm" onClick={() => setConfirming(false)}>
            {t('common.cancel')}
          </button>
          <button type="button" class="btn sm danger" disabled={emptying()} onClick={() => void emptyTrash()}>
            <Show when={emptying()} fallback={<Icon name="trash" size={14} />}>
              <span class="spinner" aria-hidden="true" />
            </Show>
            {t('archive.emptyConfirmBtn')}
          </button>
        </div>
      </Show>
      <Show when={!data.loading} fallback={<p class="muted">{t('common.loading')}</p>}>
        <div class="dialog-body archive-body">
          <Show when={!projects().length && !sessions().length && !data.error}>
            <p class="muted">{t('archive.empty')}</p>
          </Show>
          <Show when={projects().length}>
            <h3 class="archive-label">{t('archive.projects')}</h3>
            <ul class="archive-list">
              <For each={projects()}>
                {(p) => (
                  <li class="archive-row">
                    <Icon name="folder" size={15} class="folder" />
                    <span class="archive-main">
                      <span class="archive-title">{p.name}</span>
                      <span class="archive-meta" title={p.path}>
                        {p.path}
                        <Show when={p.trashedAt}> · {purgeIn(p.trashedAt)}</Show>
                      </span>
                    </span>
                    <button type="button" class="btn sm" aria-label={t('archive.restoreOf', { name: p.name })} onClick={() => void restoreProjectRow(p)}>
                      <Icon name="refresh" size={14} />
                      {t('archive.restore')}
                    </button>
                  </li>
                )}
              </For>
            </ul>
          </Show>
          <Show when={sessions().length}>
            <h3 class="archive-label">{t('archive.sessions')}</h3>
            <ul class="archive-list">
              <For each={sessions()}>
                {(s) => (
                  <li class="archive-row">
                    <ProviderDot provider={s.provider} />
                    <button type="button" class="archive-main archive-open" aria-label={t('archive.open', { name: s.title || s.id.slice(0, 8) })} onClick={() => open(s)}>
                      <span class="archive-title">{s.title || s.id.slice(0, 8)}</span>
                      <span class="archive-meta">
                        {folderName(s.cwd)} · {ago(s.lastActivity)}
                        <Show when={s.trashedAt}> · {purgeIn(s.trashedAt)}</Show>
                      </span>
                    </button>
                    <button type="button" class="btn sm" aria-label={t('archive.restoreOf', { name: s.title || s.id.slice(0, 8) })} onClick={() => void restoreSessionRow(s)}>
                      <Icon name="refresh" size={14} />
                      {t('archive.restore')}
                    </button>
                    <button
                      type="button"
                      class="icon-btn sm"
                      aria-label={t('archive.deleteOf', { name: s.title || s.id.slice(0, 8) })}
                      title={t('sessions.delete')}
                      onClick={() => requestDelete(s, true)}
                    >
                      <Icon name="trash" size={15} />
                    </button>
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </div>
      </Show>
    </Modal>
  );
}
