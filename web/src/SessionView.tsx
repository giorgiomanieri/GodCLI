import { createEffect, createSignal, on, onCleanup, Show } from 'solid-js';

import { useConversation } from '@/conversationState';
import { Conversation } from '@/Conversation';
import { SessionHeader, type HeaderState } from '@/SessionHeader';
import { setControls, setView, view } from '@/store';
import { rememberTerminal } from '@/terminals';
import { TerminalPane } from '@/TerminalPane';
import type { Session } from '@/types';

/** A session: its header, and its chat or terminal, two views of the same thing. */
export function SessionView(props: { session: Session }) {
  const c = useConversation(() => props.session);
  const [terminalUsed, setTerminalUsed] = createSignal(false);

  // The terminal is opened on first use and then kept, hidden, while the session stays.
  createEffect(on(() => props.session.id, (_current, previous) => previous !== '' && setTerminalUsed(false)));
  createEffect(() => view() === 'terminal' && props.session.id && setTerminalUsed(true));

  createEffect(() => setControls({ working: c.activity().state !== 'idle', stop: () => void c.stop() }));
  onCleanup(() => setControls(undefined));

  const state = (): HeaderState => {
    if (!props.session.id) return { kind: 'new' };
    if (c.needsYou()) return { kind: 'waiting' };
    if (c.activity().state === 'working') return { kind: 'working', tool: c.activity().tool };
    return { kind: 'idle' };
  };

  const openTerminal = (terminalId: string) => {
    rememberTerminal(props.session.provider, props.session.id, terminalId);
    setView('terminal');
  };

  return (
    <section class="session">
      <SessionHeader session={props.session} state={state()} />
      <div class="session-body">
        <Conversation c={c} session={props.session} hidden={view() === 'terminal'} onOpenTerminal={openTerminal} />
        <Show when={terminalUsed() && props.session.id} keyed>
          {(_id) => <TerminalPane session={props.session} visible={view() === 'terminal'} />}
        </Show>
      </div>
    </section>
  );
}
