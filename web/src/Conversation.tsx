import { createEffect, createSignal, For, on, Show } from 'solid-js';

import type { ConversationState } from '@/conversationState';
import { Composer } from '@/Composer';
import { folderName } from '@/format';
import { Icon } from '@/icons';
import { MessageList } from '@/MessageList';
import { PermissionDock } from '@/PermissionCard';
import { providerLabel, type Session } from '@/types';
import { ProviderBadge } from '@/ui';

/** The chat of a session: messages in a reading column, and the requests, banners and composer pinned under them. */
export function Conversation(props: { c: ConversationState; session: Session; hidden: boolean; onOpenTerminal: (terminalId: string) => void }) {
  let scroller!: HTMLDivElement;
  const [pinned, setPinned] = createSignal(true);
  const c = props.c;

  const scrollToBottom = () => queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight));

  // Another session starts at the bottom.
  createEffect(on(() => props.session.id, (_current, previous) => previous !== '' && setPinned(true)));
  // Stay at the bottom while the user is there.
  createEffect(
    on([c.messages, c.pending, c.permissions, c.activity, c.attention, () => props.hidden], () => {
      if (pinned() && !props.hidden) scrollToBottom();
    }),
  );
  const onScroll = () => setPinned(scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 48);

  const older = async () => {
    const before = scroller.scrollHeight;
    await c.older();
    queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight - before));
  };

  const sessionKey = () => props.session.provider + ':' + (props.session.id || props.session.cwd + ':new');
  const working = () => c.activity().state !== 'idle';

  return (
    <div class="chat" classList={{ hidden: props.hidden }}>
      <div class="scroller" ref={scroller} onScroll={onScroll}>
        <div class="column messages">
          <Show when={c.hasMore()}>
            <button class="btn ghost older" disabled={c.loading()} onClick={older}>
              Messaggi precedenti
            </button>
          </Show>
          <Show when={!props.session.id && !c.pending().length}>
            <div class="new-hero">
              <ProviderBadge provider={props.session.provider} />
              <h2>Nuova sessione in {folderName(props.session.cwd)}</h2>
              <p>Scrivi il primo messaggio qui sotto: la sessione parte quando lo invii.</p>
              <p class="muted mono" title={props.session.cwd}>
                {props.session.cwd}
              </p>
            </div>
          </Show>
          <MessageList messages={c.messages()} cwd={props.session.cwd} />
          <For each={c.pending()}>
            {(m) => (
              <div class="msg user pending" title="Invio in corso">
                {m.content}
              </div>
            )}
          </For>
          <Show when={c.activity().state === 'working'}>
            <div class="working" role="status">
              <span class="spinner" aria-hidden="true" />
              {providerLabel[props.session.provider]} sta lavorando{c.activity().tool ? ' · ' + c.activity().tool : '…'}
            </div>
          </Show>
        </div>
      </div>
      <div class="dock">
        <Show when={!pinned()}>
          <button
            class="jump"
            onClick={() => {
              setPinned(true);
              scrollToBottom();
            }}
            aria-label="Vai agli ultimi messaggi"
            title="Vai agli ultimi messaggi"
          >
            <Icon name="arrowDown" />
          </button>
        </Show>
        <div class="column dock-column">
          <Show when={c.attention()}>
            {(a) => (
              <div class="banner attention" role="alert">
                <Icon name="terminal" size={18} />
                <div class="banner-text">
                  <strong>Serve una risposta nel terminale</strong>
                  <span>{a().reason}. Rispondi lì, poi torna alla chat.</span>
                </div>
                <button class="btn primary" onClick={() => props.onOpenTerminal(a().terminalId)}>
                  Apri terminale
                </button>
                <button class="icon-btn" aria-label="Nascondi l’avviso" title="Nascondi" onClick={() => c.dismissAttention()}>
                  <Icon name="close" />
                </button>
              </div>
            )}
          </Show>
          <Show when={c.error()}>
            <div class="banner error" role="alert">
              <Icon name="alert" size={18} />
              <span class="banner-text">{c.error()}</span>
              <button class="icon-btn" aria-label="Chiudi l’errore" onClick={() => c.setError('')}>
                <Icon name="close" />
              </button>
            </div>
          </Show>
          <PermissionDock requests={c.permissions()} onRespond={c.answer} />
          <Composer
            sessionKey={sessionKey()}
            provider={props.session.provider}
            working={working()}
            cardWaiting={c.permissions().length > 0}
            active={!props.hidden}
            onSend={c.send}
            onStop={() => void c.stop()}
          />
        </div>
      </div>
    </div>
  );
}
