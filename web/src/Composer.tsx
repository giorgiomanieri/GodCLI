import { createSignal, Show } from 'solid-js';

import { continueList } from '@/listContinuation';
import { providerLabel, type Provider } from '@/types';

const MAX_HEIGHT = 240;

/** The message box under the conversation: Enter sends, Shift+Enter starts a new line (continuing lists), Stop interrupts the turn. */
export function Composer(props: {
  provider: Provider;
  working: boolean;
  onSend: (text: string) => Promise<boolean>;
  onStop: () => void;
}) {
  const [text, setText] = createSignal('');
  const [sending, setSending] = createSignal(false);
  let area!: HTMLTextAreaElement;

  const resize = () => {
    area.style.height = 'auto';
    area.style.height = `${Math.min(area.scrollHeight, MAX_HEIGHT)}px`;
  };

  const update = (value: string, cursor?: number) => {
    area.value = value;
    if (cursor !== undefined) area.setSelectionRange(cursor, cursor);
    setText(value);
    resize();
  };

  const submit = async () => {
    const value = text().trim();
    if (!value || sending()) return;
    setSending(true);
    try {
      if (await props.onSend(value)) update('');
    } finally {
      setSending(false);
      area.focus();
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Enter' || e.isComposing) return;
    if (!e.shiftKey) {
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
        value={text()}
        placeholder={`Scrivi a ${providerLabel[props.provider]}… (Invio invia, Maiusc+Invio va a capo)`}
        onInput={(e) => update(e.currentTarget.value)}
        onKeyDown={onKeyDown}
      />
      <Show when={props.working}>
        <button type="button" class="stop" onClick={() => props.onStop()} title="Ferma il turno in corso (Esc)">
          Ferma
        </button>
      </Show>
      <button type="submit" class="primary" disabled={!text().trim() || sending()}>
        Invia
      </button>
    </form>
  );
}
