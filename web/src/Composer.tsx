import { createEffect, createSignal, on, Show } from 'solid-js';

import { modelChoice } from '@/agents';
import { AttachmentStrip } from '@/AttachmentStrip';
import { IMAGE_TYPES, imageFiles, useAttachments } from '@/attachments';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { continueList } from '@/listContinuation';
import { ModelPicker } from '@/ModelPicker';
import { providerLabel, type Asset, type ModelChoice, type Provider } from '@/types';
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
  inputId: string;
  provider: Provider;
  working: boolean;
  cardWaiting: boolean;
  active: boolean;
  /** The conversation exists already. */
  exists: boolean;
  /** Its CLI runs: model and effort are fixed. */
  running: boolean;
  /** What the running CLI was started with. */
  fixedModel?: string;
  /** "/clear" alone asks to clear the context instead of being sent. */
  canClear: boolean;
  onSend: (text: string, images: Asset[], choice: ModelChoice | undefined) => Promise<boolean>;
  onStop: () => void;
  onClear: () => void;
  onOtherAgent: (to: Provider, choice: ModelChoice) => void;
}) {
  const [text, setText] = createSignal('');
  const [sending, setSending] = createSignal(false);
  const [dragging, setDragging] = createSignal(false);
  const files = useAttachments();
  let area!: HTMLTextAreaElement;
  let picker!: HTMLInputElement;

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

  const canSend = () => (!!text().trim() || files.ready().length > 0) && !sending() && !files.uploading();

  const submit = async () => {
    const value = text().trim();
    if (value === '/clear' && props.canClear && !files.items().length) {
      update('');
      props.onClear();
      return;
    }
    if (!canSend()) return;
    setSending(true);
    try {
      // Model and effort only matter for a send that starts the CLI.
      const choice = props.running ? undefined : modelChoice(props.provider);
      if (await props.onSend(value, files.ready(), choice)) {
        update('');
        files.clear();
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
      if (!text().trim() && !files.ready().length) {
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

  const onPaste = (e: ClipboardEvent) => {
    const list = imageFiles(e.clipboardData);
    if (!list.length) return;
    e.preventDefault();
    files.add(list);
  };
  const hasFiles = (e: DragEvent) => !!e.dataTransfer && Array.from(e.dataTransfer.types).includes('Files');

  return (
    <form
      class="composer"
      classList={{ dragging: dragging() }}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
      onDragOver={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={(e) => {
        if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) setDragging(false);
      }}
      onDrop={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        setDragging(false);
        files.add(imageFiles(e.dataTransfer));
        area.focus();
      }}
    >
      <AttachmentStrip a={files} />
      <label class="visually-hidden" for={props.inputId}>
        {t('composer.label', { agent: providerLabel[props.provider] })}
      </label>
      <textarea
        id={props.inputId}
        data-composer
        ref={area}
        rows={1}
        placeholder={t('composer.placeholder', { agent: providerLabel[props.provider] })}
        onInput={(e) => update(e.currentTarget.value)}
        onKeyDown={onKeyDown}
        onPaste={onPaste}
      />
      <Show when={dragging()}>
        <div class="drop-hint" aria-hidden="true">
          <Icon name="image" size={18} /> {t('composer.drop')}
        </div>
      </Show>
      <div class="composer-bar">
        <input
          ref={picker}
          type="file"
          accept={IMAGE_TYPES.join(',')}
          multiple
          class="visually-hidden"
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => {
            files.add(Array.from(e.currentTarget.files ?? []));
            e.currentTarget.value = '';
          }}
        />
        <button type="button" class="icon-btn" onClick={() => picker.click()} aria-label={t('composer.attach')} title={t('composer.attachTitle')}>
          <Icon name="paperclip" size={17} />
        </button>
        <ModelPicker provider={props.provider} running={props.running} fixed={props.fixedModel} exists={props.exists} onOtherAgent={props.onOtherAgent} />
        <span class="composer-hint">
          <Kbd keys="Enter" /> {t('composer.toSend')} · <Kbd keys="Shift+Enter" /> {t('composer.newline')}
          <Show when={props.working}>
            {' · '}
            <Kbd keys="Esc" /> {t('composer.interrupts')}
          </Show>
        </span>
        <Show
          when={props.working}
          fallback={
            <button type="submit" class="btn primary" disabled={!canSend()} title={files.uploading() ? t('composer.waitUploads') : t('composer.sendTitle')}>
              <Icon name="send" /> {t('composer.send')}
            </button>
          }
        >
          <button type="button" class="btn stop" onClick={() => props.onStop()} title={t('composer.stopTitle')}>
            <Icon name="stop" /> {t('composer.stop')}
          </button>
        </Show>
      </div>
    </form>
  );
}
