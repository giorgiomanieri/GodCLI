import { For, Show } from 'solid-js';

import type { Attachments } from '@/attachments';
import { openImage } from '@/dialogs';
import { t } from '@/i18n';
import { Icon } from '@/icons';

/** The images picked for the next message, each with its state and a remove button. */
export function AttachmentStrip(props: { a: Attachments }) {
  return (
    <Show when={props.a.items().length || props.a.notice()}>
      <div class="attachments">
        <For each={props.a.items()}>
          {(item) => (
            <div class="attachment" classList={{ failed: !!item.error, busy: !item.asset && !item.error }} title={item.error ? item.name + ': ' + item.error : item.name}>
              <button type="button" class="attachment-img" onClick={() => openImage(item.preview, item.name)} aria-label={t('att.enlarge', { name: item.name })}>
                <img src={item.preview} alt="" />
              </button>
              <Show when={!item.asset && !item.error}>
                <span class="attachment-state" aria-label={t('common.loadingAria')}>
                  <span class="spinner" aria-hidden="true" />
                </span>
              </Show>
              <Show when={item.error}>
                <span class="attachment-state" aria-label={t('att.errorAria', { error: item.error ?? '' })}>
                  <Icon name="alert" size={16} />
                </span>
              </Show>
              <button type="button" class="attachment-remove" onClick={() => props.a.remove(item.id)} aria-label={t('att.removeAria', { name: item.name })} title={t('att.remove')}>
                <Icon name="close" size={12} />
              </button>
            </div>
          )}
        </For>
        <Show when={props.a.notice()}>
          <span class="attachment-notice" role="alert">
            {props.a.notice()}
          </span>
        </Show>
      </div>
    </Show>
  );
}
