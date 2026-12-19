import { createEffect, createSignal, For, on, Show } from 'solid-js';

import { choiceText } from '@/agents';
import { api } from '@/api';
import { Composer } from '@/Composer';
import { LinksAfter, LinksBefore } from '@/ConversationLinks';
import type { ConversationState } from '@/conversationState';
import { canClear, requestClear, requestSwitch } from '@/dialogs';
import { folderName } from '@/format';
import { HandoffChip } from '@/HandoffChip';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { MessageImages } from '@/MessageImages';
import { MessageList } from '@/MessageList';
import { PermissionDock } from '@/PermissionCard';
import { ScreenQuestion } from '@/ScreenQuestion';
import { tabByKey, updateTab } from '@/tabs';
import { terminalFor } from '@/terminals';
import type { Asset, ModelChoice, Provider, Session, SessionLinks } from '@/types';
import { providerLabel } from '@/types';
import { ProviderBadge } from '@/ui';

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
}) {
  let scroller!: HTMLDivElement;
  const [pinned, setPinned] = createSignal(true);
  const c = props.c;
  const [answering, setAnswering] = createSignal(false);
  /** A sign-in or first-run question read from the CLI's screen. */
  const screenQuestion = () => {
    const a = c.attention();
    const q = a?.question;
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
  const onScroll = () => {
    if (!scroller.clientHeight) return;
    lastTop = scroller.scrollTop;
    setPinned(scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 48);
  };

  const running = () => !!props.session.id && !!terminalFor(props.session.provider, props.session.id);
  const fixedModel = () => {
    const launch = tab()?.launch;
    if (launch?.model) return choiceText(props.session.provider, launch);
    return props.session.model || undefined;
  };

  const send = async (text: string, images: Asset[], choice: ModelChoice | undefined) => {
    const handoff = tab()?.handoff;
    const ok = await c.send(text, images, { model: choice?.model, effort: choice?.effort, handoffId: handoff?.id });
    if (ok) updateTab(props.tabKey, { handoff: undefined, ...(choice ? { launch: choice } : {}) });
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

  const sessionKey = () => props.session.provider + ':' + (props.session.id || props.session.cwd + ':new');
  const working = () => c.activity().state !== 'idle';

  return (
    <div class="chat" classList={{ hidden: props.hidden }}>
      <div class="scroller" ref={scroller} onScroll={onScroll}>
        <div class="column messages">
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
          <MessageList messages={c.messages()} cwd={props.session.cwd} sessionId={props.session.id || undefined} onOpenSubagent={props.onOpenSubagent} />
          <For each={c.pending()}>
            {(m) => (
              <>
                <MessageImages images={m.images} align="end" />
                <Show when={m.content}>
                  <div class="msg user pending" title={t('chat.sending')}>
                    {m.content}
                  </div>
                </Show>
              </>
            )}
          </For>
          <Show when={c.activity().state === 'working'}>
            <div class="working" role="status">
              <span class="spinner" aria-hidden="true" />
              {t('chat.working', { agent: providerLabel[props.session.provider] })}
              {c.activity().tool ? ' · ' + c.activity().tool : '…'}
            </div>
          </Show>
          <LinksAfter links={props.links} cwd={props.session.cwd} />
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
            aria-label={t('chat.jump')}
            title={t('chat.jump')}
          >
            <Icon name="arrowDown" />
          </button>
        </Show>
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
          <Show when={c.attention()?.question?.kind !== 'prompt' && c.attention()}>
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
          <PermissionDock requests={c.permissions()} active={props.active} onRespond={c.answer} />
          <Show when={tab()?.handoff}>{(h) => <HandoffChip handoff={h()} onDiscard={() => updateTab(props.tabKey, { handoff: undefined })} />}</Show>
          <Composer
            sessionId={props.session.id || undefined}
            sessionKey={sessionKey()}
            inputId={'composer-' + props.tabKey}
            provider={props.session.provider}
            working={working()}
            cardWaiting={c.permissions().length > 0}
            active={!props.hidden}
            exists={!!props.session.id}
            running={running()}
            fixedModel={fixedModel()}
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
