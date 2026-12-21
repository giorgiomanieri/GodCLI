import { Show } from 'solid-js';

import { AgentBadge } from '@/AgentBadge';
import { clip } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { openSessionById } from '@/store';
import type { Message, Provider } from '@/types';

/** The calls with which a session opens another (GodCLI's sessions MCP server), by Claude or Codex. */
const SESSION_TOOL = /^mcp__godcli[-_]sessions__(open_session|create_nested_session)$/;

export const isSessionTool = (m: Message) => m.kind === 'tool_use' && SESSION_TOOL.test(m.toolName ?? '');

/** What a call says about the session it opened: from its input, and its result once there. */
export function sessionLaunch(m: Message) {
  const input = (m.toolInput ?? {}) as Record<string, unknown>;
  const nested = /create_nested_session$/.test(m.toolName ?? '');
  let out: Record<string, unknown> = {};
  const raw = m.toolResult?.content;
  const text = typeof raw === 'string' ? raw : Array.isArray(raw) ? raw.map((p) => (typeof p === 'string' ? p : String((p as { text?: unknown })?.text ?? ''))).join('') : '';
  if (text.trim().startsWith('{')) {
    try {
      out = JSON.parse(text) as Record<string, unknown>;
    } catch {
      // not JSON: an error text
    }
  }
  const str = (v: unknown) => (typeof v === 'string' ? v : '');
  return {
    nested,
    provider: (str(out.provider) || str(input.provider) || 'claude') as Provider,
    sessionId: str(out.sessionId) || str(input.sessionId),
    isNew: nested || !str(input.sessionId),
    title: str(input.title),
    message: str(input.message),
    starting: out.starting === true,
    done: !!m.toolResult,
    error: m.toolResult?.isError ? text : '',
  };
}

/**
 * A session this one opened, or wrote to: a card of its own in the chat, never folded into the
 * steps, so what was handed to other sessions stays in sight; a click opens it.
 */
export function SessionLaunchCard(props: { message: Message }) {
  const s = () => sessionLaunch(props.message);
  const label = () => (s().nested ? t('launch.nested') : s().isNew ? t('launch.new') : t('launch.message'));
  const state = () => (s().error ? t('launch.failed') : !s().done ? t('launch.sending') : s().starting ? t('launch.starting') : '');
  return (
    <div class="launch-card" classList={{ error: !!s().error }}>
      <AgentBadge provider={s().provider} />
      <div class="launch-main">
        <div class="launch-head">
          <span class="launch-kind">{label()}</span>
          <Show when={s().title}>
            <span class="launch-title">{s().title}</span>
          </Show>
          <Show when={state()}>
            <span class="work-flag">{state()}</span>
          </Show>
        </div>
        <Show when={s().message}>
          <div class="launch-msg muted">{clip(s().message, 220)}</div>
        </Show>
        <Show when={s().error}>
          <div class="launch-msg error">{clip(s().error, 300)}</div>
        </Show>
      </div>
      <Show when={s().sessionId}>
        <button type="button" class="btn sm" onClick={() => void openSessionById(s().provider, s().sessionId)}>
          <Icon name="panel" size={14} /> {t('launch.open')}
        </button>
      </Show>
    </div>
  );
}
