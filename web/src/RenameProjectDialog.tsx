import { createSignal, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { refreshCatalog } from '@/catalog';
import { closeDialog } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { renameProject, showNotice } from '@/sessionActions';
import type { Project } from '@/types';
import { Modal } from '@/ui';

const folderOf = (p: string) => p.replace(/[\\/]+$/, '').split(/[\\/]/).pop() ?? p;

/** Renaming a project: only its name in GodCLI, or its folder on disk as well (not for system folders). */
export function RenameProjectDialog(props: { project: Project; name: string }) {
  const [system, setSystem] = createSignal<boolean>();
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  onMount(async () => {
    try {
      setSystem((await api<{ system: boolean }>('/projects/rename-folder?path=' + encodeURIComponent(props.project.path))).system);
    } catch {
      setSystem(true);
    }
  });
  const onlyName = () => {
    void renameProject(props.project, props.name);
    closeDialog();
  };
  const withFolder = async () => {
    setBusy(true);
    setError('');
    try {
      const r = await api<{ path: string }>('/projects/rename-folder', { method: 'POST', json: { path: props.project.path, name: props.name.trim() } });
      refreshCatalog();
      showNotice(t('rename.done', { path: r.path }), 'info');
      closeDialog();
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };
  return (
    <Modal label={t('rename.title')} class="dialog" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon"><Icon name="edit" size={18} /></span>
        <div class="grow">
          <h2>{t('rename.title')}</h2>
          <p class="muted">{t('rename.sub', { from: props.project.name, to: props.name.trim() })}</p>
        </div>
      </header>
      <Show when={error()}>
        <div class="banner error" role="alert"><Icon name="alert" size={18} /><span class="banner-text">{error()}</span></div>
      </Show>
      <p class="field-hint mono">{props.project.path}</p>
      <Show when={system()} fallback={<p class="field-hint">{t('rename.folderHint', { from: folderOf(props.project.path), to: props.name.trim() })}</p>}>
        <p class="field-hint">{t('rename.system')}</p>
      </Show>
      <div class="remote-actions">
        <button type="button" class="btn ghost" disabled={busy()} onClick={closeDialog}>{t('rename.cancel')}</button>
        <button type="button" class="btn" disabled={busy()} onClick={onlyName}>{t('rename.onlyName')}</button>
        <button type="button" class="btn primary" disabled={busy() || system() !== false} onClick={() => void withFolder()}>
          <Show when={busy()} fallback={<Icon name="folder" size={15} />}><span class="spinner" aria-hidden="true" /></Show>
          {t('rename.withFolder')}
        </button>
      </div>
    </Modal>
  );
}
