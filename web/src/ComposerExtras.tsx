import { createSignal, For, onCleanup, Show } from 'solid-js';

import { ExtrasIcon } from '@/ExtrasIcons';
import { queueApi, scheduledApi, speak, speaking, stopSpeaking, transcribe, voice, type Queued, type Scheduled } from '@/extras';
import { errorText } from '@/format';
import { formatDate, t } from '@/i18n';
import { Icon } from '@/icons';
import { usePopover } from '@/popover';

const MAX_RECORDING_MS = 5 * 60 * 1000;

/** "YYYY-MM-DDTHH:mm" in local time, for an <input type="datetime-local">. */
export function toLocalInput(d: Date): string {
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** The next round quarter of an hour, at least 10 minutes from now. */
function defaultTime(): Date {
  const d = new Date(Date.now() + 10 * 60000);
  d.setSeconds(0, 0);
  d.setMinutes(Math.ceil(d.getMinutes() / 15) * 15);
  return d;
}

const when = (iso: string) => formatDate(iso, { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

/** The messages waiting for the turn to end, above the composer: edit, reorder, remove. */
export function QueueStrip(props: { items: Queued[]; error: string; onChange: () => void; onError: (msg: string) => void }) {
  const [editing, setEditing] = createSignal<number>();
  const [draft, setDraft] = createSignal('');
  const run = (p: Promise<unknown>) => p.then(props.onChange).catch((e) => props.onError(errorText(e)));
  const move = (index: number, by: number) => {
    const ids = props.items.map((q) => q.id);
    const [id] = ids.splice(index, 1);
    ids.splice(index + by, 0, id);
    const first = props.items[0];
    void run(queueApi.order(first.provider, first.sessionId, ids));
  };
  const save = (q: Queued) => {
    const text = draft().trim();
    if (!text) return;
    setEditing(undefined);
    void run(queueApi.edit(q.id, text));
  };
  return (
    <Show when={props.items.length}>
      <section class="xq" aria-label={t('extras.queue.title')}>
        <header class="xq-head">
          <ExtrasIcon name="queue" size={14} />
          <span>{t('extras.queue.title')}</span>
          <span class="count">{props.items.length}</span>
          <span class="xq-hint">{t(props.items.every((q) => q.afterAnswer) ? 'extras.queue.hintAnswer' : props.items.every((q) => q.afterAnswer || q.limited) ? 'extras.queue.hintLimited' : 'extras.queue.hint')}</span>
        </header>
        <Show when={props.error}>
          <p class="xq-error" role="alert">
            {t('extras.queue.failed', { error: props.error })}
          </p>
        </Show>
        <ol class="xq-list">
          <For each={props.items}>
            {(q, i) => (
              <li class="xq-item">
                <Show
                  when={editing() === q.id}
                  fallback={
                    <button type="button" class="xq-text" title={t('extras.queue.edit')} onClick={() => (setDraft(q.text), setEditing(q.id))}>
                      {q.text.replace(SESSION_HEADER, () => t('cv.fromAgent') + ': ')}
                    </button>
                  }
                >
                  <textarea
                    class="input xq-edit"
                    rows={2}
                    value={draft()}
                    ref={(el) => queueMicrotask(() => el.focus())}
                    onInput={(e) => setDraft(e.currentTarget.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.shiftKey) {
                        e.preventDefault();
                        save(q);
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        setEditing(undefined);
                      }
                    }}
                  />
                  <button type="button" class="btn sm primary" onClick={() => save(q)}>
                    {t('extras.queue.save')}
                  </button>
                </Show>
                <div class="xq-actions">
                  <button type="button" class="icon-btn sm" disabled={i() === 0} onClick={() => move(i(), -1)} aria-label={t('extras.queue.up')} title={t('extras.queue.up')}>
                    <ExtrasIcon name="up" size={14} />
                  </button>
                  <button
                    type="button"
                    class="icon-btn sm"
                    disabled={i() === props.items.length - 1}
                    onClick={() => move(i(), 1)}
                    aria-label={t('extras.queue.down')}
                    title={t('extras.queue.down')}
                  >
                    <ExtrasIcon name="down" size={14} />
                  </button>
                  <button type="button" class="icon-btn sm" onClick={() => void run(queueApi.remove(q.id))} aria-label={t('extras.queue.remove')} title={t('extras.queue.remove')}>
                    <Icon name="close" size={14} />
                  </button>
                </div>
              </li>
            )}
          </For>
        </ol>
      </section>
    </Show>
  );
}

/** What GodCLI puts before a message of another session: the row says it in the person's language. */
const SESSION_HEADER = /^\[Message from (?:another GodCLI session(?: \([^)\n]*\))?|GodCLI's (?:cloud runs|permission requests)), not typed by the user\]\s*/;

/** The session's scheduled messages, and the notice of those that went late or failed. */
export function ScheduledStrip(props: { items: Scheduled[]; onChange: () => void; onError: (msg: string) => void }) {
  const [editing, setEditing] = createSignal<number>();
  const [text, setText] = createSignal('');
  const [at, setAt] = createSignal('');
  const run = (p: Promise<unknown>) => p.then(props.onChange).catch((e) => props.onError(errorText(e)));
  const save = (s: Scheduled) => {
    const date = new Date(at());
    if (!text().trim() || Number.isNaN(date.getTime())) return;
    setEditing(undefined);
    void run(scheduledApi.edit(s.id, { text: text().trim(), at: date }));
  };
  return (
    <Show when={props.items.length}>
      <section class="xs" aria-label={t('extras.schedule.list')}>
        <For each={props.items}>
          {(s) => (
            <div class="xs-item" classList={{ late: s.status === 'sent', failed: s.status === 'failed' }}>
              <ExtrasIcon name="clock" size={14} />
              <Show
                when={editing() === s.id}
                fallback={
                  <div class="xs-main">
                    <span class="xs-when">
                      {s.status === 'pending'
                        ? when(s.at)
                        : s.status === 'sending'
                          ? t('extras.schedule.sending')
                          : s.status === 'sent'
                            ? t('extras.schedule.late', { time: when(s.at) })
                            : t('extras.schedule.failed', { error: s.error ?? '' })}
                    </span>
                    <span class="xs-text" title={s.text}>
                      {s.text}
                    </span>
                  </div>
                }
              >
                <div class="xs-main xs-form">
                  <input class="input" type="datetime-local" value={at()} onInput={(e) => setAt(e.currentTarget.value)} aria-label={t('extras.schedule.when')} />
                  <textarea class="input" rows={2} value={text()} onInput={(e) => setText(e.currentTarget.value)} />
                  <div class="xs-form-actions">
                    <button type="button" class="btn sm" onClick={() => setEditing(undefined)}>
                      {t('common.cancel')}
                    </button>
                    <button type="button" class="btn sm primary" onClick={() => save(s)}>
                      {t('extras.queue.save')}
                    </button>
                  </div>
                </div>
              </Show>
              <Show when={editing() !== s.id}>
                <div class="xq-actions">
                  <Show when={s.status === 'pending'}>
                    <button
                      type="button"
                      class="icon-btn sm"
                      onClick={() => (setText(s.text), setAt(toLocalInput(new Date(s.at))), setEditing(s.id))}
                      aria-label={t('extras.schedule.edit')}
                      title={t('extras.schedule.edit')}
                    >
                      <Icon name="edit" size={14} />
                    </button>
                  </Show>
                  <Show when={s.status !== 'sending'}>
                    <button
                      type="button"
                      class="icon-btn sm"
                      onClick={() => void run(scheduledApi.remove(s.id))}
                      aria-label={s.status === 'pending' ? t('extras.schedule.cancel') : t('extras.schedule.dismiss')}
                      title={s.status === 'pending' ? t('extras.schedule.cancel') : t('extras.schedule.dismiss')}
                    >
                      <Icon name="close" size={14} />
                    </button>
                  </Show>
                </div>
              </Show>
            </div>
          )}
        </For>
      </section>
    </Show>
  );
}

/** The clock button: schedules what is typed for a date and time. */
export function ScheduleButton(props: { canSchedule: boolean; hasText: boolean; onSchedule: (at: Date) => Promise<boolean> }) {
  const pop = usePopover();
  const [value, setValue] = createSignal('');
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const open = () => {
    setValue(toLocalInput(defaultTime()));
    setError('');
    pop.toggle();
  };
  const confirm = async () => {
    const date = new Date(value());
    if (Number.isNaN(date.getTime())) return;
    setBusy(true);
    try {
      if (await props.onSchedule(date)) pop.close();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="menu-anchor" ref={pop.root}>
      <button
        type="button"
        class="icon-btn xs-schedule"
        ref={pop.trigger}
        onClick={open}
        aria-haspopup="dialog"
        aria-expanded={pop.open()}
        aria-label={t('extras.schedule.open')}
        title={t('extras.schedule.open')}
      >
        <ExtrasIcon name="clock" size={17} />
      </button>
      <Show when={pop.open()}>
        <div class="menu xs-pop" role="dialog" aria-label={t('extras.schedule.title')} onKeyDown={(e) => e.key === 'Escape' && pop.onKeyDown(e)}>
          <strong class="xs-pop-title">{t('extras.schedule.title')}</strong>
          <Show
            when={props.canSchedule && props.hasText}
            fallback={<p class="field-hint">{props.canSchedule ? t('extras.schedule.needText') : t('extras.schedule.needSession')}</p>}
          >
            <label class="field">
              {t('extras.schedule.when')}
              <input class="input" type="datetime-local" data-item value={value()} min={toLocalInput(new Date())} onInput={(e) => setValue(e.currentTarget.value)} />
            </label>
            <p class="field-hint">{t('extras.schedule.hint')}</p>
            <Show when={error()}>
              <p class="field-hint field-error" role="alert">
                {error()}
              </p>
            </Show>
            <button type="button" class="btn primary sm" disabled={busy() || !value()} onClick={() => void confirm()}>
              <ExtrasIcon name="clock" size={14} /> {t('extras.schedule.confirm')}
            </button>
          </Show>
        </div>
      </Show>
    </div>
  );
}

/** The microphone: records until pressed again, then puts the transcription in the composer. */
export function VoiceButton(props: { onText: (text: string) => void; onError: (msg: string) => void }) {
  const [state, setState] = createSignal<'idle' | 'recording' | 'transcribing'>('idle');
  let recorder: MediaRecorder | undefined;
  let chunks: Blob[] = [];
  let limit: ReturnType<typeof setTimeout> | undefined;

  const stopTracks = () => recorder?.stream.getTracks().forEach((tr) => tr.stop());
  onCleanup(() => {
    clearTimeout(limit);
    if (recorder && recorder.state !== 'inactive') {
      recorder.onstop = null;
      recorder.stop();
    }
    stopTracks();
  });

  const start = async () => {
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      chunks = [];
      recorder = new MediaRecorder(stream);
      recorder.ondataavailable = (e) => e.data.size && chunks.push(e.data);
      recorder.onstop = async () => {
        clearTimeout(limit);
        stopTracks();
        const blob = new Blob(chunks, { type: recorder?.mimeType || 'audio/webm' });
        if (!blob.size) return setState('idle');
        setState('transcribing');
        try {
          const text = await transcribe(blob);
          if (text) props.onText(text);
        } catch (e) {
          props.onError(errorText(e));
        } finally {
          setState('idle');
        }
      };
      recorder.start();
      setState('recording');
      limit = setTimeout(() => recorder?.state === 'recording' && recorder.stop(), MAX_RECORDING_MS);
    } catch (e) {
      props.onError(t('extras.voice.denied', { error: errorText(e) }));
      setState('idle');
    }
  };
  const toggle = () => {
    if (state() === 'recording') recorder?.stop();
    else if (state() === 'idle') void start();
  };
  const label = () => (state() === 'recording' ? t('extras.voice.stop') : state() === 'transcribing' ? t('extras.voice.transcribing') : t('extras.voice.dictate'));
  return (
    <Show when={voice()?.configured && typeof MediaRecorder !== 'undefined'}>
      <button
        type="button"
        class="icon-btn xv-mic"
        classList={{ recording: state() === 'recording' }}
        disabled={state() === 'transcribing'}
        onClick={toggle}
        aria-pressed={state() === 'recording'}
        aria-label={label()}
        title={label()}
      >
        <Show when={state() === 'transcribing'} fallback={<ExtrasIcon name="mic" size={17} />}>
          <span class="spinner" aria-hidden="true" />
        </Show>
      </button>
    </Show>
  );
}

/**
 * Reads an answer aloud with the configured voice; shown only when reading
 * aloud is turned on. id names the answer (one plays at a time).
 */
export function SpeakButton(props: { id: string; text: string }) {
  const [error, setError] = createSignal('');
  const on = () => speaking() === props.id;
  const toggle = () => {
    setError('');
    if (on()) return stopSpeaking();
    speak(props.id, props.text).catch((e) => setError(errorText(e)));
  };
  return (
    <Show when={voice()?.ttsEnabled && voice()?.configured}>
      <button
        type="button"
        class="icon-btn sm xv-speak"
        classList={{ on: on() }}
        onClick={toggle}
        aria-pressed={on()}
        aria-label={on() ? t('extras.voice.stopReading') : t('extras.voice.read')}
        title={error() || (on() ? t('extras.voice.stopReading') : t('extras.voice.read'))}
      >
        <ExtrasIcon name={on() ? 'pause' : 'speaker'} size={14} />
      </button>
    </Show>
  );
}
