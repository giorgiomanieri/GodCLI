import { createSignal, Show } from 'solid-js';

import { t } from '@/i18n';
import { Icon } from '@/icons';
import type { Handoff } from '@/tabs';
import { providerLabel } from '@/types';

/** The handoff waiting to go with the first message, with a preview and a way to drop it. */
export function HandoffChip(props: { handoff: Handoff; onDiscard: () => void }) {
  const [open, setOpen] = createSignal(false);
  return (
    <div class="handoff">
      <div class="handoff-row">
        <Icon name="swap" size={15} />
        <button type="button" class="handoff-toggle" aria-expanded={open()} onClick={() => setOpen(!open())}>
          <strong>{t('handoff.ready')}</strong>
          <span class="muted"> · {t('handoff.from', { agent: providerLabel[props.handoff.fromProvider] })}</span>
          <Icon name="chevron" size={14} class="chev" />
        </button>
        <button type="button" class="icon-btn sm" onClick={() => props.onDiscard()} aria-label={t('handoff.discardAria')} title={t('handoff.discard')}>
          <Icon name="close" size={14} />
        </button>
      </div>
      <Show when={open()}>
        <pre class="handoff-text">{props.handoff.text}</pre>
      </Show>
    </div>
  );
}
