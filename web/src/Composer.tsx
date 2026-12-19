import { createEffect, createSignal, on, onCleanup, onMount, Show } from 'solid-js';

import { modelChoice } from '@/agents';
import { AttachmentStrip } from '@/AttachmentStrip';
import { QueueStrip, ScheduleButton, ScheduledStrip, VoiceButton } from '@/ComposerExtras';
import { ExtrasIcon } from '@/ExtrasIcons';
import { draftApi, loadVoice, queueApi, scheduledApi, sessionOfKey, useSessionExtras } from '@/extras';
import { errorText } from '@/format';
import { IMAGE_TYPES, imageFiles, useAttachments } from '@/attachments';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { continueList } from '@/listContinuation';
import { CodeModeSwitch } from '@/CodeModeSwitch';
import { ModelPicker } from '@/ModelPicker';
import { providerLabel, type Asset, type ModelChoice, type Provider } from '@/types';
import { Kbd } from '@/ui';

const MAX_HEIGHT = 240;
const DRAFT_SAVE_MS = 700;
/** What was typed in each session and not sent yet (also kept on the server, see extras drafts). */
const drafts = new Map<string, string>();

/**
 * The message box: Enter sends, Shift+Enter starts a new line (continuing
 * lists), Esc or Stop interrupts the turn. While a request card waits, Enter
 * and Esc on an empty box are left to the card. While the agent works, Enter
 * queues the message on the server (sent in order when the turn ends); the
 * clock schedules it, the microphone dictates, and the draft follows the user
 * to other devices.
 */
export function Composer(props: {
  /** The session's id, once it exists (Code Mode is chosen per session). */
  sessionId?: string;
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
  const extras = useSessionExtras(() => props.sessionKey);
  const [extrasError, setExtrasError] = createSignal('');
  const session = () => sessionOfKey(props.sessionKey);
  /** Messages go to the server's queue while the agent works. */
  const queueing = () => props.working && !!session();
  let area!: HTMLTextAreaElement;
  let picker!: HTMLInputElement;
  let saveTimer: ReturnType<typeof setTimeout> | undefined;
  let pendingSave: { key: string; text: string } | undefined;
  /** The user typed since the session was shown: a draft read later from the server does not replace it. */
  let typed = false;
  let draftGen = 0;

  const flushDraft = () => {
    clearTimeout(saveTimer);
    if (pendingSave) void draftApi.put(pendingSave.key, pendingSave.text).catch(() => {});
    pendingSave = undefined;
  };
  const saveDraft = (key: string, value: string) => {
    drafts.set(key, value);
    pendingSave = { key, text: value };
    clearTimeout(saveTimer);
    saveTimer = setTimeout(flushDraft, DRAFT_SAVE_MS);
  };
  const forgetDraft = (key: string) => {
    drafts.delete(key);
    clearTimeout(saveTimer);
    pendingSave = undefined;
    void draftApi.put(key, '').catch(() => {});
  };
  const loadDraft = (key: string) => {
    typed = false;
    const gen = ++draftGen;
    draftApi
      .get(key)
      .then((d) => {
        if (gen !== draftGen || typed || props.sessionKey !== key) return;
        if (d.text !== text()) update(d.text);
        drafts.set(key, d.text);
      })
      .catch(() => {});
  };
  onMount(() => void loadVoice());
  onCleanup(flushDraft);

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
        setExtrasError('');
        void extras.refresh();
        if (prev === undefined) {
          update(drafts.get(key) ?? '');
          return loadDraft(key);
        }
        // A new session that just got its id keeps what is typed.
        if (prev.endsWith(':new')) {
          if (text()) {
            forgetDraft(prev);
            saveDraft(key, text());
          }
          return;
        }
        if (pendingSave?.key === prev) flushDraft();
        drafts.set(prev, text());
        update(drafts.get(key) ?? '');
        loadDraft(key);
      },
    ),
  );
  createEffect(() => {
    props.sessionKey;
    if (props.active) queueMicrotask(() => area.focus());
  });

  const canSend = () => (!!text().trim() || files.ready().length > 0) && !sending() && !files.uploading();

  const clearSent = () => {
    update('');
    files.clear();
    forgetDraft(props.sessionKey);
  };

  /** Puts the message in the session's queue on the server. */
  const enqueue = async (value: string) => {
    const s = session();
    if (!s) return;
    try {
      const item = await queueApi.add(
        s.provider,
        s.sessionId,
        value,
        files.ready().map((a) => a.path),
      );
      extras.setQueue([...extras.queue(), item]);
      clearSent();
      setExtrasError('');
    } catch (e) {
      setExtrasError(errorText(e));
    }
  };

  const schedule = async (at: Date): Promise<boolean> => {
    const s = session();
    const value = text().trim();
    if (!s || !value) return false;
    await scheduledApi.add(s.provider, s.sessionId, value, at);
    clearSent();
    void extras.refresh();
    return true;
  };

  /** Puts dictated text at the cursor, with a space where needed. */
  const insertText = (spoken: string) => {
    const start = area.selectionStart ?? area.value.length;
    const end = area.selectionEnd ?? start;
    const before = area.value.slice(0, start);
    const after = area.value.slice(end);
    const piece = (before && !/\s$/.test(before) ? ' ' : '') + spoken + (after && !/^\s/.test(after) ? ' ' : '');
    update(before + piece + after, (before + piece).length);
    typed = true;
    saveDraft(props.sessionKey, area.value);
    area.focus();
  };

  const submit = async () => {
    const value = text().trim();
    if (value === '/clear' && props.canClear && !files.items().length) {
      update('');
      props.onClear();
      return;
    }
    if (!canSend()) return;
    setSending(true);
    if (queueing()) {
      try {
        await enqueue(value);
      } finally {
        setSending(false);
        area.focus();
      }
      return;
    }
    try {
      // Model and effort only matter for a send that starts the CLI.
      const choice = props.running ? undefined : modelChoice(props.provider);
      if (await props.onSend(value, files.ready(), choice)) clearSent();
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
      <ScheduledStrip items={extras.scheduled()} onChange={() => void extras.refresh()} onError={setExtrasError} />
      <QueueStrip items={extras.queue()} error={extras.queueError()} onChange={() => void extras.refresh()} onError={setExtrasError} />
      <Show when={extrasError()}>
        <p class="xq-error" role="alert">
          {extrasError()}
          <button type="button" class="icon-btn sm" onClick={() => setExtrasError('')} aria-label={t('common.close')}>
            <Icon name="close" size={12} />
          </button>
        </p>
      </Show>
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
        onInput={(e) => {
          update(e.currentTarget.value);
          typed = true;
          saveDraft(props.sessionKey, e.currentTarget.value);
        }}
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
        <VoiceButton onText={insertText} onError={setExtrasError} />
        <ScheduleButton canSchedule={!!session()} hasText={!!text().trim()} onSchedule={schedule} />
        <ModelPicker provider={props.provider} running={props.running} fixed={props.fixedModel} exists={props.exists} onOtherAgent={props.onOtherAgent} />
        <Show when={props.provider === 'claude'}>
          <CodeModeSwitch sessionId={props.sessionId} compact />
        </Show>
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
          <Show when={queueing() && canSend()}>
            <button type="submit" class="btn" title={t('extras.queue.addTitle', { agent: providerLabel[props.provider] })}>
              <ExtrasIcon name="queue" /> {t('extras.queue.add')}
            </button>
          </Show>
          <button type="button" class="btn stop" onClick={() => props.onStop()} title={t('composer.stopTitle')}>
            <Icon name="stop" /> {t('composer.stop')}
          </button>
        </Show>
      </div>
    </form>
  );
}
