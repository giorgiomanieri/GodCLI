import { For, Show } from 'solid-js';

import { ago } from '@/format';
import { Icon } from '@/icons';
import { SubagentThread } from '@/SubagentThread';
import type { SubagentInfo } from '@/types';

/** The side panel of a session's subagents: the list, or one subagent's messages. */
export function SubagentPanel(props: {
  sessionId: string;
  cwd: string;
  list: SubagentInfo[];
  selected?: string;
  onSelect: (agentId: string | undefined) => void;
  onClose: () => void;
}) {
  const current = () => props.list.find((a) => a.agentId === props.selected);
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    e.preventDefault();
    props.onClose();
  };
  return (
    <aside class="side-panel" aria-label="Sottoagenti" onKeyDown={onKeyDown}>
      <header class="side-panel-head">
        <Show
          when={props.selected}
          fallback={
            <h2>
              Sottoagenti <span class="count">{props.list.length}</span>
            </h2>
          }
        >
          <button type="button" class="icon-btn" onClick={() => props.onSelect(undefined)} aria-label="Tutti i sottoagenti" title="Tutti i sottoagenti">
            <Icon name="arrowLeft" size={16} />
          </button>
          <h2 class="side-panel-title" title={current()?.description}>
            {current()?.description || 'Sottoagente'}
          </h2>
        </Show>
        <button type="button" class="icon-btn" onClick={() => props.onClose()} aria-label="Chiudi il pannello" title="Chiudi (Esc)">
          <Icon name="close" size={16} />
        </button>
      </header>
      <div class="side-panel-body">
        <Show
          when={props.selected}
          keyed
          fallback={
            <Show when={props.list.length} fallback={<p class="subagent-note">Questa sessione non ha sottoagenti.</p>}>
              <ul class="subagent-list">
                <For each={props.list}>
                  {(a) => (
                    <li>
                      <button type="button" class="subagent-item" onClick={() => props.onSelect(a.agentId)}>
                        <Icon name="bot" size={15} />
                        <span class="subagent-desc">{a.description || a.agentId}</span>
                        <span class="subagent-meta">
                          {a.total} msg · {ago(a.lastTimestamp)}
                        </span>
                      </button>
                    </li>
                  )}
                </For>
              </ul>
            </Show>
          }
        >
          {(agentId) => <SubagentThread sessionId={props.sessionId} agentId={agentId} cwd={props.cwd} />}
        </Show>
      </div>
    </aside>
  );
}
