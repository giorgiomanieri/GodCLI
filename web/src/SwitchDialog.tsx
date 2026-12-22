import { createSignal, For, onCleanup, Show } from 'solid-js';

import { api } from '@/api';
import { setCodeModeForNewSession } from '@/agentcfg';
import { effortLabel, modelInfo, modelLabel, setEffort as saveEffort, setModel } from '@/agents';
import { closeDialog } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { liveSession } from '@/sessionActions';
import { replaceOnSwitch } from '@/sidebarState';
import { tabByKey, updateTab } from '@/tabs';
import { providerLabel, type ModelChoice, type Provider, type SwitchMode, type SwitchResult } from '@/types';
import { Modal } from '@/ui';

const clock = (s: number) => Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');

/**
 * "Passa a Codex/Claude": the old agent writes a handoff, or the new one is
 * told to read the old transcript; then the tab opens an empty conversation
 * with the new agent, the handoff waiting for the first message.
 */
export function SwitchDialog(props: { tabKey: string; to: Provider; choice: ModelChoice; codeMode?: boolean }) {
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
      const { model } = props.choice;
      if (model) {
        if (effort() !== props.choice.effort) saveEffort(props.to, model, effort());
        else setModel(props.to, model);
      }
      // A restart for Code Mode: the new session starts with it.
      if (props.codeMode) setCodeModeForNewSession(true);
      // The new session takes the old one's place: same name, same nesting; the old one goes to the trash.
      const old = liveSession(from);
      replaceOnSwitch(props.tabKey, old);
      updateTab(props.tabKey, {
        session: { provider: props.to, id: '', title: old.customTitle || old.title || '', cwd: from.cwd, model: '', firstTimestamp: '', lastActivity: '' },
        view: 'chat',
        launch: undefined,
        pick: undefined,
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
    <Modal label={props.codeMode ? t('switch.cmTitle') : t('common.switchTo', { agent: providerLabel[props.to] })} class="dialog switch-dialog" onClose={() => (stop(), closeDialog())}>
      <header class="dialog-head">
        <span class={'dialog-icon ' + props.to}>
          <Icon name="swap" size={18} />
        </span>
        <div>
          <h2>{props.codeMode ? t('switch.cmTitle') : t('common.switchTo', { agent: providerLabel[props.to] })}</h2>
          <p class="muted">
            {props.codeMode
              ? t('switch.cmSub')
              : t('switch.sub', { model: props.choice.model ? modelLabel(props.to, props.choice.model) : t('picker.defaultModel') })}
          </p>
        </div>
      </header>
      <Show when={efforts().length > 1 && !waiting() && !props.codeMode}>
        <div class="dialog-row" role="group" aria-label={t('common.reasoning')}>
          <span class="field-hint">{t('common.reasoning')}</span>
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
            <button type="button" class="choice" onClick={() => void start(props.codeMode ? 'haiku' : 'handoff')}>
              <Icon name="edit" size={18} />
              <span>
                <strong>{props.codeMode ? t('switch.cmRestart') : t('switch.handoffTitle')}</strong>
                <small>
                  {props.codeMode
                    ? t('switch.cmRestartDesc')
                    : t('switch.handoffDesc', { from: from ? providerLabel[from.provider] : t('switch.theAgent'), to: providerLabel[props.to] })}
                </small>
              </span>
            </button>
            <Show when={!props.codeMode}>
              <button type="button" class="choice" onClick={() => void start('transcript')}>
                <Icon name="file" size={18} />
                <span>
                  <strong>{t('switch.readTitle')}</strong>
                  <small>{t('switch.readDesc', { to: providerLabel[props.to] })}</small>
                </span>
              </button>
            </Show>
          </div>
        }
      >
        <div class="progress" role="status" aria-live="polite">
          <span class="spinner" aria-hidden="true" />
          <span class="grow">
            {waiting() === 'haiku' ? t('switch.haikuWriting') : waiting() === 'handoff' ? t('switch.writing', { agent: from ? providerLabel[from.provider] : t('switch.theAgent') }) : t('switch.preparing')}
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
          {t('common.cancel')}
        </button>
      </footer>
    </Modal>
  );
}
