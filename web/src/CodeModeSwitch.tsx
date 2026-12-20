import { createEffect, createSignal, on, Show, type JSX } from 'solid-js';

import { agentCfg, codeModeForNewSession, setCodeModeForNewSession, type CodeMode } from '@/agentcfg';
import { openCodeModeRestart } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';

/**
 * Claude's Code Mode for one session (sessionId), or, without one, for the
 * new session about to start: that choice is read with codeModeForNewSession()
 * and sent as "codeMode" with the first message. Changing a running session's
 * mode closes its idle terminal; the next message starts Claude again with it.
 * Turning it on asks to restart the session (handoff to a new one in Code Mode):
 * Claude ignores it in a session that started without it.
 */
export function CodeModeSwitch(props: { sessionId?: string; compact?: boolean }): JSX.Element {
  const [state, setState] = createSignal<CodeMode>();
  const [note, setNote] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  createEffect(
    on(
      () => props.sessionId,
      (sid) => {
        setNote('');
        agentCfg
          .codeMode(sid || undefined)
          .then((s) => setState(s))
          .catch(() => setState(undefined));
      },
    ),
  );
  const checked = () => (props.sessionId ? !!state()?.enabled : codeModeForNewSession() ?? !!state()?.general);
  const toggle = async () => {
    const next = !checked();
    if (!props.sessionId) {
      setCodeModeForNewSession(next);
      setNote(t('agentcfg.cm.newSession'));
      return;
    }
    // Claude does not take up Code Mode in a session that started without it: the session restarts.
    if (next && openCodeModeRestart(props.sessionId)) return;
    setBusy(true);
    try {
      const r = await agentCfg.setCodeMode(next, props.sessionId);
      setState(r.codeMode);
      setNote(r.waiting ? t('agentcfg.cm.afterTurn') : t('agentcfg.cm.nextMessage'));
    } catch (e) {
      setNote(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const label = () => t('agentcfg.cm.switchTitle', { state: checked() ? t('agentcfg.cm.on') : t('agentcfg.cm.off') });
  return (
    <span class="acfg-cm" classList={{ compact: !!props.compact }}>
      <button type="button" role="switch" class="acfg-cm-switch" aria-checked={checked()} classList={{ on: checked() }} disabled={busy() || !state()} title={label()} aria-label={label()} onClick={() => void toggle()}>
        <Icon name="tool" size={14} />
        <span>{t('agentcfg.cm.label')}</span>
        <span class="acfg-cm-knob" aria-hidden="true" />
      </button>
      <Show when={note()}>
        <span class={props.compact ? 'visually-hidden' : 'acfg-cm-note'} role="status">
          {note()}
        </span>
      </Show>
    </span>
  );
}
