import { createEffect, createSignal, For, Show } from 'solid-js';

import { modelLabel } from '@/agents';

import { CloudMark } from '@/CloudMark';
import type { PageMeta } from '@/conversationState';
import { folderName } from '@/format';
import { HeaderMenu } from '@/HeaderMenu';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { InlineEdit } from '@/RowMenu';
import { clearRenameRequest, liveSession, renameRequest, renameSession } from '@/sessionActions';
import { CacheTimer, ContextMeter } from '@/SessionMeters';
import { ExtrasIcon } from '@/ExtrasIcons';
import { usePopover } from '@/popover';
import { narrow, openPalette, sidebarHidden, toggleSidebar } from '@/store';
import type { View } from '@/tabs';
import { sessionTitle } from '@/titles';
import { isPerTurn, type Session } from '@/types';
import { AgentBadge } from '@/AgentBadge';
import { TokenBreakdown } from '@/TokenBreakdown';
import { gaugesShown, SystemGauges, toggleGauges } from '@/SystemGauges';
import type { Pane } from '@/workspaceState';

/** The live state shown in the header pill. */
export type HeaderState = { kind: 'new' } | { kind: 'idle' } | { kind: 'working'; tool?: string } | { kind: 'waiting'; stuck?: boolean };

export function StatePill(props: { state: HeaderState }) {
  const text = () => {
    const s = props.state;
    if (s.kind === 'new') return t('state.new');
    if (s.kind === 'waiting') return t(s.stuck ? 'cv.stuck' : 'state.waiting');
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

type Choice = { id: string; label: string; icon: 'chat' | 'terminal' | 'folder' | 'list' | 'check' | 'gauge' | 'sparkle'; title: string; disabled: boolean; pressed: boolean; pick: () => void };

/** On a phone the four views are a menu instead of buttons. */
function ViewMenu(props: { choices: Choice[]; label: string }) {
  const pop = usePopover();
  const current = () => props.choices.find((c) => c.pressed) ?? props.choices[0];
  return (
    <div class="menu-anchor ws-view-menu" ref={pop.root}>
      <button type="button" class="btn sm" ref={pop.trigger} onClick={pop.toggle} aria-haspopup="menu" aria-expanded={pop.open()} aria-label={props.label}>
        <Icon name={current().icon} size={15} />
        <span class="ws-view-label">{current().label}</span>
        <Icon name="chevron" size={12} class="ws-chev open" />
      </button>
      <Show when={pop.open()}>
        <div class="menu ws-view-list" role="menu" onKeyDown={pop.onKeyDown}>
          <For each={props.choices}>
            {(c) => (
              <button
                type="button"
                role="menuitemradio"
                data-item
                class="menu-item"
                aria-checked={c.pressed}
                disabled={c.disabled}
                onClick={() => {
                  pop.close();
                  c.pick();
                }}
              >
                <Icon name={c.icon} size={15} />
                <span class="grow">{c.label}</span>
                <Icon name="check" size={14} class="menu-check" />
              </button>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}

/** Title, agent, folder and state of the session, with the Chat | Terminale | File | Git switch. */
export function SessionHeader(props: {
  session: Session;
  /** The model that is answering (shownModel). */
  model: string;
  tabKey: string;
  state: HeaderState;
  meta?: PageMeta;
  /** The tab is the one shown. */
  active: boolean;
  view: View;
  onView: (v: View) => void;
  /** Chat (with its terminal), the project's files, or git. */
  pane: Pane;
  onPane: (p: Pane) => void;
  /** The Skills panel beside the chat: whether it is open, and its toggle. */
  skillsOpen: boolean;
  onSkills: () => void;
  subagents: number;
  /** Finished sessions it started, which the lists leave out: this is the way to them. */
  subagentsDone: number;
  panelOpen: boolean;
  onSubagents: () => void;
  /** The project's work queue: how many items wait for the person, whether its panel is open, and its toggle (none without a project). */
  codaCount?: number;
  codaOpen?: boolean;
  onCoda?: () => void;
}) {
  const title = () => (props.session.id ? sessionTitle(props.session) : t('common.newSession'));
  const view = () => props.view;
  const phoneChat = () => narrow() && props.pane === 'chat' && view() === 'chat';
  const setView = (v: View) => props.onView(v);
  const canTerminal = () => !!props.session.id && !isPerTurn(props.session.provider);
  const canFiles = () => !!props.session.cwd;
  const choices = (): Choice[] => [
    { id: 'chat', label: 'Chat', icon: 'chat', title: t('header.chatTitle'), disabled: false, pressed: props.pane === 'chat' && view() === 'chat', pick: () => (props.onPane('chat'), setView('chat')) },
    {
      id: 'terminal',
      label: t('header.terminal'),
      icon: 'terminal',
      title: canTerminal() ? t('header.terminalTitle') : t('header.terminalLater'),
      disabled: !canTerminal(),
      pressed: props.pane === 'chat' && view() === 'terminal',
      pick: () => (props.onPane('chat'), setView('terminal')),
    },
    { id: 'files', label: t('ws.files'), icon: 'folder', title: t('ws.filesTitle'), disabled: !canFiles(), pressed: props.pane === 'files', pick: () => props.onPane('files') },
    { id: 'usage', label: t('usage.tab'), icon: 'gauge', title: t('usage.tabTitle'), disabled: false, pressed: props.pane === 'usage', pick: () => props.onPane('usage') },
    { id: 'skills', label: t('skills.tab'), icon: 'sparkle', title: t('skills.tabTitle'), disabled: false, pressed: props.skillsOpen, pick: () => props.onSkills() },
  ];
  const [editing, setEditing] = createSignal(false);
  /** "Consumo per fonte" (with the rtk switch), beside the work queue: Claude sessions only. */
  const [saving, setSaving] = createSignal(false);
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
      <Show when={saving()}>
        <TokenBreakdown sessionId={props.session.id} onClose={() => setSaving(false)} />
      </Show>
      <Show when={sidebarHidden()}>
        <button class="icon-btn" onClick={toggleSidebar} aria-label={t('header.showSidebar')} title={t('header.showSidebarTitle')}>
          <Icon name={phoneChat() ? 'arrowLeft' : 'menu'} size={phoneChat() ? 22 : 18} />
        </button>
      </Show>
      <div class="head-main">
        <Show
          when={editing()}
          fallback={
            <h1 class="head-title" classList={{ 'sr-only': !phoneChat() }} title={props.session.id ? title() + '\n' + t('sessions.renameHint') : title()} onDblClick={() => props.session.id && setEditing(true)}>
              {title()}
            </h1>
          }
        >
          <InlineEdit class="head-title-edit" value={liveSession(props.session).customTitle || title()} label={t('sessions.renameField')} onCommit={commit} onCancel={() => setEditing(false)} />
        </Show>
        <div class="head-meta">
          <AgentBadge provider={props.session.provider} model={props.model} />
          <span class="folder-chip" title={props.session.cwd}>
            <Icon name="folder" size={13} />
            {folderName(props.session.cwd)}
            <CloudMark path={props.session.cwd} />
          </span>
          <Show when={props.model}>
            <span class="head-model" title={props.model}>{modelLabel(props.session.provider, props.model)}</span>
          </Show>
          <Show when={props.session.id ? props.meta?.context : undefined}>{(c) => <ContextMeter context={c()} />}</Show>
          <Show when={props.session.id ? props.meta?.cache : undefined}>
            {(c) => <CacheTimer cache={c()} serverNow={props.meta?.serverNow} receivedAt={props.meta?.at ?? Date.now()} active={props.active} />}
          </Show>
          <Show when={props.subagents > 0 || props.subagentsDone > 0}>
            <button type="button" class="head-link" aria-pressed={props.panelOpen} onClick={() => props.onSubagents()} title={t('header.subagentsTitle')}>
              <Icon name="bot" size={13} />
              {props.subagents > 0 ? t('header.subagents', { count: props.subagents }) : t('header.subagentsDone', { count: props.subagentsDone })}
            </button>
          </Show>
          <Show when={props.onCoda}>
            {(toggle) => (
              <button
                type="button"
                class="head-link coda-toggle"
                aria-pressed={!!props.codaOpen}
                aria-label={t('coda.toggle')}
                onClick={() => toggle()()}
                title={t('coda.toggleHint') + ((props.codaCount ?? 0) > 0 ? '\n' + t('coda.waitingCount', { count: props.codaCount ?? 0 }) : '')}
              >
                <ExtrasIcon name="queue" size={13} />
                <span class="coda-label">{t('coda.toggle')}</span>
                <Show when={(props.codaCount ?? 0) > 0}>
                  <span class="coda-count">{props.codaCount}</span>
                </Show>
              </button>
            )}
          </Show>
          <Show when={props.session.id && props.session.provider === 'claude'}>
            <button type="button" class="head-link saving-toggle" aria-pressed={saving()} aria-label={t('saving.menu')} title={t('saving.menu')} onClick={() => setSaving(true)}>
              <Icon name="gauge" size={13} />
            </button>
          </Show>
        </div>
      </div>
      <Show when={gaugesShown() && props.active && !narrow()}>
        <SystemGauges />
      </Show>
      <Show
        when={!narrow()}
        fallback={<ViewMenu choices={choices()} label={t('header.viewAria')} />}
      >
        <div class="seg" role="group" aria-label={t('header.viewAria')}>
          <For each={choices()}>
            {(c) => (
              <button aria-pressed={c.pressed} disabled={c.disabled} onClick={() => c.pick()} title={c.title}>
                <Icon name={c.icon} size={15} />
                <span class="seg-label">{c.label}</span>
              </button>
            )}
          </For>
        </div>
      </Show>
      <button
        type="button"
        class="icon-btn gauges-toggle"
        aria-pressed={gaugesShown()}
        onClick={toggleGauges}
        aria-label={gaugesShown() ? t('gauges.hide') : t('gauges.show')}
        title={gaugesShown() ? t('gauges.hide') : t('gauges.show')}
      >
        <Icon name="cpu" size={17} />
      </button>
      <HeaderMenu session={props.session} tabKey={props.tabKey} phoneChat={phoneChat()} />
      <button class="icon-btn head-commands" onClick={() => openPalette({ mode: 'all' })} aria-label={t('common.commands')} title={t('header.commandsTitle')}>
        <Icon name="command" size={18} />
      </button>
    </header>
  );
}
