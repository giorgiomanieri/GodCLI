import { createResource, createSignal, For, Show } from 'solid-js';

import { api } from '@/api';
import { readOlder } from '@/chatWindow';
import { t } from '@/i18n';
import { MessageList } from '@/MessageList';
import { Icon } from '@/icons';
import { openSessionById, selectSession } from '@/store';
import { providerLabel, type Message, type Page, type SessionLink, type SessionLinks } from '@/types';

/** Opens a linked session with what the catalog knows of it (its own folder): it may have moved. */
async function open(link: SessionLink, cwd: string) {
  if (await openSessionById(link.provider, link.sessionId)) return;
  selectSession({
    provider: link.provider,
    id: link.sessionId,
    title: '',
    cwd,
    model: '',
    firstTimestamp: '',
    lastActivity: link.at,
  });
}

/**
 * The conversation this one continues (another agent, or the context cleared), read-only above it:
 * the tab reads as one conversation, though each agent keeps its own session.
 */
function PreviousHistory(props: { link: SessionLink; cwd: string }) {
  const [messages, setMessages] = createSignal<Message[]>([]);
  const [more, setMore] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const load = async () => {
    setBusy(true);
    try {
      const base = '/sessions/' + props.link.provider + '/' + props.link.sessionId + '/messages';
      const page = await readOlder((limit, offset) => api<Page>(base + '?limit=' + limit + '&offset=' + offset), messages().length);
      setMessages((cur) => [...page.messages.filter((m) => !cur.some((c) => c.id === m.id)), ...cur]);
      setMore(page.hasMore);
    } finally {
      setBusy(false);
    }
  };
  const [first] = createResource(
    () => props.link.sessionId,
    () => load().catch(() => undefined),
  );
  return (
    <section class="prev-history" aria-label={t('links.prev')}>
      <Show when={more()}>
        <button type="button" class="btn ghost older" disabled={busy()} onClick={() => void load()}>
          {t('common.loadMore')}
        </button>
      </Show>
      <Show when={!first.loading || messages().length}>
        <div class="prev-history-body">
          <MessageList messages={messages()} cwd={props.cwd} sessionId={props.link.sessionId} />
        </div>
      </Show>
    </section>
  );
}

/** At the top: the conversation this one continues, then where it comes from ("Contesto azzerato", or another agent). */
export function LinksBefore(props: { links: SessionLinks; cwd: string }) {
  return (
    <For each={props.links.previous}>
      {(link) => (
        <>
          <PreviousHistory link={link} cwd={props.cwd} />
          <div class="marker" role="note">
            <Icon name={link.reason === 'clear' ? 'eraser' : 'swap'} size={14} />
            <span>{link.reason === 'clear' ? t('links.cleared') : t('links.continues', { agent: providerLabel[link.provider] })}</span>
            <button type="button" class="link-btn" onClick={() => void open(link, props.cwd)}>
              {t('links.prev')}
            </button>
          </div>
        </>
      )}
    </For>
  );
}

/** At the bottom: where this conversation goes on. */
export function LinksAfter(props: { links: SessionLinks; cwd: string }) {
  return (
    <Show when={props.links.next.length}>
      <For each={props.links.next}>
        {(link) => (
          <div class="marker next" role="note">
            <Icon name={link.reason === 'clear' ? 'eraser' : 'swap'} size={14} />
            <span>{link.reason === 'clear' ? t('links.clearedHere') : t('links.movedTo', { agent: providerLabel[link.provider] })}</span>
            <button type="button" class="btn sm" onClick={() => void open(link, props.cwd)}>
              {link.reason === 'clear'
                ? t('links.continueNew')
                : t('links.continueIn', {
                    agent: providerLabel[link.provider],
                  })}
              <Icon name="chevron" size={14} />
            </button>
          </div>
        )}
      </For>
    </Show>
  );
}
