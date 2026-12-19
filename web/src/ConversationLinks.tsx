import { For, Show } from 'solid-js';

import { t } from '@/i18n';
import { Icon } from '@/icons';
import { selectSession } from '@/store';
import { providerLabel, type SessionLink, type SessionLinks } from '@/types';

function open(link: SessionLink, cwd: string) {
  selectSession({ provider: link.provider, id: link.sessionId, title: '', cwd, model: '', firstTimestamp: '', lastActivity: link.at });
}

/** At the top: where this conversation comes from ("Contesto azzerato", or another agent). */
export function LinksBefore(props: { links: SessionLinks; cwd: string }) {
  return (
    <For each={props.links.previous}>
      {(link) => (
        <div class="marker" role="note">
          <Icon name={link.reason === 'clear' ? 'eraser' : 'swap'} size={14} />
          <span>{link.reason === 'clear' ? t('links.cleared') : t('links.continues', { agent: providerLabel[link.provider] })}</span>
          <button type="button" class="link-btn" onClick={() => open(link, props.cwd)}>
            {t('links.prev')}
          </button>
        </div>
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
            <button type="button" class="btn sm" onClick={() => open(link, props.cwd)}>
              {link.reason === 'clear' ? t('links.continueNew') : t('links.continueIn', { agent: providerLabel[link.provider] })}
              <Icon name="chevron" size={14} />
            </button>
          </div>
        )}
      </For>
    </Show>
  );
}
