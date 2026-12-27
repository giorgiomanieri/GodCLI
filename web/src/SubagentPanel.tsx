import { For, Show } from 'solid-js';

import { ago } from '@/format';
import { formatNumber, t } from '@/i18n';
import { Icon } from '@/icons';
import { openSessionById } from '@/store';
import { SubagentThread } from '@/SubagentThread';
import type { SubagentInfo } from '@/types';

/** The side panel of a session's subagents: the list, or one subagent's messages. */
export function SubagentPanel(props: {
  sessionId: string;
  cwd: string;
  /** The subagents at work now. */
  list: SubagentInfo[];
  /** The others: kept out of the way, still openable. */
  finished: SubagentInfo[];
  onClearFinished: () => void;
  selected?: string;
  onSelect: (agentId: string | undefined) => void;
  onClose: () => void;
}) {
  const current = () => props.list.find((a) => a.agentId === props.selected) ?? props.finished.find((a) => a.agentId === props.selected);
  const item = (a: SubagentInfo, running: boolean) => (
    <li>
      <button type="button" class="subagent-item" onClick={() => (a.sessionId ? void openSessionById(a.provider ?? 'codex', a.sessionId) : props.onSelect(a.agentId))}>
        <Show when={running} fallback={<Icon name="bot" size={15} />}>
          <span class="spinner" aria-hidden="true" />
        </Show>
        <span class="subagent-desc">{a.description || a.agentId}</span>
        <span class="subagent-meta">
          <Show when={running}>{t('sub.running')} · </Show>
          <Show when={!a.sessionId}>{t('sub.messages', { count: formatNumber(a.total) })} · </Show>
          {ago(a.lastTimestamp)}
        </span>
        <Show when={running && (a.steps?.length ?? 0) > 1 && a.steps}>
          {(steps) => (
            <span
              class="subagent-steps"
              role="progressbar"
              aria-label={t('taskbar.label')}
              aria-valuemin={0}
              aria-valuemax={steps().length}
              aria-valuenow={steps().filter((s) => s === 'fatto').length}
            >
              <For each={steps()}>{(s) => <span classList={{ done: s === 'fatto', now: s === 'inCorso' }} />}</For>
            </span>
          )}
        </Show>
      </button>
    </li>
  );
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    e.preventDefault();
    props.onClose();
  };
  return (
    <aside class="side-panel" aria-label={t('sub.title')} onKeyDown={onKeyDown}>
      <header class="side-panel-head">
        <Show
          when={props.selected}
          fallback={
            <h2>
              {t('sub.title')} <span class="count">{props.list.length}</span>
            </h2>
          }
        >
          <button type="button" class="icon-btn" data-back onClick={() => props.onSelect(undefined)} aria-label={t('sub.all')} title={t('sub.all')}>
            <Icon name="arrowLeft" size={16} />
          </button>
          <h2 class="side-panel-title" title={current()?.description}>
            {current()?.description || t('sub.one')}
          </h2>
        </Show>
        <button type="button" class="icon-btn" onClick={() => props.onClose()} aria-label={t('sub.closePanel')} title={t('common.closeEsc')}>
          <Icon name="close" size={16} />
        </button>
      </header>
      <div class="side-panel-body">
        <Show
          when={props.selected}
          keyed
          fallback={
            <>
              <Show
                when={props.list.length}
                fallback={<p class="subagent-note">{props.finished.length ? t('sub.noneRunning') : t('sub.none')}</p>}
              >
                <ul class="subagent-list">
                  <For each={props.list}>{(a) => item(a, true)}</For>
                </ul>
              </Show>
              <Show when={props.finished.length}>
                <details class="subagent-done" open={!props.list.length}>
                  <summary>{t('sub.finished', { count: props.finished.length })}</summary>
                  <button type="button" class="icon-btn sm subagent-clear" onClick={() => props.onClearFinished()} aria-label={t('sub.clear')} title={t('sub.clearTitle')}>
                    <Icon name="trash" size={14} />
                  </button>
                  <ul class="subagent-list">
                    <For each={props.finished}>{(a) => item(a, false)}</For>
                  </ul>
                </details>
              </Show>
            </>
          }
        >
          {(agentId) => <SubagentThread sessionId={props.sessionId} agentId={agentId} cwd={props.cwd} />}
        </Show>
      </div>
    </aside>
  );
}
