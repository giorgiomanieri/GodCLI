import { createEffect, createSignal, Show } from 'solid-js';

import type { PageMeta } from '@/conversationState';
import { folderName } from '@/format';
import { HeaderMenu } from '@/HeaderMenu';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { InlineEdit } from '@/RowMenu';
import { clearRenameRequest, liveSession, renameRequest, renameSession } from '@/sessionActions';
import { CacheTimer, ContextMeter } from '@/SessionMeters';
import { openPalette, sidebarHidden, toggleSidebar } from '@/store';
import type { View } from '@/tabs';
import { sessionTitle } from '@/titles';
import type { Session } from '@/types';
import { ProviderBadge } from '@/ui';

/** The live state shown in the header pill. */
export type HeaderState = { kind: 'new' } | { kind: 'idle' } | { kind: 'working'; tool?: string } | { kind: 'waiting' };

function StatePill(props: { state: HeaderState }) {
  const text = () => {
    const s = props.state;
    if (s.kind === 'new') return t('state.new');
    if (s.kind === 'waiting') return t('state.waiting');
    if (s.kind === 'working') return s.tool ? t('state.workingTool', { tool: s.tool }) : t('state.working');
    return t('state.idle');
  };
  return (
    <span class={'pill ' + props.state.kind} role="status" aria-live="polite" title={text()}>
      <span class="pill-dot" aria-hidden="true" />
      <span class="pill-text">{text()}</span>
    </span>
  );
}

/** Title, agent, folder and state of the session, with the Chat | Terminale switch. */
export function SessionHeader(props: {
  session: Session;
  tabKey: string;
  state: HeaderState;
  meta?: PageMeta;
  /** The tab is the one shown. */
  active: boolean;
  view: View;
  onView: (v: View) => void;
  subagents: number;
  panelOpen: boolean;
  onSubagents: () => void;
}) {
  const title = () => (props.session.id ? sessionTitle(props.session) : t('common.newSession'));
  const view = () => props.view;
  const setView = (v: View) => props.onView(v);
  const canTerminal = () => !!props.session.id;
  const [editing, setEditing] = createSignal(false);
  // "Rinomina" from the palette: its dialog gives focus back first, so wait a moment.
  createEffect(() => {
    if (renameRequest() !== props.tabKey) return;
    clearRenameRequest();
    setTimeout(() => props.session.id && setEditing(true), 80);
  });
  const commit = (value: string) => {
    setEditing(false);
    const live = liveSession(props.session);
    const current = live.customTitle || title();
    if (value.trim() !== current.trim()) void renameSession(live, value);
  };
  return (
    <header class="session-head">
      <Show when={sidebarHidden()}>
        <button class="icon-btn" onClick={toggleSidebar} aria-label={t('header.showSidebar')} title={t('header.showSidebarTitle')}>
          <Icon name="menu" size={18} />
        </button>
      </Show>
      <div class="head-main">
        <Show
          when={editing()}
          fallback={
            <h1 class="head-title" title={props.session.id ? title() + '\n' + t('sessions.renameHint') : title()} onDblClick={() => props.session.id && setEditing(true)}>
              {title()}
            </h1>
          }
        >
          <InlineEdit class="head-title-edit" value={liveSession(props.session).customTitle || title()} label={t('sessions.renameField')} onCommit={commit} onCancel={() => setEditing(false)} />
        </Show>
        <div class="head-meta">
          <ProviderBadge provider={props.session.provider} />
          <span class="folder-chip" title={props.session.cwd}>
            <Icon name="folder" size={13} />
            {folderName(props.session.cwd)}
          </span>
          <Show when={props.session.model}>
            <span class="head-model">{props.session.model}</span>
          </Show>
          <Show when={props.session.id ? props.meta?.context : undefined}>{(c) => <ContextMeter context={c()} />}</Show>
          <Show when={props.session.id ? props.meta?.cache : undefined}>
            {(c) => <CacheTimer cache={c()} serverNow={props.meta?.serverNow} receivedAt={props.meta?.at ?? Date.now()} active={props.active} />}
          </Show>
          <Show when={props.subagents > 0}>
            <button type="button" class="head-link" aria-pressed={props.panelOpen} onClick={() => props.onSubagents()} title={t('header.subagentsTitle')}>
              <Icon name="bot" size={13} />
              {t('header.subagents', { count: props.subagents })}
            </button>
          </Show>
        </div>
      </div>
      <StatePill state={props.state} />
      <div class="seg" role="group" aria-label={t('header.viewAria')}>
        <button aria-pressed={view() === 'chat'} onClick={() => setView('chat')} title={t('header.chatTitle')}>
          <Icon name="chat" size={15} />
          <span class="seg-label">Chat</span>
        </button>
        <button
          aria-pressed={view() === 'terminal'}
          disabled={!canTerminal()}
          onClick={() => setView('terminal')}
          title={canTerminal() ? t('header.terminalTitle') : t('header.terminalLater')}
        >
          <Icon name="terminal" size={15} />
          <span class="seg-label">{t('header.terminal')}</span>
        </button>
      </div>
      <HeaderMenu session={props.session} tabKey={props.tabKey} />
      <button class="icon-btn" onClick={() => openPalette({ mode: 'all' })} aria-label={t('common.commands')} title={t('header.commandsTitle')}>
        <Icon name="command" size={18} />
      </button>
    </header>
  );
}
