import { canReveal, revealInExplorer } from '@/FileTree';
import { createEffect, createMemo, createSignal, lazy, on, onCleanup, onMount, Show } from 'solid-js';

import { hasSessions, loadSessions } from '@/catalog';
import { CodaPanel } from '@/CodaPanel';
import { codaPanelOpen, setCodaPanelOpen, useCoda } from '@/codaState';
import { useConversation } from '@/conversationState';
import { Conversation } from '@/Conversation';
import { openTerminalDialog } from '@/dialogs';
import { t } from '@/i18n';
import { chatPathHandlers, useLinks } from '@/links';
import { SessionHeader, type HeaderState } from '@/SessionHeader';
import { shownModel } from '@/shownModel';
import { narrow, setControls } from '@/store';
import { SkillsPanel } from '@/SkillsPanel';
import { SubagentPanel } from '@/SubagentPanel';
import { useSubagents } from '@/subagents';
import { clearTabStatus, setTabStatus, tabByKey, updateTab, type Tab, type View } from '@/tabs';
import { rememberTerminal } from '@/terminals';
import { TerminalPane } from '@/TerminalPane';
import { providerLabel } from '@/types';
import { openInFiles, paneOf, setPane } from '@/workspaceState';
import { useBackStep } from '@/backClose';

// The Files and Git views load with their first use.
const FilesPane = lazy(() => import('@/FilesPane').then((m) => ({ default: m.FilesPane })));
const UsagePanel = lazy(() => import('@/UsagePanel').then((m) => ({ default: m.UsagePanel })));

/** A tab's session: its header, and its chat or terminal, two views of the same thing. Kept while the tab is open. */
export function SessionView(props: { tabKey: string; active: boolean }) {
  // The tab can go away before this view does: keep its last state meanwhile.
  const tab = createMemo<Tab>((prev) => tabByKey(props.tabKey) ?? prev, tabByKey(props.tabKey) as Tab);
  const session = () => tab().session;
  const view = (): View => tab().view;
  const setView = (v: View) => updateTab(props.tabKey, { view: v });
  const pane = () => (session().cwd || paneOf(props.tabKey) === 'usage' ? paneOf(props.tabKey) : 'chat');
  // Each view is built the first time it is shown, then kept (open file, scroll, selection).
  const [filesUsed, setFilesUsed] = createSignal(false);
  const [usageUsed, setUsageUsed] = createSignal(false);
  createEffect(() => {
    if (pane() === 'files') setFilesUsed(true);
    if (pane() === 'usage') setUsageUsed(true);
  });
  // The views gone through since the chat, for the phone's Back; reaching the chat starts over.
  const [trail, setTrail] = createSignal<string[]>([]);
  const screen = () => (pane() === 'chat' ? view() : pane());
  createEffect(
    on(screen, (now, before) => {
      if (now === 'chat') setTrail([]);
      else if (before && before !== now) setTrail((all) => (all.at(-1) === now ? all.slice(0, -1) : [...all, before]));
    }),
  );
  useBackStep(() => {
    const to = trail().at(-1);
    if (!props.active || !to) return;
    return () => {
      if (to === 'chat' || to === 'terminal') {
        setPane(props.tabKey, 'chat');
        setView(to);
      } else setPane(props.tabKey, to as ReturnType<typeof paneOf>);
    };
  });
  const chatPaths = chatPathHandlers(
    () => session().cwd,
    // On this computer a path opens in the system's file manager; from a phone, in the Files view.
    (p) => {
      if (!canReveal()) return openInFiles(p.path, p.line, p.col, props.tabKey);
      const cwd = (session().cwd || '').replace(/[\\/]+$/, '');
      // Absolute as written; else inside the project, then inside the user's folder.
      const tries = /^([a-zA-Z]:[\\/]|[\\/]|~)/.test(p.path) ? [p.path] : [cwd && cwd + '/' + p.path, '~/' + p.path].filter(Boolean);
      void (async () => {
        for (const abs of tries) {
          try {
            await revealInExplorer(abs);
            return;
          } catch {
            /* the next place */
          }
        }
        openInFiles(p.path, p.line, p.col, props.tabKey);
      })();
    },
  );

  const c = useConversation(session, () => props.active, props.tabKey);
  const links = useLinks(session);
  const subagents = useSubagents(session, () => c.activity().state !== 'idle');
  /** The subagents panel: closed, the list (''), or one subagent. */
  const [panel, setPanel] = createSignal<string>();
  const [skills, setSkills] = createSignal(false);
  const toggleSkills = () => {
    const next = !(skills() && pane() === 'chat');
    // It stands beside the chat, and takes the subagents' place.
    if (next && pane() !== 'chat') setPane(props.tabKey, 'chat');
    if (next) setPanel(undefined);
    setSkills(next);
  };
  createEffect(() => panel() !== undefined && setSkills(false));
  const [terminalUsed, setTerminalUsed] = createSignal(false);
  // The project's work queue beside the chat: on a wide screen one choice kept for every tab,
  // on a phone (where it covers the chat) opened for the moment only.
  const [phoneCoda, setPhoneCoda] = createSignal(false);
  const codaShown = () => !!session().cwd && pane() === 'chat' && (narrow() ? phoneCoda() : codaPanelOpen());
  const coda = useCoda(session, codaShown, () => props.active);
  const toggleCoda = () => {
    const next = !codaShown();
    // The panel stands beside the chat: from Files or Tasks the button brings both.
    if (next && pane() !== 'chat') setPane(props.tabKey, 'chat');
    if (narrow()) setPhoneCoda(next);
    else setCodaPanelOpen(next);
  };
  const closeCoda = () => (narrow() ? setPhoneCoda(false) : setCodaPanelOpen(false));

  onMount(() => !hasSessions(session().cwd) && void loadSessions(session().cwd));
  // The terminal is opened on first use and then kept, hidden, while the session stays.
  createEffect(
    on(
      createMemo(() => session().id),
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
    if (c.needsYou()) return { kind: 'waiting', stuck: !!c.stuck() };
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
        model={shownModel(c.messages(), tab().pick, tab().launch?.model || session().model)}
        tabKey={props.tabKey}
        state={state()}
        view={view()}
        onView={setView}
        pane={pane()}
        onPane={(p) => setPane(props.tabKey, p)}
        meta={c.meta()}
        active={props.active}
        subagents={subagents.running().length}
        subagentsDone={subagents.finished().filter((a) => a.sessionId).length}
        panelOpen={panel() !== undefined}
        skillsOpen={skills() && pane() === 'chat'}
        onSkills={toggleSkills}
        onSubagents={() => setPanel(panel() === undefined ? '' : undefined)}
        codaCount={coda.waitingCount()}
        codaOpen={codaShown()}
        onCoda={session().cwd ? toggleCoda : undefined}
      />
      <div class="session-body">
        <div class="ws-chat-wrap" onMouseOver={chatPaths.onMouseOver} onClick={chatPaths.onClick}>
        <Conversation
          c={c}
          session={session()}
          tabKey={props.tabKey}
          hidden={!props.active || view() === 'terminal' || pane() !== 'chat'}
          active={props.active}
          links={links()}
          onOpenTerminal={openTerminal}
          onOpenSubagent={(id) => setPanel(id)}
          subagentsRunning={subagents.running().length}
          onSubagents={() => setPanel(panel() === undefined ? '' : undefined)}
        />
        </div>
        <Show when={terminalUsed() && session().id} keyed>
          {(_id) => <TerminalPane session={session()} visible={props.active && pane() === 'chat' && view() === 'terminal'} />}
        </Show>
        <Show when={filesUsed() && session().cwd} keyed>
          {(cwd) => (
            <div class="ws-pane" classList={{ hidden: pane() !== 'files' }}>
              <FilesPane root={cwd} tabKey={props.tabKey} visible={props.active && pane() === 'files'} />
            </div>
          )}
        </Show>
        <Show when={usageUsed()}>
          <div class="ws-pane usage-pane" classList={{ hidden: pane() !== 'usage' }}>
            <UsagePanel active={pane() === 'usage'} />
          </div>
        </Show>
        <Show when={codaShown()}>
          <CodaPanel snapshot={coda.snapshot()} failed={coda.failed()} onClose={closeCoda} onChanged={() => void coda.refresh()} />
        </Show>
        {/* Kept while another view is shown, so its chat goes on. */}
        <Show when={skills()}>
          <div class="skills-slot" classList={{ hidden: pane() !== 'chat' }}>
            <SkillsPanel provider={session().provider} cwd={session().cwd} active={props.active && pane() === 'chat'} onClose={() => setSkills(false)} />
          </div>
        </Show>
        <Show when={panel() !== undefined && session().id && pane() === 'chat'}>
          <SubagentPanel
            sessionId={session().id}
            cwd={session().cwd}
            list={subagents.running()}
            finished={subagents.finished()}
            onClearFinished={subagents.clearFinished}
            selected={panel() || undefined}
            onSelect={(id) => setPanel(id ?? '')}
            onClose={() => setPanel(undefined)}
          />
        </Show>
      </div>
    </section>
  );
}
