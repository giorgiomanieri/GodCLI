import { createEffect, createSignal, lazy, on, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { setView } from '@/store';
import { attentionFor, forgetTerminal, rememberTerminal, terminalFor } from '@/terminals';
import type { Session, TerminalInfo } from '@/types';
import { Kbd } from '@/ui';

// xterm is loaded the first time a terminal is shown.
const TerminalView = lazy(() => import('@/TerminalView').then((m) => ({ default: m.TerminalView })));

/**
 * The terminal view of a session: the terminal the chat runs it in when there
 * is one, else a new terminal that resumes the session.
 */
export function TerminalPane(props: { session: Session; visible: boolean }) {
  const provider = props.session.provider;
  const id = props.session.id;
  const [attached, setAttached] = createSignal<string>();
  const [error, setError] = createSignal('');
  const [closed, setClosed] = createSignal('');
  const [busy, setBusy] = createSignal(false);

  const connect = async (fresh: boolean) => {
    setBusy(true);
    setError('');
    setClosed('');
    try {
      const known = fresh ? undefined : terminalFor(provider, id);
      let target: string | undefined;
      if (known) {
        const list = await api<TerminalInfo[]>('/terminals');
        if (list.some((t) => t.id === known && !t.exited)) target = known;
      }
      if (!target) {
        const t = await api<TerminalInfo>('/terminals', { method: 'POST', json: { kind: provider, dir: props.session.cwd, resume: id } });
        rememberTerminal(provider, id, t.id);
        target = t.id;
      }
      setAttached(target);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  onMount(() => void connect(false));
  // The chat started (or the server pointed at) another terminal for this session: show that one.
  createEffect(
    on(
      () => terminalFor(provider, id),
      (t) => {
        if (t && t !== attached() && !busy()) {
          setClosed('');
          setAttached(t);
        }
      },
      { defer: true },
    ),
  );

  const onClosed = (reason: string) => {
    forgetTerminal(provider, id);
    setClosed(reason || t('term.closed'));
  };

  return (
    <div class="term-pane" classList={{ hidden: !props.visible }}>
      <Show when={attentionFor(provider, id)}>
        {(a) => (
          <div class="term-bar">
            <Icon name="alert" />
            <span class="banner-text">{t('term.answerHere', { reason: a().reason })}</span>
            <button class="btn" onClick={() => setView('chat')}>
              {t('common.backToChat')} <Kbd keys="Ctrl+`" />
            </button>
          </div>
        )}
      </Show>
      <Show when={closed()}>
        <div class="term-bar neutral">
          <span class="banner-text">{closed()}</span>
          <button class="btn primary" disabled={busy()} onClick={() => void connect(true)}>
            {t('term.resume')}
          </button>
        </div>
      </Show>
      <Show when={error()}>
        <div class="term-bar danger" role="alert">
          <Icon name="alert" />
          <span class="banner-text">{error()}</span>
          <button class="btn" disabled={busy()} onClick={() => void connect(false)}>
            {t('common.retry')}
          </button>
        </div>
      </Show>
      <Show
        when={attached()}
        keyed
        fallback={
          <div class="term-status">
            <Show when={busy()}>
              <span class="spinner" aria-hidden="true" /> {t('term.opening')}
            </Show>
          </div>
        }
      >
        {(tid) => <TerminalView id={tid} visible={props.visible} onClosed={onClosed} />}
      </Show>
    </div>
  );
}
