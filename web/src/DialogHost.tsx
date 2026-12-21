import { createSignal, lazy, Match, Show, Switch } from 'solid-js';

import { api } from '@/api';
import { CloudDialog } from '@/CloudDialog';
import { ContextDialog } from '@/ContextDialog';
import { RenameProjectDialog } from '@/RenameProjectDialog';
import { ShareAssetPrompt } from '@/ShareAssetPrompt';
import { closeDialog, dialog } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { ImageViewer } from '@/ImageViewer';
import { ArchivedPanel, DeleteSessionDialog } from '@/SessionDialogs';
import { dismissNotice, notice } from '@/sessionActions';
import { SettingsDialog } from '@/SettingsDialog';
import { PluginTab } from '@/PluginTab';
import { QueuePanel } from '@/QueuePanel';
import { SideQuestionPanel } from '@/SideQuestionPanel';
import { SwitchDialog } from '@/SwitchDialog';
import { tabByKey } from '@/tabs';
import { sessionTitle } from '@/titles';
import { Modal } from '@/ui';

const TerminalView = lazy(() => import('@/TerminalView').then((m) => ({ default: m.TerminalView })));
const BrowserPanel = lazy(() => import('@/BrowserPanel').then((m) => ({ default: m.BrowserPanel })));
const TasksDialog = lazy(() => import('@/TasksPane').then((m) => ({ default: m.TasksDialog })));
const Annotator = lazy(() => import('@/Annotator').then((m) => ({ default: m.Annotator })));

/** "Azzera contesto": Claude goes on in the same terminal with a new, empty session. */
function ClearDialog(props: { tabKey: string }) {
  const session = tabByKey(props.tabKey)?.session;
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const confirm = async () => {
    if (!session?.id || busy()) return;
    setBusy(true);
    setError('');
    try {
      await api('/chat/clear', { method: 'POST', json: { provider: 'claude', sessionId: session.id, cwd: session.cwd } });
      closeDialog();
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };
  return (
    <Modal label={t('common.clearContext')} class="dialog" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon claude">
          <Icon name="eraser" size={18} />
        </span>
        <div>
          <h2>{t('clear.title')}</h2>
          <p class="muted">{session ? sessionTitle(session) : ''}</p>
        </div>
      </header>
      <p class="dialog-text">
        {t('clear.text')}
      </p>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={closeDialog}>
          {t('common.cancel')}
        </button>
        <button type="button" class="btn primary" disabled={busy()} onClick={() => void confirm()}>
          <Show when={busy()} fallback={<Icon name="eraser" size={15} />}>
            <span class="spinner" aria-hidden="true" />
          </Show>
          {t('common.clearContext')}
        </button>
      </footer>
    </Modal>
  );
}

/** A terminal on its own, e.g. a new session's CLI asking whether to trust the folder. */
function TerminalDialog(props: { terminalId: string; title: string }) {
  const [closed, setClosed] = createSignal('');
  return (
    <Modal label={props.title} class="dialog terminal-dialog" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="terminal" size={18} />
        </span>
        <div class="grow">
          <h2>{props.title}</h2>
          <p class="muted">{closed() || t('term.hint')}</p>
        </div>
        <button type="button" class="icon-btn" onClick={closeDialog} aria-label={t('common.close')}>
          <Icon name="close" />
        </button>
      </header>
      <div class="update-screen">
        <TerminalView id={props.terminalId} visible onClosed={(r) => setClosed(r || t('term.closed'))} />
      </div>
    </Modal>
  );
}

/** Whichever dialog is open. */
export function DialogHost() {
  return (
    <>
    <Switch>
      <Match when={dialog()?.kind === 'clear' && dialog()} keyed>
        {(d) => d.kind === 'clear' && <ClearDialog tabKey={d.tabKey} />}
      </Match>
      <Match when={dialog()?.kind === 'switch' && dialog()} keyed>
        {(d) => d.kind === 'switch' && <SwitchDialog tabKey={d.tabKey} to={d.to} choice={d.choice} codeMode={d.codeMode} />}
      </Match>
      <Match when={dialog()?.kind === 'deleteSession' && dialog()} keyed>
        {(d) => d.kind === 'deleteSession' && <DeleteSessionDialog session={d.session} back={d.back} />}
      </Match>
      <Match when={dialog()?.kind === 'archived'}>
        <ArchivedPanel />
      </Match>
      <Match when={(() => { const d = dialog(); return d?.kind === 'plugin' ? d : undefined; })()} keyed>
        {(d) => (
          <Modal label={d.title} class="dialog plugin-dialog" onClose={closeDialog}>
            <PluginTab name={d.name} />
          </Modal>
        )}
      </Match>
      <Match when={dialog()?.kind === 'browser'}>
        <BrowserPanel onClose={closeDialog} />
      </Match>
      <Match when={(() => { const d = dialog(); return d?.kind === 'taskmaster' ? d : undefined; })()} keyed>
        {(d) => <TasksDialog root={d.root} onClose={closeDialog} />}
      </Match>
      <Match when={(() => { const d = dialog(); return d?.kind === 'context' ? d : undefined; })()} keyed>
        {(d) => <ContextDialog dir={d.dir} title={d.title} />}
      </Match>
      <Match when={(() => { const d = dialog(); return d?.kind === 'renameProject' ? d : undefined; })()} keyed>
        {(d) => <RenameProjectDialog project={d.project} name={d.name} />}
      </Match>
      <Match when={dialog()?.kind === 'cloud'}>
        <CloudDialog />
      </Match>
      <Match when={dialog()?.kind === 'workQueue'}>
        <QueuePanel onClose={closeDialog} />
      </Match>
      <Match when={(() => { const d = dialog(); return d?.kind === 'sideQuestion' ? d : undefined; })()} keyed>
        {(d) => (
          <Modal label={t('extras.side.title')} class="dialog side-question-dialog" onClose={closeDialog}>
            <SideQuestionPanel provider={d.provider} sessionId={d.sessionId} initial={d.question} onClose={closeDialog} />
          </Modal>
        )}
      </Match>
      <Match when={dialog()?.kind === 'settings' && dialog()} keyed>
        {(d) => d.kind === 'settings' && <SettingsDialog tab={d.tab} />}
      </Match>
      <Match when={dialog()?.kind === 'image' && dialog()} keyed>
        {(d) => d.kind === 'image' && <ImageViewer src={d.src} alt={d.alt} list={d.list} index={d.index} onClose={closeDialog} />}
      </Match>
      <Match when={dialog()?.kind === 'annotate' && dialog()} keyed>
        {(d) =>
          d.kind === 'annotate' && (
            <Modal label={d.name} class="annotate-dialog" onClose={closeDialog}>
              <header class="annotate-head">
                <Icon name="note" size={16} />
                <strong class="annotate-title" title={d.label}>
                  {d.name}
                </strong>
                <a class="icon-btn sm" href={d.src} download={d.name} aria-label={t('ann.download')} title={t('ann.download')}>
                  <Icon name="download" size={16} />
                </a>
                <button type="button" class="icon-btn sm" onClick={closeDialog} aria-label={t('common.closeEsc')} title={t('common.closeEsc')}>
                  <Icon name="close" size={16} />
                </button>
              </header>
              <div class="annotate-body">
                <Annotator kind={d.annKind} src={d.src} label={d.label} noteKey={'godcli-annotations:chat::' + d.label} onSent={closeDialog} />
              </div>
            </Modal>
          )
        }
      </Match>
      <Match when={dialog()?.kind === 'terminal' && dialog()} keyed>
        {(d) => d.kind === 'terminal' && <TerminalDialog terminalId={d.terminalId} title={d.title} />}
      </Match>
    </Switch>
    <ShareAssetPrompt />
    <Show when={notice()}>
      {(n) => (
        <div class={'notice banner ' + n().kind} role={n().kind === 'error' ? 'alert' : 'status'}>
          <Icon name={n().kind === 'error' ? 'alert' : 'check'} size={16} />
          <span class="banner-text">{n().text}</span>
          <button type="button" class="icon-btn sm" onClick={dismissNotice} aria-label={t('common.close')}>
            <Icon name="close" size={14} />
          </button>
        </div>
      )}
    </Show>
    </>
  );
}
