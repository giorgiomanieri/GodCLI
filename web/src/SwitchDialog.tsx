import { createSignal, For, onCleanup, Show } from 'solid-js';

import { api } from '@/api';
import { effortLabel, modelInfo, modelLabel, setModelChoice } from '@/agents';
import { closeDialog } from '@/dialogs';
import { errorText } from '@/format';
import { Icon } from '@/icons';
import { tabByKey, updateTab } from '@/tabs';
import { providerLabel, type ModelChoice, type Provider, type SwitchMode, type SwitchResult } from '@/types';
import { Modal } from '@/ui';

const clock = (s: number) => Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');

/**
 * "Passa a Codex/Claude": the old agent writes a handoff, or the new one is
 * told to read the old transcript; then the tab opens an empty conversation
 * with the new agent, the handoff waiting for the first message.
 */
export function SwitchDialog(props: { tabKey: string; to: Provider; choice: ModelChoice }) {
  const from = tabByKey(props.tabKey)?.session;
  const [effort, setEffort] = createSignal(props.choice.effort);
  const [waiting, setWaiting] = createSignal<SwitchMode>();
  const [seconds, setSeconds] = createSignal(0);
  const [error, setError] = createSignal('');
  let controller: AbortController | undefined;
  let timer: ReturnType<typeof setInterval> | undefined;

  const stop = () => {
    controller?.abort();
    controller = undefined;
    clearInterval(timer);
    setWaiting(undefined);
  };
  onCleanup(stop);

  const start = async (mode: SwitchMode) => {
    if (!from?.id || waiting()) return;
    setError('');
    setWaiting(mode);
    setSeconds(0);
    timer = setInterval(() => setSeconds((s) => s + 1), 1000);
    const ctl = new AbortController();
    controller = ctl;
    try {
      const res = await api<SwitchResult>('/chat/switch', {
        method: 'POST',
        signal: ctl.signal,
        json: { provider: from.provider, sessionId: from.id, toProvider: props.to, mode, cwd: from.cwd },
      });
      const choice = { model: props.choice.model, effort: effort() };
      if (choice.model) setModelChoice(props.to, choice);
      updateTab(props.tabKey, {
        session: { provider: props.to, id: '', title: '', cwd: from.cwd, model: '', firstTimestamp: '', lastActivity: '' },
        view: 'chat',
        launch: undefined,
        handoff: { id: res.handoffId, text: res.handoff, fromProvider: from.provider, fromSessionId: from.id },
      });
      closeDialog();
    } catch (e) {
      if (!ctl.signal.aborted) setError(errorText(e));
    } finally {
      if (controller === ctl) stop();
    }
  };

  const cancel = () => {
    if (waiting()) stop();
    else closeDialog();
  };
  const efforts = () => modelInfo(props.to, props.choice.model)?.efforts ?? [];

  return (
    <Modal label={'Passa a ' + providerLabel[props.to]} class="dialog switch" onClose={() => (stop(), closeDialog())}>
      <header class="dialog-head">
        <span class={'dialog-icon ' + props.to}>
          <Icon name="swap" size={18} />
        </span>
        <div>
          <h2>Passa a {providerLabel[props.to]}</h2>
          <p class="muted">
            {props.choice.model ? modelLabel(props.to, props.choice.model) : 'Modello predefinito'} · stessa cartella, nuova conversazione
          </p>
        </div>
      </header>
      <Show when={efforts().length > 1 && !waiting()}>
        <div class="dialog-row" role="group" aria-label="Ragionamento">
          <span class="field-hint">Ragionamento</span>
          <div class="seg small">
            <For each={efforts()}>
              {(e) => (
                <button type="button" aria-pressed={effort() === e} onClick={() => setEffort(e)}>
                  {effortLabel(e)}
                </button>
              )}
            </For>
          </div>
        </div>
      </Show>
      <Show
        when={waiting()}
        fallback={
          <div class="choices">
            <button type="button" class="choice" onClick={() => void start('handoff')}>
              <Icon name="edit" size={18} />
              <span>
                <strong>Il vecchio agente scrive il passaggio di consegne</strong>
                <small>{from ? providerLabel[from.provider] : 'L’agente'} riassume il lavoro per {providerLabel[props.to]}. Richiede 1-3 minuti.</small>
              </span>
            </button>
            <button type="button" class="choice" onClick={() => void start('transcript')}>
              <Icon name="file" size={18} />
              <span>
                <strong>Il nuovo agente legge la conversazione</strong>
                <small>Immediato: {providerLabel[props.to]} riceve il percorso della vecchia trascrizione. Usalo se i token sono finiti.</small>
              </span>
            </button>
          </div>
        }
      >
        <div class="progress" role="status" aria-live="polite">
          <span class="spinner" aria-hidden="true" />
          <span class="grow">
            {waiting() === 'handoff' ? (from ? providerLabel[from.provider] : 'L’agente') + ' sta scrivendo il passaggio di consegne…' : 'Preparo il passaggio…'}
          </span>
          <span class="mono">{clock(seconds())}</span>
        </div>
      </Show>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={cancel}>
          Annulla
        </button>
      </footer>
    </Modal>
  );
}
