import { createSignal, lazy, Match, Show, Switch } from 'solid-js';

import { AgentsPanel } from '@/AgentsPanel';
import { api } from '@/api';
import { closeDialog, dialog } from '@/dialogs';
import { errorText } from '@/format';
import { Icon } from '@/icons';
import { SwitchDialog } from '@/SwitchDialog';
import { tabByKey } from '@/tabs';
import { sessionTitle } from '@/titles';
import { Modal } from '@/ui';

const TerminalView = lazy(() => import('@/TerminalView').then((m) => ({ default: m.TerminalView })));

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
      await api('/chat/clear', { method: 'POST', json: { provider: 'claude', sessionId: session.id } });
      closeDialog();
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };
  return (
    <Modal label="Azzera contesto" class="dialog" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon claude">
          <Icon name="eraser" size={18} />
        </span>
        <div>
          <h2>Azzerare il contesto?</h2>
          <p class="muted">{session ? sessionTitle(session) : ''}</p>
        </div>
      </header>
      <p class="dialog-text">
        Claude dimentica questa conversazione e riparte da zero nello stesso terminale. La conversazione attuale resta consultabile dal link «Conversazione precedente».
      </p>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={closeDialog}>
          Annulla
        </button>
        <button type="button" class="btn primary" disabled={busy()} onClick={() => void confirm()}>
          <Show when={busy()} fallback={<Icon name="eraser" size={15} />}>
            <span class="spinner" aria-hidden="true" />
          </Show>
          Azzera contesto
        </button>
      </footer>
    </Modal>
  );
}

/** A picture, large: Esc, the button or a click outside closes it. */
function Lightbox(props: { src: string; alt: string }) {
  return (
    <Modal label={props.alt} class="lightbox" onClose={closeDialog}>
      <button type="button" class="icon-btn lightbox-close" onClick={closeDialog} aria-label="Chiudi (Esc)">
        <Icon name="close" size={18} />
      </button>
      <img src={props.src} alt={props.alt} />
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
          <p class="muted">{closed() || 'Rispondi qui, poi chiudi: la chat continua da sola.'}</p>
        </div>
        <button type="button" class="icon-btn" onClick={closeDialog} aria-label="Chiudi">
          <Icon name="close" />
        </button>
      </header>
      <div class="update-screen">
        <TerminalView id={props.terminalId} visible onClosed={(r) => setClosed(r || 'Il terminale si è chiuso.')} />
      </div>
    </Modal>
  );
}

/** Whichever dialog is open. */
export function DialogHost() {
  return (
    <Switch>
      <Match when={dialog()?.kind === 'clear' && dialog()} keyed>
        {(d) => d.kind === 'clear' && <ClearDialog tabKey={d.tabKey} />}
      </Match>
      <Match when={dialog()?.kind === 'switch' && dialog()} keyed>
        {(d) => d.kind === 'switch' && <SwitchDialog tabKey={d.tabKey} to={d.to} choice={d.choice} />}
      </Match>
      <Match when={dialog()?.kind === 'agents'}>
        <AgentsPanel />
      </Match>
      <Match when={dialog()?.kind === 'image' && dialog()} keyed>
        {(d) => d.kind === 'image' && <Lightbox src={d.src} alt={d.alt} />}
      </Match>
      <Match when={dialog()?.kind === 'terminal' && dialog()} keyed>
        {(d) => d.kind === 'terminal' && <TerminalDialog terminalId={d.terminalId} title={d.title} />}
      </Match>
    </Switch>
  );
}
