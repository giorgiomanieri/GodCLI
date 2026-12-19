import { Show } from 'solid-js';

import { AgentMark } from '@/AccountSwitch';
import { providerLabel, type Provider } from '@/types';

const LETTER: Record<string, { letter: string; bg: string; fg: string }> = {
  cursor: { letter: 'C', bg: '#1f1f1f', fg: '#f5f5f5' },
  opencode: { letter: 'O', bg: '#3b3f4a', fg: '#f5f5f5' },
};

/** The mark of the agent that wrote a reply, beside each of its answers. */
export function AgentBadge(props: { provider: string }) {
  const known = () => props.provider as Provider;
  return (
    <span class="agent-badge" title={providerLabel[known()] ?? props.provider} aria-hidden="true">
      <Show
        when={props.provider === 'claude' || props.provider === 'codex'}
        fallback={
          <span class="agent-badge-letter" style={{ background: LETTER[props.provider]?.bg ?? 'var(--surface-3)', color: LETTER[props.provider]?.fg ?? 'var(--text-2)' }}>
            {LETTER[props.provider]?.letter ?? (props.provider[0] ?? '?').toUpperCase()}
          </span>
        }
      >
        <AgentMark provider={props.provider as 'claude' | 'codex'} size={18} />
      </Show>
    </span>
  );
}
