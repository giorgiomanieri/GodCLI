import { Show } from 'solid-js';

import { t } from '@/i18n';
import { Icon } from '@/icons';
import { isShared } from '@/share';

/** A small cloud beside a project whose sessions are shared in the cloud (nothing otherwise). */
export function CloudMark(props: { path: string; size?: number }) {
  return (
    <Show when={props.path && isShared(props.path)}>
      <span class="proj-cloud" title={t('share.badge')} aria-label={t('share.badge')}>
        <Icon name="cloud" size={props.size ?? 13} />
      </span>
    </Show>
  );
}
