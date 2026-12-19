import { createEffect, createSignal, on, Show } from 'solid-js';

import { Icon } from '@/icons';
import { continueList } from '@/listContinuation';
import { providerLabel, type Provider } from '@/types';
import { Kbd } from '@/ui';

const MAX_HEIGHT = 240;
/** What was typed in each session and not sent yet. */
const drafts = new Map<string, string>();

/**
 * The message box: Enter sends, Shift+Enter starts a new line (continuing
 * lists), Esc or Stop interrupts the turn. While a request card waits, Enter
 * and Esc on an empty box are left to the card.
 */
export function Composer(props: {
  sessionKey: string;
  provider: Provider;
  working: boolean;
  cardWaiting: boolean;
  active: boolean;
  onSend: (text: string) => Promise<boolean>;
  onStop: () => void;
}) {
  const [text, setText] = createSignal('');
  const [sending, setSending] = createSignal(false);
  let area!: HTMLTextAreaElement;

  const resize = () => {
    area.style.height = 'auto';
    area.style.height = Math.min(area.scrollHeight, MAX_HEIGHT) + 'px';
  };

  const update = (value: string, cursor?: number) => {
    area.value = value;
    if (cursor !== undefined) area.setSelectionRange(cursor, cursor);
    setText(value);
    resize();
  };

  createEffect(
    on(
      () => props.sessionKey,
      (key, prev) => {
        if (prev === undefined) return update(drafts.get(key) ?? '');
        // A new session that just got its id keeps what is typed.
        if (prev.endsWith(':new')) return;
        drafts.set(prev, text());
        update(drafts.get(key) ?? '');
      },
    ),
  );
  createEffect(() => {
    props.sessionKey;
    if (props.active) queueMicrotask(() => area.focus());
  });

  const submit = async () => {
    const value = text().trim();
    if (!value || sending()) return;
    setSending(true);
    try {
      if (await props.onSend(value)) {
        update('');
        drafts.delete(props.sessionKey);
      }
    } finally {
      setSending(false);
      area.focus();
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.isComposing) return;
    if (e.key === 'Escape') {
      if (props.working && !props.cardWaiting) {
        e.preventDefault();
        props.onStop();
      }
      return;
    }
    if (e.key !== 'Enter') return;
    if (!e.shiftKey) {
      if (!text().trim()) {
        if (!props.cardWaiting) e.preventDefault();
        return;
      }
      e.preventDefault();
      void submit();
      return;
    }
    const next = continueList(area.value, area.selectionStart, area.selectionEnd);
    if (next) {
      e.preventDefault();
      update(next.value, next.cursor);
    }
  };

  return (
    <form
      class="composer"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <label class="visually-hidden" for="composer-input">
        Messaggio per {providerLabel[props.provider]}
      </label>
      <textarea
        id="composer-input"
        ref={area}
        rows={1}
        placeholder={'Scrivi a ' + providerLabel[props.provider] + '… (Invio per inviare)'}
        onInput={(e) => update(e.currentTarget.value)}
        onKeyDown={onKeyDown}
      />
      <div class="composer-bar">
        <span class="composer-hint">
          <Kbd keys="Invio" /> per inviare · <Kbd keys="Maiusc+Invio" /> a capo
          <Show when={props.working}>
            {' · '}
            <Kbd keys="Esc" /> interrompe
          </Show>
        </span>
        <Show
          when={props.working}
          fallback={
            <button type="submit" class="btn primary" disabled={!text().trim() || sending()} title="Invia (Invio)">
              <Icon name="send" /> Invia
            </button>
          }
        >
          <button type="button" class="btn stop" onClick={() => props.onStop()} title="Interrompi il turno in corso (Esc)">
            <Icon name="stop" /> Ferma
          </button>
        </Show>
      </div>
    </form>
  );
}
