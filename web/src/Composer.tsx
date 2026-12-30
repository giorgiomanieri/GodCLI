import { For, Show, createEffect, createSignal, on, onCleanup, onMount } from 'solid-js';

import { agentFor, autoEffort, autoPicked, effortLabel, loadAgents, modelChoice, sessionEffort, setAutoEffort, setEffort, setSessionEffort } from '@/agents';
import { AttachmentStrip } from '@/AttachmentStrip';
import { quoteRequest } from '@/chatTools';
import { QueueStrip, ScheduleButton, ScheduledStrip, VoiceButton } from '@/ComposerExtras';
import { ExtrasIcon } from '@/ExtrasIcons';
import { draftApi, loadVoice, queueApi, scheduledApi, sessionOfKey, useSessionExtras } from '@/extras';
import { errorText } from '@/format';
import { droppedFiles, offerAttachTarget, useAttachments } from '@/attachments';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { continueList } from '@/listContinuation';
import { CodeModeSwitch } from '@/CodeModeSwitch';
import { hasSideQuestions, openSideQuestion } from '@/dialogs';
import { useComposerAssist } from '@/composerAssist';
import { composerApi, moveHistory, type ModeState, type PermissionMode } from '@/composerApi';
import { BypassNotice, modeName, PermissionMenu, SuggestMenu } from '@/ComposerMenus';
import { ModelPicker } from '@/ModelPicker';
import { isPerTurn, providerLabel, type Asset, type ModelChoice, type Provider } from '@/types';

const MAX_HEIGHT = 240;
const DRAFT_SAVE_MS = 700;
/** What was typed in each session and not sent yet (also kept on the server, see extras drafts). */
const drafts = new Map<string, string>();
/** The text last sent from each session's composer: a draft read back that still holds it is stale. */
const sentText = new Map<string, string>();

/**
 * The message box: Enter sends, Shift+Enter starts a new line (continuing
 * lists), Esc or Stop interrupts the turn. While a request card waits, Enter
 * and Esc on an empty box are left to the card. While the agent works, Enter
 * still sends at once (the CLI takes it in the middle of its turn, as in the
 * terminal); Accoda or Ctrl+Enter (Alt+Enter) puts it in the server's queue instead, sent in
 * order when the turn ends. Agents that run one turn at a time (Cursor,
 * OpenCode) can take nothing mid-turn: for them Enter queues. The clock schedules it, the microphone dictates, and the draft follows the user
 * to other devices. "/" opens the agent's commands, "@" the project's files,
 * the arrow keys bring back what was sent, and the shield chooses the
 * permission mode the CLI starts with (Shift+Tab cycles it).
 */
export function Composer(props: {
  /** The session's id, once it exists (Code Mode is chosen per session). */
  sessionId?: string;
  /** The session's folder: "@" suggests its files, "/" its project commands. */
  cwd?: string;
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
  /** A running Claude session's effort and model, and the way to change the effort for the next prompt. */
  runningEffort?: string;
  runningModel?: string;
  onRunningEffort?: (effort: string) => void;
  /** Set while a running session can move to another model. */
  onRunningModel?: (model: string) => void;
  modelLater?: boolean;
  /** Stopped, but with a model of its own to start again with. */
  ownModel?: boolean;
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
  const files = useAttachments(() => props.cwd);
  // The active tab's composer takes what the image viewer's "Edit and attach" makes.
  createEffect(() => offerAttachTarget(files, props.active));
  onCleanup(() => offerAttachTarget(files, false));
  const extras = useSessionExtras(() => props.sessionKey);
  const [extrasError, setExtrasError] = createSignal('');
  const session = () => sessionOfKey(props.sessionKey);
  /** While the agent works a message can wait in the server's queue. */
  const canQueue = () => props.working && !!session();
  /** Enter queues instead of sending: the agent takes nothing in the middle of a turn. */
  const queueing = () => canQueue() && isPerTurn(props.provider);
  let area!: HTMLTextAreaElement;
  let picker!: HTMLInputElement;
  let saveTimer: ReturnType<typeof setTimeout> | undefined;
  let pendingSave: { key: string; text: string } | undefined;
  /** The user typed since the session was shown: a draft read later from the server does not replace it. */
  let typed = false;
  let draftGen = 0;

  const assist = useComposerAssist({
    area: () => area,
    provider: () => props.provider,
    sessionId: () => props.sessionId,
    cwd: () => props.cwd,
    sessionKey: () => props.sessionKey,
    canClear: () => props.canClear,
    edit: (value, cursor) => {
      update(value, cursor);
      typed = true;
      saveDraft(props.sessionKey, value);
    },
    show: (value) => update(value, value.length),
    submit: () => void submit(),
  });

  /* The permission mode: the session's, or for a new one the one new sessions start with. */
  const hasModes = () => props.provider === 'claude' || props.provider === 'codex';
  const [mode, setMode] = createSignal<ModeState>();
  const [modeNote, setModeNote] = createSignal('');
  let modeGen = 0;
  const loadMode = () => {
    const gen = ++modeGen;
    if (!hasModes()) return setMode(undefined);
    composerApi
      .mode(props.provider, props.sessionId)
      .then((m) => gen === modeGen && setMode(m))
      .catch(() => gen === modeGen && setMode(undefined));
  };
  createEffect(on([() => props.sessionKey, () => props.provider], () => setModeNote('')));
  createEffect(on([() => props.sessionKey, () => props.provider, () => props.running], loadMode));
  const chooseMode = async (m: PermissionMode) => {
    const gen = ++modeGen;
    const wasRunning = !!mode()?.running;
    try {
      const next = await composerApi.setMode(props.provider, props.sessionId, m);
      if (gen !== modeGen) return;
      setMode(next);
      const agent = providerLabel[props.provider];
      if (next.restarting) setModeNote(t('extras.composer.mode.restarting', { agent, mode: modeName(m) }));
      else if (wasRunning && !next.running) setModeNote(t('extras.composer.mode.closed', { mode: modeName(m) }));
      else setModeNote('');
    } catch (e) {
      setExtrasError(t('extras.composer.mode.failed', { error: errorText(e) }));
    }
  };
  /** Shift+Tab in the box: the next mode, as in the CLI. */
  const cycleMode = () => {
    const m = mode();
    if (!m || !m.modes.length) return;
    void chooseMode(m.modes[(m.modes.indexOf(m.mode) + 1) % m.modes.length]);
  };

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
        // The server can answer with the draft as it was before a send cleared it.
        if (d.text && d.text.trim() === sentText.get(key)) {
          void draftApi.put(key, '').catch(() => {});
          d = { ...d, text: '' };
        }
        if (d.text !== text()) update(d.text);
        drafts.set(key, d.text);
      })
      .catch(() => {});
  };
  onMount(() => void loadVoice());
  onCleanup(flushDraft);

  const resize = () => {
    // In a hidden tab the box measures 0: leave it, and measure when it shows.
    if (!area.isConnected || area.offsetParent === null) return;
    // The box around keeps its height while the text is measured: a dock that shrank for an instant
    // made the chat above taller, which moved it off its last line at every key.
    const box = area.parentElement!;
    const kept = box.style.minHeight;
    box.style.minHeight = box.getBoundingClientRect().height + 'px';
    area.style.height = 'auto';
    const height = Math.min(area.scrollHeight, MAX_HEIGHT) + 'px';
    area.style.height = height;
    box.style.minHeight = kept;
  };
  onMount(() => {
    const seen = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && resize());
    seen.observe(area);
    onCleanup(() => seen.disconnect());
  });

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
          moveHistory(prev, key);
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

  // "Quote in reply": the quote goes under what is typed already, the cursor after it.
  createEffect(
    on(
      quoteRequest,
      (q) => {
        if (!q || q.inputId !== props.inputId) return;
        const kept = area.value.replace(/\s+$/, '');
        const value = (kept ? kept + '\n\n' : '') + q.text;
        update(value, value.length);
        typed = true;
        saveDraft(props.sessionKey, value);
        area.focus();
      },
      { defer: true },
    ),
  );

  const sideOk = () => !!props.sessionId && hasSideQuestions(props.provider);

  const submit = async () => {
    const value = text().trim();
    // "/btw [question]": a side question about the session, which does not enter it.
    const btw = /^\/btw(?:\s+([\s\S]*))?$/i.exec(value);
    if (btw && sideOk()) {
      update('');
      openSideQuestion(props.provider, props.sessionId!, btw[1]?.trim());
      return;
    }
    if (value === '/clear' && props.canClear && !files.items().length) {
      update('');
      props.onClear();
      return;
    }
    if (!canSend()) return;
    setSending(true);
    assist.record(value);
    if (queueing()) {
      try {
        await enqueue(value);
      } finally {
        setSending(false);
        area.focus();
      }
      return;
    }
    // Emptied before the send: the view can be rebuilt while it waits, and the
    // draft it would save on the way out would bring the sent text back.
    const key = props.sessionKey;
    const images = files.ready();
    sentText.set(key, value);
    update('');
    forgetDraft(key);
    try {
      // Model and effort only matter for a send that starts the CLI.
      const choice = props.running ? undefined : modelChoice(props.provider);
      if (await props.onSend(value, images, choice)) {
        files.clear();
      } else if (props.sessionKey === key) {
        // Not sent (an error, or "Annulla" on a held message): the text comes back, before what was typed since.
        const back = text().trim() ? value + '\n' + text() : value;
        update(back);
        saveDraft(key, back);
      }
    } finally {
      setSending(false);
      area.focus();
    }
  };

  /** Accoda: the message waits for the end of the turn. */
  const queueNow = async () => {
    if (!canQueue() || !canSend()) return;
    setSending(true);
    assist.record(text().trim());
    try {
      await enqueue(text().trim());
    } finally {
      setSending(false);
      area.focus();
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.isComposing) return;
    if (assist.onKeyDown(e)) return;
    if (e.key === 'Tab' && e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && mode()) {
      e.preventDefault();
      cycleMode();
      return;
    }
    if (e.key === 'Escape') {
      if (props.working && !props.cardWaiting) {
        e.preventDefault();
        props.onStop();
      }
      return;
    }
    if (e.key !== 'Enter') return;
    // Ctrl+Enter (or Alt+Enter) while the agent works: the message goes at the end of the queue.
    if ((e.altKey || e.ctrlKey || e.metaKey) && !e.shiftKey && canQueue()) {
      e.preventDefault();
      void queueNow();
      return;
    }
    if (!e.shiftKey) {
      if (!text().trim() && !files.ready().length) {
        if (!props.cardWaiting) e.preventDefault();
        return;
      }
      e.preventDefault();
      void submit();
      return;
    }
    if (listNewline()) e.preventDefault();
  };

  /** Goes on with the list at the cursor on a new line; true when it did. */
  const listNewline = () => {
    const next = continueList(area.value, area.selectionStart, area.selectionEnd);
    if (!next) return false;
    update(next.value, next.cursor);
    typed = true;
    saveDraft(props.sessionKey, next.value);
    return true;
  };

  // A phone keyboard often types its new line with no Enter key event: the list goes on here.
  const onBeforeInput = (e: InputEvent) => {
    if (e.isComposing || (e.inputType !== 'insertLineBreak' && e.inputType !== 'insertParagraph')) return;
    if (listNewline()) e.preventDefault();
  };

  const onPaste = (e: ClipboardEvent) => {
    const list = droppedFiles(e.clipboardData);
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
        files.add(droppedFiles(e.dataTransfer));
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
      <BypassNotice state={mode()} onDisable={() => void chooseMode('default')} />
      <Show when={modeNote()}>
        <p class="cx-mode-note" role="status">
          {modeNote()}
          <button type="button" class="icon-btn sm" onClick={() => setModeNote('')} aria-label={t('common.close')}>
            <Icon name="close" size={12} />
          </button>
        </p>
      </Show>
      <Show when={assist.open()}>
        <SuggestMenu
          id={props.inputId + '-suggest'}
          title={assist.title()}
          hint={assist.hint()}
          items={assist.rows()}
          active={assist.active()}
          note={assist.note()}
          error={assist.isError()}
          onPick={(i) => {
            assist.pick(i, 'insert');
            area.focus();
          }}
          onHover={assist.setActive}
        />
      </Show>
      <label class="visually-hidden" for={props.inputId}>
        {t('composer.label', { agent: providerLabel[props.provider] })}
      </label>
      <textarea
        id={props.inputId}
        data-composer
        ref={area}
        rows={1}
        placeholder={t('composer.placeholder', { agent: providerLabel[props.provider] })}
        role="combobox"
        aria-autocomplete="list"
        aria-expanded={assist.open()}
        aria-controls={assist.open() ? props.inputId + '-suggest' : undefined}
        aria-activedescendant={assist.open() && assist.rows().length ? `${props.inputId}-suggest-${assist.active()}` : undefined}
        onInput={(e) => {
          update(e.currentTarget.value);
          typed = true;
          sentText.delete(props.sessionKey);
          saveDraft(props.sessionKey, e.currentTarget.value);
          assist.refresh();
        }}
        onKeyDown={onKeyDown}
        onBeforeInput={onBeforeInput}
        onKeyUp={(e) => {
          if (['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) assist.refresh();
        }}
        onClick={() => assist.refresh()}
        onBlur={() => assist.close()}
        onPaste={onPaste}
      />
      <Show when={dragging()}>
        <div class="drop-hint" aria-hidden="true">
          <Icon name="paperclip" size={18} /> {t('images.att.drop')}
        </div>
      </Show>
      <div class="composer-bar">
        <input
          ref={picker}
          type="file"
          multiple
          class="visually-hidden"
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => {
            files.add(Array.from(e.currentTarget.files ?? []));
            e.currentTarget.value = '';
          }}
        />
        <button type="button" class="icon-btn" onClick={() => picker.click()} aria-label={t('images.att.attach')} title={t('images.att.attachTitle')}>
          <Icon name="paperclip" size={17} />
        </button>
        <VoiceButton onText={insertText} onError={setExtrasError} />
        <ScheduleButton canSchedule={!!session()} hasText={!!text().trim()} onSchedule={schedule} />
        <Show when={sideOk()}>
          <button type="button" class="icon-btn side-question-btn" onClick={() => openSideQuestion(props.provider, props.sessionId!)} aria-label={t('palette.sideQuestion')} title={t('palette.sideQuestionDetail') + ' (/btw)'}>
            <ExtrasIcon name="ask" size={17} />
          </button>
        </Show>
        <ModelPicker provider={props.provider} running={props.running || !!props.ownModel} own={props.ownModel} fixed={props.fixedModel} exists={props.exists} onOtherAgent={props.onOtherAgent} runningEffort={props.runningEffort} runningModel={props.runningModel} onRunningEffort={props.onRunningEffort} onRunningModel={props.onRunningModel} later={props.modelLater} />
        <EffortSelect
          provider={props.provider}
          sessionId={props.sessionId}
          running={props.running}
          runningEffort={props.runningEffort}
          runningModel={props.runningModel}
          onRunningEffort={props.onRunningEffort}
        />
        <Show when={hasModes()}>
          <PermissionMenu provider={props.provider} state={mode()} exists={props.exists} onPick={(m) => void chooseMode(m)} />
        </Show>
        <Show when={props.provider === 'claude'}>
          <CodeModeSwitch sessionId={props.sessionId} compact />
        </Show>
        <span class="composer-spacer" />
        <Show
          when={props.working}
          fallback={
            <button type="submit" class="btn primary" disabled={!canSend()} title={files.uploading() ? t('composer.waitUploads') : t('composer.sendTitle')} aria-label={t('composer.send')}>
              <Icon name="send" /> <span class="btn-label">{t('composer.send')}</span>
            </button>
          }
        >
          <Show when={canQueue() && canSend()}>
            <button type="button" class="btn" onClick={() => void queueNow()} aria-label={t('extras.queue.add')} title={t('extras.queue.addTitle', { agent: providerLabel[props.provider] }) + ' (Ctrl+Enter)'}>
              <ExtrasIcon name="queue" /> <span class="btn-label">{t('extras.queue.add')}</span>
            </button>
          </Show>
          <Show when={!queueing() && canSend()}>
            <button type="submit" class="btn primary" title={t('composer.sendTitle')} aria-label={t('composer.send')}>
              <Icon name="send" /> <span class="btn-label">{t('composer.send')}</span>
            </button>
          </Show>
          <button type="button" class="btn stop" onClick={() => props.onStop()} title={t('composer.stopTitle')} aria-label={t('composer.stop')}>
            <Icon name="stop" /> <span class="btn-label">{t('composer.stop')}</span>
          </button>
        </Show>
      </div>
    </form>
  );
}

/**
 * The reasoning effort, beside the model: for a new CLI it is the chosen
 * model's effort; in a running Claude or Codex session it changes from the next
 * prompt on (the server types /effort, or resumes Codex with it). Hidden where there is nothing to choose.
 */
function EffortSelect(props: {
  provider: Provider;
  sessionId?: string;
  running: boolean;
  runningEffort?: string;
  runningModel?: string;
  onRunningEffort?: (effort: string) => void;
}) {
  void loadAgents();
  const live = () => props.running && !!props.onRunningEffort;
  const model = () => {
    const agent = agentFor(props.provider);
    const models = agent?.models ?? [];
    // A conversation offers the levels of its own model, also with its CLI stopped.
    const id = (props.sessionId && props.runningModel) || modelChoice(props.provider).model;
    // With the default model, its levels are those of the model the agent names as default.
    return (
      models.find((m) => m.id === id) ??
      models.find((m) => m.id === modelChoice(props.provider).model) ??
      models.find((m) => m.id === agent?.defaultModel) ??
      models.find((m) => m.efforts.length > 1)
    );
  };
  const efforts = () => (props.running && !live() ? [] : (model()?.efforts ?? []));
  const canAuto = () => props.provider === 'claude' && (!props.running || live());
  /** What the next start uses when nothing was picked in the session. */
  const started = () => {
    const wanted = props.runningEffort || modelChoice(props.provider).effort;
    return !wanted || efforts().includes(wanted) ? wanted : (model()?.defaultEffort ?? '');
  };
  const own = () => sessionEffort(props.sessionId).replace(/^auto$/, '');
  const value = () => (canAuto() && autoEffort(props.provider, props.sessionId) ? 'auto' : live() ? props.runningEffort || own() : own() || started());
  // A session that has just got its id keeps what was chosen to start it.
  createEffect(
    on(
      () => props.sessionId,
      (id, previous) => {
        if (id && previous === '') setSessionEffort(id, autoEffort(props.provider) ? 'auto' : modelChoice(props.provider).effort);
      },
    ),
  );
  const lastPick = () => autoPicked(props.sessionId);
  // No level with a why: the last rating failed, and the session keeps the effort it had.
  const autoText = () => 'Auto' + (lastPick() ? ' · ' + (lastPick()!.effort ? effortLabel(lastPick()!.effort) : t('composer.autoFailed')) : '');
  const pick = (e: string) => {
    // In a session the pick is its own; without one it is what new sessions start with.
    if (props.sessionId) {
      setSessionEffort(props.sessionId, e);
      if (e !== 'auto' && live()) props.onRunningEffort?.(e);
      return;
    }
    if (e === 'auto') return setAutoEffort(props.provider, true);
    setAutoEffort(props.provider, false);
    setEffort(props.provider, modelChoice(props.provider).model || model()?.id || '', e);
  };
  return (
    <Show when={efforts().length > 1}>
      <label class="effort-select" title={value() === 'auto' && lastPick()?.why ? autoText() + ': ' + lastPick()!.why : t('composer.effortTitle')}>
        <span class="visually-hidden">{t('common.reasoning')}</span>
        <select class="input sm" value={value()} onChange={(e) => pick(e.currentTarget.value)}>
          <Show when={!value()}>
            <option value="" disabled selected>
              {t('common.reasoning') + ': ' + t('common.default').toLowerCase()}
            </option>
          </Show>
          <Show when={canAuto()}>
            <option value="auto" selected={value() === 'auto'}>{autoText()}</option>
          </Show>
          <For each={efforts()}>{(e) => <option value={e} selected={value() === e}>{effortLabel(e)}</option>}</For>
        </select>
      </label>
    </Show>
  );
}
