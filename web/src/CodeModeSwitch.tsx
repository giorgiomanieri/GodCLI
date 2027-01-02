import { createEffect, createSignal, on, Show, type JSX } from 'solid-js';

import { agentCfg, codeModeForNewSession, setCodeModeForNewSession, type CodeMode } from '@/agentcfg';
import { openCodeModeRestart, openTerminalDialog } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { settingUp, setupDone } from '@/setup';

/** Installs Git for Windows (Code Mode needs it there) in a terminal window. */
export async function installGitForCodeMode(): Promise<void> {
  const r = await agentCfg.installGit();
  openTerminalDialog(r.terminalId, t('agentcfg.cm.gitTitle'));
}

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
  // Git for Windows arrived: Code Mode no longer lacks it.
  createEffect(on(setupDone, () => void agentCfg.codeMode(props.sessionId || undefined).then(setState, () => undefined), { defer: true }));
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
      <Show when={state()?.needsGit && checked() && !settingUp('git')}>
        <button type="button" class="btn sm ghost acfg-cm-git" title={t('agentcfg.cm.needsGit')} onClick={() => void installGitForCodeMode().catch((e) => setNote(errorText(e)))}>
          <Icon name="alert" size={14} />
          <span classList={{ 'visually-hidden': !!props.compact }}>{t('agentcfg.cm.needsGitShort')}</span>
        </button>
      </Show>
      <Show when={note()}>
        <span class={props.compact ? 'visually-hidden' : 'acfg-cm-note'} role="status">
          {note()}
        </span>
      </Show>
    </span>
  );
}
