import { createSignal, Show } from 'solid-js';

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
          <strong>Passaggio di consegne pronto</strong>
          <span class="muted"> · da {providerLabel[props.handoff.fromProvider]}, parte con il primo messaggio</span>
          <Icon name="chevron" size={14} class="chev" />
        </button>
        <button type="button" class="icon-btn sm" onClick={() => props.onDiscard()} aria-label="Scarta il passaggio di consegne" title="Scarta">
          <Icon name="close" size={14} />
        </button>
      </div>
      <Show when={open()}>
        <pre class="handoff-text">{props.handoff.text}</pre>
      </Show>
    </div>
  );
}
