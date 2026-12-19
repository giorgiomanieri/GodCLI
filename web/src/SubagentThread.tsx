import { Show } from 'solid-js';

import { Icon } from '@/icons';
import { MessageList } from '@/MessageList';
import { usePagedMessages } from '@/pagedMessages';

/** The messages of one subagent, older pages on request, drawn like the conversation. */
export function SubagentThread(props: { sessionId: string; agentId: string; cwd: string }) {
  const p = usePagedMessages(() => '/sessions/claude/' + encodeURIComponent(props.sessionId) + '/subagents/' + encodeURIComponent(props.agentId) + '/messages');
  return (
    <div class="subagent-thread">
      <div class="subagent-bar">
        <Show when={p.hasMore()}>
          <button type="button" class="btn ghost sm" disabled={p.loading()} onClick={() => void p.older()}>
            Messaggi precedenti
          </button>
        </Show>
        <button type="button" class="icon-btn sm" disabled={p.loading()} onClick={() => void p.refresh()} aria-label="Aggiorna i messaggi del sottoagente" title="Aggiorna">
          <Icon name="refresh" size={14} />
        </button>
      </div>
      <MessageList messages={p.messages()} cwd={props.cwd} sessionId={props.sessionId} />
      <Show when={p.loading()}>
        <p class="subagent-note">
          <span class="spinner" aria-hidden="true" /> Carico…
        </p>
      </Show>
      <Show when={!p.loading() && !p.error() && !p.messages().length}>
        <p class="subagent-note">Nessun messaggio, per ora.</p>
      </Show>
      <Show when={p.error()}>
        <p class="subagent-note error" role="alert">
          {p.error()}
        </p>
      </Show>
    </div>
  );
}
