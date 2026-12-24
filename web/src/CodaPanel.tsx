import { createEffect, createSignal, For, on, onCleanup, Show } from 'solid-js';

import { CODA_DEFAULT_WIDTH, clampCodaWidth, hideCodaItem, readCodaWidth, requestCodaTask, storeCodaWidth, USER_SOURCE, type CodaEntry, type CodaSnapshot, type CodaTask } from '@/codaState';
import { ExtrasIcon } from '@/ExtrasIcons';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { narrow, openSessionById } from '@/store';

/** How long a pressed button waits for the session to change the task in its file. */
const CONFIRM_TIMEOUT_MS = 120_000;
/** Pixels an arrow key moves the edge by. */
const KEYBOARD_STEP = 24;

/** A pressed pause or resume: the task's state when it was pressed, and what came of it. */
type PendingRequest = { pressedState: CodaTask['state']; expired: boolean; error?: string };
/** One "waiting for you" item with the file it comes from, so its ✕ hides the right one. */
type WaitingItem = { source: string; who: string; text: string };

const keyOf = (sessionId: string, taskId: string) => sessionId + ':' + taskId;
const waitingKeyOf = (source: string, text: string) => source + '\n' + text;

/** The name a session shows in the panel: the one it wrote, else its title, else the start of its id. */
const nameOf = (e: CodaEntry) => e.name || e.title || e.sessionId.slice(0, 8);

/**
 * Rendered by SessionView beside the chat: what the session and those nested under it
 * do, have queued and wait for, read from <project>/.godcli/coda (the
 * folder CodeCLI also uses). Pause and resume send the session a
 * "[GodCLI queue]" message through the chat; ✕ hides a waiting item. On a
 * wide screen its left edge is dragged (or moved with the arrow keys) to
 * resize it, and the width is kept; on a phone it covers the chat.
 */
export function CodaPanel(props: { snapshot?: CodaSnapshot; failed: boolean; onClose: () => void; onChanged: () => void }) {
  let panel!: HTMLElement;
  // Pressed buttons by session and task; one counts as sent while the file still shows the state it had when pressed.
  const [pending, setPending] = createSignal<Record<string, PendingRequest>>({});
  const [laterOpen, setLaterOpen] = createSignal(false);
  // The waiting items removed with ✕ that the next read may still show: they stay out of sight meanwhile.
  const [removed, setRemoved] = createSignal<Set<string>>(new Set());
  const [removeError, setRemoveError] = createSignal('');
  const [width, setWidth] = createSignal(readCodaWidth());
  const timers: ReturnType<typeof setTimeout>[] = [];
  onCleanup(() => timers.forEach(clearTimeout));

  const rowWidth = () => panel?.parentElement?.getBoundingClientRect().width;

  const onResizeStart = (e: PointerEvent) => {
    if (narrow()) return;
    e.preventDefault();
    const right = panel.getBoundingClientRect().right;
    const row = rowWidth();
    let latest = width();
    const move = (m: PointerEvent) => {
      latest = clampCodaWidth(right - m.clientX, row);
      setWidth(latest);
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      document.body.classList.remove('coda-resizing');
      storeCodaWidth(latest);
    };
    document.body.classList.add('coda-resizing');
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  };
  const onResizeKey = (e: KeyboardEvent) => {
    // The edge is on the left: moving it left widens the panel.
    const step = e.key === 'ArrowLeft' ? KEYBOARD_STEP : e.key === 'ArrowRight' ? -KEYBOARD_STEP : 0;
    if (!step) return;
    e.preventDefault();
    const next = clampCodaWidth(width() + step, rowWidth());
    setWidth(next);
    storeCodaWidth(next);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    e.preventDefault();
    props.onClose();
  };

  // A request is answered once the file shows another state (or no task): forget it, so the task
  // going back to its old state later is not taken for a request still waiting.
  createEffect(
    on(
      () => props.snapshot,
      (snap) => {
        const states = new Map((snap?.entries ?? []).flatMap((e) => e.tasks.map((task) => [keyOf(e.sessionId, task.id), task.state] as const)));
        setPending((all) => {
          const kept = Object.entries(all).filter(([key, r]) => states.get(key) === r.pressedState);
          return kept.length === Object.keys(all).length ? all : Object.fromEntries(kept);
        });
        // Once the queue no longer has a removed item it is forgotten: the same text written again later shows.
        const present = new Set([
          ...(snap?.entries ?? []).flatMap((e) => e.waiting.map((text) => waitingKeyOf(e.sessionId, text))),
          ...(snap?.user ?? []).map((text) => waitingKeyOf(USER_SOURCE, text)),
        ]);
        setRemoved((all) => {
          const kept = [...all].filter((k) => present.has(k));
          return kept.length === all.size ? all : new Set(kept);
        });
      },
    ),
  );

  const press = async (e: CodaEntry, task: CodaTask) => {
    const snap = props.snapshot;
    if (!snap) return;
    const key = keyOf(e.sessionId, task.id);
    setPending((all) => ({ ...all, [key]: { pressedState: task.state, expired: false } }));
    try {
      await requestCodaTask(snap.projectPath, e.sessionId, task.id, task.state === 'inPausa' ? 'resume' : 'pause');
      timers.push(setTimeout(() => setPending((all) => (all[key] ? { ...all, [key]: { ...all[key], expired: true } } : all)), CONFIRM_TIMEOUT_MS));
    } catch (err) {
      setPending((all) => ({ ...all, [key]: { pressedState: task.state, expired: true, error: errorText(err) || t('coda.notSent') } }));
    }
  };

  const removeWaiting = async (item: WaitingItem) => {
    const snap = props.snapshot;
    if (!snap) return;
    const key = waitingKeyOf(item.source, item.text);
    setRemoveError('');
    setRemoved((all) => new Set(all).add(key));
    try {
      await hideCodaItem(snap.projectPath, item.source, item.text);
      props.onChanged();
    } catch (err) {
      setRemoved((all) => {
        const next = new Set(all);
        next.delete(key);
        return next;
      });
      setRemoveError(errorText(err) || t('coda.notRemoved'));
    }
  };

  const entries = () => props.snapshot?.entries ?? [];
  const waiting = (): WaitingItem[] =>
    [
      ...entries().flatMap((e) => e.waiting.map((text) => ({ source: e.sessionId, who: nameOf(e), text }))),
      ...(props.snapshot?.user ?? []).map((text) => ({ source: USER_SOURCE, who: t('coda.coordinator'), text })),
    ].filter((item) => !removed().has(waitingKeyOf(item.source, item.text)));
  const asks = () => entries().flatMap((e) => (e.asks ?? []).map((tool) => ({ who: nameOf(e), tool, entry: e })));
  const later = () => Object.entries(props.snapshot?.later ?? {});

  const open = (e: CodaEntry) => e.provider && void openSessionById(e.provider, e.sessionId);

  const TaskRow = (p: { entry: CodaEntry; task: CodaTask; queued: number }) => {
    const request = () => pending()[keyOf(p.entry.sessionId, p.task.id)];
    // Still the state it had when pressed: the session has not answered yet.
    const waitingAnswer = () => !!request() && request()!.pressedState === p.task.state;
    const sent = () => waitingAnswer() && !request()!.expired;
    const notice = () => (waitingAnswer() && request()!.expired ? request()!.error || t('coda.noConfirm') : '');
    const paused = () => p.task.state === 'inPausa';
    const marker = () => (p.task.state === 'inCorso' ? '▶' : paused() ? '⏸' : p.queued + '.');
    // Those GodCLI fills by itself have no id: nothing to pause by name.
    const canPress = () => !!p.task.id && !p.entry.archived && !!p.entry.provider;
    return (
      <li class={'coda-task ' + p.task.state}>
        <div class="coda-task-row">
          <span class="coda-marker" aria-hidden="true">
            {marker()}
          </span>
          <span class="coda-task-text">{p.task.text}</span>
          <Show when={canPress()}>
            <Show
              when={!sent()}
              fallback={<span class="coda-sent">{t('coda.sent')}</span>}
            >
              <button type="button" class="icon-btn coda-press" onClick={() => void press(p.entry, p.task)} aria-label={paused() ? t('coda.resume') : t('coda.pause')} title={paused() ? t('coda.resume') : t('coda.pause')}>
                <ExtrasIcon name={paused() ? 'play' : 'pause'} size={12} />
              </button>
            </Show>
          </Show>
        </div>
        <Show when={notice()}>
          <p class="coda-notice">{notice()}</p>
        </Show>
      </li>
    );
  };

  return (
    <aside
      ref={panel}
      class="side-panel coda-panel"
      data-testid="coda-panel"
      style={narrow() ? undefined : { width: (width() || CODA_DEFAULT_WIDTH) + 'px' }}
      aria-label={t('coda.title')}
      onKeyDown={onKeyDown}
    >
      <Show when={!narrow()}>
        <div
          class="coda-resize"
          role="separator"
          aria-orientation="vertical"
          aria-label={t('coda.resize')}
          aria-valuenow={width()}
          tabIndex={0}
          onPointerDown={onResizeStart}
          onKeyDown={onResizeKey}
        />
      </Show>
      <div class="side-panel-head">
        <h2>
          <ExtrasIcon name="queue" />
          {t('coda.title')}
        </h2>
        <button type="button" class="icon-btn" onClick={() => props.onClose()} aria-label={t('coda.close')} title={t('coda.close')}>
          <Icon name="close" />
        </button>
      </div>
      <div class="side-panel-body coda-body">
        <Show when={props.failed}>
          <p class="coda-error">{t('coda.error')}</p>
        </Show>
        <Show when={props.snapshot?.error}>
          <p class="coda-error">{props.snapshot!.error}</p>
        </Show>
        <Show when={waiting().length + asks().length > 0}>
          <section class="coda-waiting" data-testid="coda-waiting">
            <h3>
              {t('coda.waiting')} ({waiting().length + asks().length})
            </h3>
            <ul>
              <For each={asks()}>
                {(a) => (
                  <li>
                    <button type="button" class="coda-waiting-text coda-ask" onClick={() => open(a.entry)} title={t('coda.open')}>
                      <span class="coda-who">{a.who}</span>{' '}
                      {a.tool === 'AskUserQuestion' ? t('coda.askQuestion') : a.tool ? t('coda.askPermission', { tool: a.tool }) : t('coda.askTerminal')}
                    </button>
                  </li>
                )}
              </For>
              <For each={waiting()}>
                {(item) => (
                  <li>
                    <span class="coda-waiting-text">
                      <span class="coda-who">{item.who}</span> {item.text}
                    </span>
                    <button type="button" class="icon-btn coda-press" onClick={() => void removeWaiting(item)} aria-label={t('coda.remove')} title={t('coda.remove')}>
                      <Icon name="close" size={12} />
                    </button>
                  </li>
                )}
              </For>
            </ul>
            <Show when={removeError()}>
              <p class="coda-error">{removeError()}</p>
            </Show>
          </section>
        </Show>
        <Show when={props.snapshot && entries().length === 0}>
          <p class="coda-empty">{t('coda.empty')}</p>
        </Show>
        <For each={entries()}>
          {(e) => {
            const queuedIndex = () => {
              let n = 0;
              return e.tasks.map((task) => (task.state === 'inCoda' ? ++n : 0));
            };
            return (
              <section class="coda-session">
                <div class="coda-session-head">
                  <Show when={e.provider} fallback={<span class="coda-session-name">{nameOf(e)}</span>}>
                    <button type="button" class="coda-session-name link" onClick={() => open(e)} title={t('coda.open')}>
                      {nameOf(e)}
                    </button>
                  </Show>
                  <Show when={e.archived}>
                    <span class="coda-tag">{t('coda.archived')}</span>
                  </Show>
                  <Show when={e.updatedAt}>
                    <span class="coda-upd">{e.updatedAt}</span>
                  </Show>
                </div>
                <Show when={e.error}>
                  <p class="coda-error">{e.error}</p>
                </Show>
                <Show when={!e.error && e.tasks.length === 0}>
                  <p class="coda-empty">{t('coda.free')}</p>
                </Show>
                <ul class="coda-tasks">
                  <For each={e.tasks}>{(task, i) => <TaskRow entry={e} task={task} queued={queuedIndex()[i()]} />}</For>
                </ul>
              </section>
            );
          }}
        </For>
        <Show when={later().length > 0}>
          <section class="coda-later">
            <button type="button" class="coda-later-toggle" onClick={() => setLaterOpen(!laterOpen())} aria-expanded={laterOpen()}>
              {laterOpen() ? '▾' : '▸'} {t('coda.later')}
            </button>
            <Show when={laterOpen()}>
              <For each={later()}>
                {([name, items]) => (
                  <div class="coda-later-group">
                    <p>{name}</p>
                    <ul>
                      <For each={items}>{(item) => <li>• {item}</li>}</For>
                    </ul>
                  </div>
                )}
              </For>
            </Show>
          </section>
        </Show>
      </div>
    </aside>
  );
}
