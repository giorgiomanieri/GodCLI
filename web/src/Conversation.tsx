import { createEffect, createMemo, createSignal, For, on, onCleanup, onMount, Show } from 'solid-js';

import { agentFor, modelLabel, choiceText, autoEffort, validChoice, sessionEffort, setSessionEffort } from '@/agents';
import { api } from '@/api';
import { BackgroundButton, BackgroundStrip, FindBar, QuoteButton } from '@/ChatToolsUI';
import { backgroundTasks, canBackground, chatToolRequest, exportTranscript, findQuoteSource, flash, quoteAtPoint, quoteBlock, quoteInto, sendToBackground } from '@/chatTools';
import { holdLazyRows } from '@/chatView';
import { Composer } from '@/Composer';
import { LinksAfter, LinksBefore } from '@/ConversationLinks';
import type { ConversationState } from '@/conversationState';
import { canClear, openImage, requestClear, requestSwitch } from '@/dialogs';
import { errorText, folderName } from '@/format';
import { HandoffChip } from '@/HandoffChip';
import { t } from '@/i18n';
import { StatePill } from '@/SessionHeader';
import { Icon } from '@/icons';
import { MessageImages } from '@/MessageImages';
import { MessageList } from '@/MessageList';
import { PermissionDock } from '@/PermissionCard';
import { lastAnswer, shownModel } from '@/shownModel';
import { TaskProgressBar } from '@/TaskProgressBar';
import { ScreenQuestion } from '@/ScreenQuestion';
import { narrow } from '@/store';
import { tabByKey, updateTab } from '@/tabs';
import { terminalFor } from '@/terminals';
import type { Asset, ModelChoice, Provider, Session, SessionLinks } from '@/types';
import { providerLabel } from '@/types';
import { ProviderBadge } from '@/ui';

/** How long the status line over the composer outlives the work (see statusHeld). */
const STATUS_HOLD_MS = 4000;

/** The chat of a session: messages in a reading column, and the requests, banners and composer pinned under them. */
export function Conversation(props: {
  c: ConversationState;
  session: Session;
  tabKey: string;
  /** Hidden: another tab is shown, or this tab shows its terminal. */
  hidden: boolean;
  /** The tab is the one shown. */
  active: boolean;
  links: SessionLinks;
  onOpenTerminal: (terminalId: string) => void;
  onOpenSubagent: (agentId: string) => void;
  /** The subagents at work now, shown above the composer (none: hidden), and the toggle of their panel. */
  subagentsRunning?: number;
  onSubagents?: () => void;
}) {
  let scroller!: HTMLDivElement;
  // Some mobile browsers shrink only the visual viewport when the keyboard opens.
  createEffect(() => {
    const viewport = window.visualViewport;
    if (!viewport || !narrow() || props.hidden) return;
    const workspace = scroller.closest<HTMLElement>('.workspace');
    if (!workspace) return;
    const reset = () => {
      workspace.style.removeProperty('--chat-height');
      workspace.style.removeProperty('--chat-top');
    };
    const resize = () => {
      if (viewport.scale !== 1) return reset();
      workspace.style.setProperty('--chat-height', viewport.height + 'px');
      workspace.style.setProperty('--chat-top', viewport.offsetTop + 'px');
    };
    // Let the previously active tab clean up its viewport styles first.
    queueMicrotask(() => {
      if (scroller.isConnected && narrow() && !props.hidden) resize();
    });
    viewport.addEventListener('resize', resize);
    viewport.addEventListener('scroll', resize);
    onCleanup(() => {
      viewport.removeEventListener('resize', resize);
      viewport.removeEventListener('scroll', resize);
      reset();
    });
  });
  /** The messages column: what find in chat searches and quotes are taken from. */
  let column!: HTMLDivElement;
  const [pinned, setPinned] = createSignal(true);
  const c = props.c;
  const [answering, setAnswering] = createSignal(false);
  /** A sign-in or first-run question read from the CLI's screen. */
  const screenQuestion = () => {
    const a = c.attention();
    const q = a?.question;
    // A card from Claude's hook asks the same question: the copy read from the screen would double it.
    if (c.permissions().length) return undefined;
    return q?.kind === 'prompt' ? { q, terminalId: a!.terminalId } : undefined;
  };
  /** Answers in the chat the question the CLI asks in its terminal. */
  const answerQuestion = async (id: string, choice: 'yes' | 'no') => {
    setAnswering(true);
    try {
      await api<{ ok: boolean }>(`/chat/questions/${id}`, { method: 'POST', json: { choice } });
      c.dismissAttention();
      if (choice === 'no') c.setError(t('chat.trustDeclined'));
    } catch {
      c.setError(t('chat.trustFailed'));
    } finally {
      setAnswering(false);
    }
  };
  /** Where the reader was, kept while the chat is hidden (a hidden scroller can lose it). */
  let lastTop = 0;
  const tab = () => tabByKey(props.tabKey);

  const scrollToBottom = () => queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight));

  // Another session starts at the bottom.
  createEffect(on(() => props.session.id, (_current, previous) => previous !== '' && setPinned(true)));
  // Stay at the bottom while the user is there.
  createEffect(
    on([c.messages, c.pending, c.permissions, c.activity, c.attention], () => {
      if (pinned() && !props.hidden) scrollToBottom();
    }),
  );
  // Shown again: back to the bottom, or to where the reader was.
  createEffect(
    on(
      () => props.hidden,
      (hidden) => {
        if (hidden) return;
        if (pinned()) scrollToBottom();
        else queueMicrotask(() => (scroller.scrollTop = lastTop));
      },
      { defer: true },
    ),
  );
  /*
   * The bottom lock: once the chat is at the bottom it stays on its last line, whatever the content
   * does under it (rows filled again, groups folding, images drawn, the dock growing or shrinking),
   * until the reader scrolls up. Only an upward gesture of the reader lets go: the wheel up, a finger
   * pulling the page down, Up / Page Up / Home, a drag on the scrollbar. Clicks in the chat do not.
   */
  let readerScrolledAt = 0;
  const stick = () => {
    if (!pinned() || props.hidden || !scroller.clientHeight) return;
    if (Date.now() - readerScrolledAt < 600) return;
    const gap = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    if (gap > 0.5) scroller.scrollTop = scroller.scrollHeight;
  };
  onMount(() => {
    let raf = 0;
    const again = () => {
      stick();
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(stick);
    };
    const ro = new ResizeObserver(again);
    ro.observe(scroller);
    ro.observe(column);
    // A change in the rows is held before it is painted: no frame shows the chat off the bottom.
    const mo = new MutationObserver(again);
    mo.observe(column, { childList: true, subtree: true, characterData: true });
    onCleanup(() => {
      ro.disconnect();
      mo.disconnect();
      cancelAnimationFrame(raf);
    });
  });
  const letGo = () => (readerScrolledAt = Date.now());
  let touchY = 0;
  const onWheel = (e: WheelEvent) => e.deltaY < 0 && letGo();
  const onTouchStart = (e: TouchEvent) => (touchY = e.touches[0]?.clientY ?? 0);
  const onTouchMove = (e: TouchEvent) => (e.touches[0]?.clientY ?? 0) > touchY + 2 && letGo();
  const onKeyDown = (e: KeyboardEvent) => ['ArrowUp', 'PageUp', 'Home'].includes(e.key) && letGo();
  // The scrollbar is the strip past the content's width.
  const onPointerDown = (e: PointerEvent) => e.target === scroller && e.offsetX >= scroller.clientWidth && letGo();
  const onScroll = () => {
    if (!scroller.clientHeight) return;
    lastTop = scroller.scrollTop;
    const gap = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    const reader = Date.now() - readerScrolledAt < 1200;
    if (reader) {
      // Back at the bottom by hand locks it again; away from it, the chat stays where the reader put it.
      setPinned(gap < 24);
      return;
    }
    if (gap < 24) setPinned(true);
    else if (pinned()) stick();
  };

  const running = () => !!props.session.id && !!terminalFor(props.session.provider, props.session.id);
  const claude = () => props.session.provider === 'claude';
  const runningModel = () => shownModel(c.messages(), tab()?.pick, tab()?.launch?.model || props.session.model) || undefined;
  const fixedModel = () => {
    const model = runningModel();
    const launch = tab()?.launch;
    if (!model) return undefined;
    // The effort belongs to the model it was chosen for, unless one was picked in this session.
    const effort = pickedEffort() || (launch?.model === model ? launch.effort : '');
    return effort ? choiceText(props.session.provider, { model, effort }) : modelLabel(props.session.provider, model);
  };
  /** The level picked in this session ("" with none, or with Auto). */
  const pickedEffort = () => sessionEffort(props.session.id).replace(/^auto$/, '');
  /** A conversation whose CLI is stopped keeps its own model, not the one last picked elsewhere. */
  const ownModel = () => !running() && !!props.session.id && (claude() || props.session.provider === 'codex') && !!runningModel();
  /** A model with its effort, the wanted one when it has it; an unlisted model goes as it is. */
  const sessionChoice = (model: string, effort: string): ModelChoice => {
    const p = props.session.provider;
    const launch = tab()?.launch;
    const wanted = pickedEffort() || (launch?.model === model && launch.effort ? launch.effort : effort);
    return agentFor(p)?.models.some((m) => m.id === model) ? validChoice(p, { model, effort: wanted }) : { model, effort: wanted };
  };
  /** Whether a running Claude session can be restarted with another model now. */
  const canSwitchModel = () => claude() && !working() && !bgTasks().length;
  const pickModel = (model: string) => {
    const answered = lastAnswer(c.messages())?.model;
    updateTab(props.tabKey, { pick: model === answered ? undefined : { model } });
  };

  /** On a phone the jump button shares the line of the subagents' button, over the composer. */
  const jumpInRow = () => narrow() && (props.subagentsRunning ?? 0) > 0;
  const jumpButton = () => (
    <Show when={!pinned()}>
      <button
        class="jump"
        onClick={() => {
          setPinned(true);
          scrollToBottom();
        }}
        aria-label={t('chat.jump')}
        title={t('chat.jump')}
      >
        <Icon name="arrowDown" />
      </button>
    </Show>
  );

  const send = async (text: string, images: Asset[], choice: ModelChoice | undefined) => {
    const handoff = tab()?.handoff;
    // A running session takes the effort last picked for it: the server types /effort in Claude, and
    // restarts an idle Codex on the same conversation, when it changed.
    const pick = tab()?.pick;
    // A picked model goes with the next message, which restarts the session with it.
    const swap = running() && pick && pick.after === undefined && canSwitchModel() ? pick.model : undefined;
    const own = ownModel() ? runningModel() : undefined;
    const picked = pickedEffort();
    if (own) choice = sessionChoice(own, choice?.effort ?? '');
    const next = swap ? sessionChoice(swap, tab()?.launch?.effort ?? '') : undefined;
    const after = lastAnswer(c.messages())?.id ?? '';
    const effort = next?.effort || (choice?.effort ?? (!running() ? undefined : claude() ? tab()?.launch?.effort || picked || undefined : props.session.provider === 'codex' ? picked || undefined : undefined));
    const effortAuto = autoEffort(props.session.provider, props.session.id);
    const ok = await c.send(text, images, { model: swap ?? choice?.model, effort, effortAuto, handoffId: handoff?.id, switchModel: !!swap, switchEffort: !!picked && effort === picked });
    if (ok) updateTab(props.tabKey, { handoff: undefined, ...(choice ? { launch: choice } : {}), ...(next ? { launch: next, pick: { model: next.model, after } } : {}) });
    return ok;
  };

  /** Another agent's model: a new conversation just changes agent, an existing one moves with a handoff. */
  const otherAgent = (to: Provider, choice: ModelChoice) => {
    if (props.session.id) return requestSwitch(props.tabKey, to, choice);
    updateTab(props.tabKey, { session: { ...props.session, provider: to } });
  };

  const older = async () => {
    const before = scroller.scrollHeight;
    await c.older();
    queueMicrotask(() => (scroller.scrollTop = scroller.scrollHeight - before));
  };

  /* Chat tools: find (Ctrl+F), send to background (Alt+B), export, quotes. */
  const [finding, setFinding] = createSignal(false);
  const [findSeq, setFindSeq] = createSignal(0);
  const toBackground = async () => {
    try {
      await sendToBackground(props.session.provider, props.session.id);
    } catch (e) {
      c.setError(t('chattools.bg.failed', { error: errorText(e) }));
    }
  };
  const canBg = () => canBackground(props.session.provider, running(), c.activity().state, c.activity().tool);
  const bgTasks = createMemo(() => (props.session.provider === 'claude' && running() ? backgroundTasks(c.messages()) : []));
  /**
   * The status line over the composer stays through a short idle moment: between two parts of a
   * turn (an answer written, then the next tool) the agent is idle for an instant, and a line that
   * went and came back moved the dock, and with it the whole chat, down and up.
   */
  const [statusHeld, setStatusHeld] = createSignal(false);
  let statusTimer: ReturnType<typeof setTimeout> | undefined;
  createEffect(() => {
    const on = c.activity().state === 'working' || bgTasks().length > 0;
    clearTimeout(statusTimer);
    if (on) setStatusHeld(true);
    else statusTimer = setTimeout(() => setStatusHeld(false), STATUS_HOLD_MS);
  });
  onCleanup(() => clearTimeout(statusTimer));
  createEffect(
    on(
      chatToolRequest,
      (r) => {
        if (!r || r.tab !== props.tabKey) return;
        if (r.kind === 'find') {
          setFinding(true);
          setFindSeq(r.seq);
        } else if (r.kind === 'background') {
          if (canBg()) void toBackground();
        } else if (props.session.id) {
          exportTranscript(props.session, r.format).catch((e: unknown) => c.setError(t('chattools.export.failed', { error: errorText(e) })));
        }
      },
      { defer: true },
    ),
  );
  // Find reads the messages from the page, so far rows keep their content while it is open.
  createEffect(() => {
    if (!finding()) return;
    const release = holdLazyRows();
    onCleanup(release);
  });
  /** Reads every older page, then lets the page lay them out. */
  const loadAll = async () => {
    await c.older(true);
    await new Promise((r) => requestAnimationFrame(r));
  };
  /** A click on a quote in a sent message goes to the reply it was taken from. */
  const openQuote = async (e: MouseEvent) => {
    const msg = (e.target as HTMLElement).closest<HTMLElement>('.msg.user');
    if (!msg || !column.contains(msg) || document.getSelection()?.toString()) return;
    const quoted = quoteAtPoint(msg, e.clientX, e.clientY);
    if (!quoted) return;
    // The source may be a far row with no content: every row gets it back for the search.
    const release = holdLazyRows();
    try {
      await new Promise((r) => requestAnimationFrame(r));
      let source = findQuoteSource(column, quoted, msg);
      if (!source && c.hasMore()) {
        await loadAll();
        source = findQuoteSource(column, quoted, msg);
      }
      if (!source) return c.setError(t('chattools.quote.notFound'));
      setPinned(false);
      flash(scroller, source.closest<HTMLElement>('.msg-block') ?? source);
      // Rows far from the source let their content go again once the scroll settles.
      await new Promise((r) => setTimeout(r, 800));
    } finally {
      release();
    }
  };

  const sessionKey = () => props.session.provider + ':' + (props.session.id || props.session.cwd + ':new');
  const working = () => c.activity().state !== 'idle' && !c.stuck();

  return (
    <div class="chat" classList={{ hidden: props.hidden }} onClick={(event) => {
      const img = event.target;
      if (narrow() && img instanceof HTMLImageElement && img.currentSrc && img.closest('.markdown') && !img.closest('a, button')) {
        openImage(img.currentSrc, img.alt || t('images.view.stage'));
      }
    }}>
      <Show when={finding()}>
        <FindBar
          root={() => column}
          scroller={() => scroller}
          shown={!props.hidden}
          focusSeq={findSeq()}
          hasMore={c.hasMore}
          loadAll={loadAll}
          onClose={() => setFinding(false)}
        />
      </Show>
      <QuoteButton root={() => column} onQuote={(text) => quoteInto('composer-' + props.tabKey, quoteBlock(text))} />
      <div
        class="scroller"
        ref={scroller}
        onScroll={onScroll}
        onWheel={onWheel}
        onTouchStart={onTouchStart}
        onTouchMove={onTouchMove}
        onPointerDown={onPointerDown}
        onKeyDown={onKeyDown}
        onClick={(e) => void openQuote(e)}>
        <div class="column messages" ref={column}>
          <Show when={c.hasMore()}>
            <button class="btn ghost older" disabled={c.loading()} onClick={older}>
              {t('common.loadMore')}
            </button>
          </Show>
          <Show when={!c.hasMore()}>
            <LinksBefore links={props.links} cwd={props.session.cwd} />
          </Show>
          <Show when={!props.session.id && !c.pending().length}>
            <div class="new-hero">
              <ProviderBadge provider={props.session.provider} />
              <h2>{t('chat.newIn', { folder: folderName(props.session.cwd) })}</h2>
              <p>{t('chat.newHint')}</p>
              <p class="muted mono" title={props.session.cwd}>
                {props.session.cwd}
              </p>
            </div>
          </Show>
          <MessageList messages={c.messages()} answered={c.answered()} cwd={props.session.cwd} sessionId={props.session.id || undefined} onOpenSubagent={props.onOpenSubagent} />
          <For each={c.pending()}>
            {(m) => (
              <>
                <MessageImages images={m.images} align="end" />
                <Show when={m.content}>
                  <div class="msg user pending" classList={{ steer: !!m.steer }} title={t('chat.sending')}>
                    {m.content}
                  </div>
                  <Show when={m.steer}>
                    <div class="steer-note" role="status">
                      <span class="steer-dot" aria-hidden="true" />
                      {t('chat.steerNote', { agent: providerLabel[props.session.provider] })}
                      <Show when={c.isHeld(m.id)}>
                        <button type="button" class="btn sm steer-undo" onClick={() => c.cancelSteer(m.id)}>
                          {t('chat.steerUndo')}
                        </button>
                      </Show>
                    </div>
                  </Show>
                </Show>
              </>
            )}
          </For>
          <LinksAfter links={props.links} cwd={props.session.cwd} />
        </div>
      </div>
      <div class="dock">
        <Show when={!jumpInRow()}>{jumpButton()}</Show>
        <div class="column dock-column">
          <Show when={screenQuestion()}>
            {(sq) => (
              <ScreenQuestion
                id={sq().q.id}
                agent={providerLabel[props.session.provider]}
                prompt={sq().q.prompt}
                onDone={(closed) => {
                  c.dismissAttention();
                  if (closed) c.setError(t('chat.sessionClosed'));
                }}
                onError={c.setError}
                onOpenTerminal={() => props.onOpenTerminal(sq().terminalId)}
              />
            )}
          </Show>
          <Show when={c.stuck()}>
            {(reason) => (
              <div class="banner attention" role="alert">
                <div class="banner-text">
                  <strong>{t('cv.stuck')}</strong>
                  <span>{t('cv.stuckBody', { agent: providerLabel[props.session.provider], reason: reason() })}</span>
                </div>
              </div>
            )}
          </Show>
          <Show when={!c.stuck() && c.attention()?.question?.kind !== 'prompt' && c.attention()}>
            {(a) => (
              <div class="banner attention" role="alert">
                <Icon name="terminal" size={18} />
                <Show
                  when={a().question}
                  fallback={
                    <>
                      <div class="banner-text">
                        <strong>{t('chat.needTerminal')}</strong>
                        <span>{t('chat.answerThere', { reason: a().reason })}</span>
                      </div>
                      <button class="btn primary" onClick={() => props.onOpenTerminal(a().terminalId)}>
                        {t('chat.openTerminal')}
                      </button>
                    </>
                  }
                >
                  {(q) => (
                    <Show when={q().kind === 'trust'} fallback={<></>}>
                      <div class="banner-text">
                        <strong>{t('chat.trustTitle')}</strong>
                        <span>{t('chat.trustBody', { agent: providerLabel[props.session.provider], folder: q().folder })}</span>
                      </div>
                      <button class="btn primary" disabled={answering()} onClick={() => void answerQuestion(q().id, 'yes')}>
                        {t('chat.trustYes')}
                      </button>
                      <button class="btn" disabled={answering()} onClick={() => void answerQuestion(q().id, 'no')}>
                        {t('chat.trustNo')}
                      </button>
                      <button class="btn ghost" onClick={() => props.onOpenTerminal(a().terminalId)}>
                        {t('chat.openTerminal')}
                      </button>
                    </Show>
                  )}
                </Show>
                <button class="icon-btn" aria-label={t('chat.dismissNotice')} title={t('common.hide')} onClick={() => c.dismissAttention()}>
                  <Icon name="close" />
                </button>
              </div>
            )}
          </Show>
          <Show when={c.error()}>
            <div class="banner error" role="alert">
              <Icon name="alert" size={18} />
              <span class="banner-text">{c.error()}</span>
              <button class="icon-btn" aria-label={t('chat.dismissError')} onClick={() => c.setError('')}>
                <Icon name="close" />
              </button>
            </div>
          </Show>
          <Show when={props.session.id} keyed>
            {(_id) => <TaskProgressBar messages={c.messages()} working={working()} project={props.session.cwd} sessionId={props.session.id} />}
          </Show>
          <PermissionDock requests={c.permissions()} active={props.active} onRespond={c.answer} />
          {/* One line over the composer: the state and the subagents at the left, the commands in the
              background at the right, and between them the button that sends the running one there. The
              state has a slot of one width, so the subagents' button stays where it is as the state changes. */}
          <Show when={statusHeld() || (props.subagentsRunning ?? 0) > 0}>
            <div class="dock-status">
              <div class="dock-status-state">
                <div class="dock-state-slot">
                  <Show when={c.activity().state === 'working'}>
                    <StatePill state={{ kind: 'working', tool: c.activity().tool }} />
                  </Show>
                </div>
                <Show when={(props.subagentsRunning ?? 0) > 0}>
                  <button type="button" class="sub-running" onClick={() => props.onSubagents?.()} title={t('header.subagentsTitle')}>
                    <span class="sub-running-dot" aria-hidden="true" />
                    <Icon name="bot" size={14} />
                    <span>{t('header.subagents', { count: props.subagentsRunning ?? 0 })}</span>
                  </button>
                  <Show when={jumpInRow()}>{jumpButton()}</Show>
                </Show>
              </div>
              <div class="dock-status-mid">
                <Show when={canBg()}>
                  <BackgroundButton onSend={toBackground} icon />
                </Show>
              </div>
              <div class="dock-status-cmds">
                <BackgroundStrip tasks={bgTasks()} />
              </div>
            </div>
          </Show>
          <Show when={tab()?.handoff}>{(h) => <HandoffChip handoff={h()} onDiscard={() => updateTab(props.tabKey, { handoff: undefined })} />}</Show>
          <Composer
            sessionId={props.session.id || undefined}
            cwd={props.session.cwd}
            sessionKey={sessionKey()}
            inputId={'composer-' + props.tabKey}
            provider={props.session.provider}
            working={working()}
            cardWaiting={c.permissions().length > 0}
            active={!props.hidden}
            exists={!!props.session.id}
            running={running()}
            fixedModel={fixedModel()}
            runningEffort={claude() ? tab()?.launch?.effort : pickedEffort() || tab()?.launch?.effort}
            runningModel={runningModel()}
            // A busy Claude session takes the pick too: it goes with the first message once idle.
            onRunningModel={(running() ? claude() : ownModel()) ? pickModel : undefined}
            modelLater={running() && !canSwitchModel()}
            ownModel={ownModel()}
            onRunningEffort={
              claude() || props.session.provider === 'codex'
                ? (effort) => {
                    if (props.session.id) setSessionEffort(props.session.id, effort);
                    updateTab(props.tabKey, { launch: { model: runningModel() || '', effort } });
                  }
                : undefined
            }
            canClear={canClear(props.tabKey)}
            onSend={send}
            onStop={() => void c.stop()}
            onClear={() => requestClear(props.tabKey)}
            onOtherAgent={otherAgent}
          />
        </div>
      </div>
    </div>
  );
}
