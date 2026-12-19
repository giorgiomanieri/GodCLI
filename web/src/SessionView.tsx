import { createEffect, createMemo, createSignal, on, onCleanup, onMount, Show } from 'solid-js';

import { hasSessions, loadSessions } from '@/catalog';
import { useConversation } from '@/conversationState';
import { Conversation } from '@/Conversation';
import { openTerminalDialog } from '@/dialogs';
import { t } from '@/i18n';
import { useLinks } from '@/links';
import { SessionHeader, type HeaderState } from '@/SessionHeader';
import { setControls } from '@/store';
import { SubagentPanel } from '@/SubagentPanel';
import { useSubagents } from '@/subagents';
import { clearTabStatus, setTabStatus, tabByKey, updateTab, type Tab, type View } from '@/tabs';
import { rememberTerminal } from '@/terminals';
import { TerminalPane } from '@/TerminalPane';
import { providerLabel } from '@/types';

/** A tab's session: its header, and its chat or terminal, two views of the same thing. Kept while the tab is open. */
export function SessionView(props: { tabKey: string; active: boolean }) {
  // The tab can go away before this view does: keep its last state meanwhile.
  const tab = createMemo<Tab>((prev) => tabByKey(props.tabKey) ?? prev, tabByKey(props.tabKey) as Tab);
  const session = () => tab().session;
  const view = (): View => tab().view;
  const setView = (v: View) => updateTab(props.tabKey, { view: v });

  const c = useConversation(session, () => props.active, props.tabKey);
  const links = useLinks(session);
  const subagents = useSubagents(session);
  /** The subagents panel: closed, the list (''), or one subagent. */
  const [panel, setPanel] = createSignal<string>();
  const [terminalUsed, setTerminalUsed] = createSignal(false);

  onMount(() => !hasSessions(session().cwd) && void loadSessions(session().cwd));
  // The terminal is opened on first use and then kept, hidden, while the session stays.
  createEffect(
    on(
      () => session().id,
      (_current, previous) => {
        if (previous === '') return;
        setTerminalUsed(false);
        setPanel(undefined);
      },
    ),
  );
  createEffect(() => view() === 'terminal' && session().id && setTerminalUsed(true));

  createEffect(() => props.active && setControls({ working: c.activity().state !== 'idle', stop: () => void c.stop() }));
  onCleanup(() => props.active && setControls(undefined));

  const state = (): HeaderState => {
    if (!session().id) return c.attention() ? { kind: 'waiting' } : { kind: 'new' };
    if (c.needsYou()) return { kind: 'waiting' };
    if (c.activity().state === 'working') return { kind: 'working', tool: c.activity().tool };
    return { kind: 'idle' };
  };
  createEffect(() => {
    const s = state().kind;
    setTabStatus(props.tabKey, s === 'waiting' ? 'waiting' : s === 'working' || c.pending().length ? 'working' : 'idle');
  });
  onCleanup(() => clearTabStatus(props.tabKey));

  const openTerminal = (terminalId: string) => {
    const s = session();
    // A new session has no terminal view yet: its terminal opens in a dialog.
    if (!s.id) return openTerminalDialog(terminalId, t('term.titleOf', { agent: providerLabel[s.provider] }));
    rememberTerminal(s.provider, s.id, terminalId);
    setView('terminal');
  };

  return (
    <section class="session" classList={{ hidden: !props.active }} aria-hidden={!props.active}>
      <SessionHeader
        session={session()}
        tabKey={props.tabKey}
        state={state()}
        view={view()}
        onView={setView}
        meta={c.meta()}
        active={props.active}
        subagents={subagents().length}
        panelOpen={panel() !== undefined}
        onSubagents={() => setPanel(panel() === undefined ? '' : undefined)}
      />
      <div class="session-body">
        <Conversation
          c={c}
          session={session()}
          tabKey={props.tabKey}
          hidden={!props.active || view() === 'terminal'}
          active={props.active}
          links={links()}
          onOpenTerminal={openTerminal}
          onOpenSubagent={(id) => setPanel(id)}
        />
        <Show when={terminalUsed() && session().id} keyed>
          {(_id) => <TerminalPane session={session()} visible={props.active && view() === 'terminal'} />}
        </Show>
        <Show when={panel() !== undefined && session().id}>
          <SubagentPanel
            sessionId={session().id}
            cwd={session().cwd}
            list={subagents()}
            selected={panel() || undefined}
            onSelect={(id) => setPanel(id ?? '')}
            onClose={() => setPanel(undefined)}
          />
        </Show>
      </div>
    </section>
  );
}
