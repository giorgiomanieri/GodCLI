import { createEffect, createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import { loadProjects, refreshCatalog } from '@/catalog';
import { requestChatTool } from '@/chatTools';
import { CommandPalette } from '@/CommandPalette';
import { DialogHost } from '@/DialogHost';
import { openSettings } from '@/dialogs';
import { EmptyState } from '@/EmptyState';
import { useEvent, watch } from '@/events';
import { isEditable } from '@/format';
import { SessionView } from '@/SessionView';
import { AgentChoice } from '@/AgentChoice';
import { ShortcutSheet } from '@/ShortcutSheet';
import { Sidebar } from '@/Sidebar';
import { loadSettings } from '@/settings';
import { closePalette, drawerOpen, help, narrow, openPalette, openSessionById, palette, setControls, setDrawerOpen, setHelp, sidebarOpen, startChoosing, toggleSidebar, toggleView } from '@/store';
import { TabBar } from '@/TabBar';
import { activeKey, closeTab, cycleTab, jumpTab, moveSession, tabByKey, tabKeys, tabs } from '@/tabs';
import { useTerminalEvents } from '@/terminals';
import { WorkspaceDialogHost } from '@/WorkspaceDialogs';
import { paneOf, sendRequest, setPane, type Pane } from '@/workspaceState';

/** The signed-in screen: where (projects and sessions) on the left, the session in the centre. */
export function Workspace() {
  useTerminalEvents();
  useEvent('session_started', refreshCatalog);
  // /clear, or a copy to another account: Claude goes on under a new id, and
  // the tabs of the old one follow it.
  useEvent('session_started', (e) => {
    if (e.previousSessionId && (e.reason === 'clear' || e.reason === 'account')) moveSession(e.provider, e.previousSessionId, e.sessionId);
  });
  // A click on a Windows notification asks to show its session.
  useEvent('open_session', (e) => void openSessionById(e.provider, e.sessionId));
  onMount(() => {
    void loadProjects();
    void loadSettings();
  });

  // A tab's view is built the first time it is shown, then kept (scroll, draft, terminal).
  const [visited, setVisited] = createSignal<ReadonlySet<string>>(new Set());
  createEffect(() => {
    const k = activeKey();
    if (k && !visited().has(k)) setVisited(new Set([...visited(), k]));
  });
  const mounted = () => tabKeys().filter((k) => visited().has(k));
  createEffect(() => {
    if (activeKey()) return;
    watch();
    setControls(undefined);
  });

  const onKey = (e: KeyboardEvent) => {
    const mod = e.ctrlKey || e.metaKey;
    const key = e.key.toLowerCase();
    if (mod && !e.altKey && (e.code === 'Backquote' || e.key === '`')) {
      e.preventDefault();
      toggleView();
      return;
    }
    // Tabs: also from inside the terminal, except Ctrl+W (delete word there).
    if (mod && !e.altKey && e.key === 'Tab') {
      e.preventDefault();
      cycleTab(e.shiftKey ? -1 : 1);
      return;
    }
    const digit = /^Digit([1-9])$/.exec(e.code)?.[1] ?? (/^[1-9]$/.test(e.key) ? e.key : undefined);
    if (mod && !e.altKey && !e.shiftKey && digit && tabs().length) {
      e.preventDefault();
      jumpTab(Number(digit));
      return;
    }
    // Inside the terminal every other key belongs to the CLI.
    if (e.target instanceof HTMLElement && e.target.closest('.xterm')) return;
    // A session's views: Alt+1 Chat, Alt+2 File, Alt+3 Utilizzo; Ctrl+P a file, Ctrl+Shift+F search in files.
    const tab = activeKey();
    const hasFolder = !!tabs().find((x) => x.key === tab)?.session.cwd;
    const paneKey = /^Digit([123])$/.exec(e.code)?.[1];
    if (e.altKey && !mod && !e.shiftKey && paneKey && tab && hasFolder) {
      e.preventDefault();
      setPane(tab, (['chat', 'files', 'usage'] as Pane[])[Number(paneKey) - 1]);
      return;
    }
    if (mod && !e.altKey && !e.shiftKey && key === 'p' && tab && hasFolder) {
      e.preventDefault();
      sendRequest(tab, { kind: 'quickOpen' });
      return;
    }
    if (mod && !e.altKey && e.shiftKey && key === 'f' && tab && hasFolder) {
      e.preventDefault();
      sendRequest(tab, { kind: 'search' });
      return;
    }
    // The chat's own tools: Ctrl+F find in chat, Alt+B (Ctrl+B is the sidebar here) the running command to the background.
    const inChat = !!tab && paneOf(tab) === 'chat' && tabs().find((x) => x.key === tab)?.view !== 'terminal';
    if (mod && !e.altKey && !e.shiftKey && key === 'f' && tab && inChat) {
      e.preventDefault();
      requestChatTool(tab, { kind: 'find' });
      return;
    }
    if (e.altKey && !mod && !e.shiftKey && e.code === 'KeyB' && tab && inChat) {
      e.preventDefault();
      requestChatTool(tab, { kind: 'background' });
      return;
    }
    if (mod && !e.shiftKey && !e.altKey && key === 'k') {
      e.preventDefault();
      if (palette()) closePalette();
      else openPalette({ mode: 'all' });
    } else if (mod && !e.shiftKey && !e.altKey && key === 'n') {
      e.preventDefault();
      startChoosing();
    } else if (mod && !e.shiftKey && !e.altKey && key === 'w' && activeKey()) {
      e.preventDefault();
      closeTab(activeKey() ?? '');
    } else if (mod && !e.shiftKey && !e.altKey && e.key === ',') {
      e.preventDefault();
      closePalette();
      setHelp(false);
      openSettings();
    } else if (mod && !e.shiftKey && !e.altKey && key === 'b') {
      e.preventDefault();
      toggleSidebar();
    } else if (e.key === '?' && !mod && !palette() && !isEditable(e.target)) {
      e.preventDefault();
      setHelp(!help());
    } else if (e.key === 'Escape' && narrow() && drawerOpen() && !e.defaultPrevented) {
      setDrawerOpen(false);
    }
  };
  document.addEventListener('keydown', onKey);
  onCleanup(() => document.removeEventListener('keydown', onKey));

  return (
    <div class="workspace" classList={{ 'side-collapsed': !narrow() && !sidebarOpen(), 'drawer-open': narrow() && drawerOpen() }}>
      <Sidebar />
      <Show when={narrow() && drawerOpen()}>
        <div class="backdrop" onClick={() => setDrawerOpen(false)} />
      </Show>
      <main class="main">
        <Show when={tabs().length}>
          <TabBar />
        </Show>
        <Show when={!activeKey()}>
          <EmptyState />
        </Show>
        <For each={mounted()}>
          {(key) => (
            <Show when={!tabByKey(key)?.choose} fallback={<AgentChoice tabKey={key} active={activeKey() === key} />}>
              <SessionView tabKey={key} active={activeKey() === key} />
            </Show>
          )}
        </For>
      </main>
      <Show when={palette()} keyed>
        {(m) => <CommandPalette mode={m} />}
      </Show>
      <Show when={help()}>
        <ShortcutSheet />
      </Show>
      <DialogHost />
      <WorkspaceDialogHost />
    </div>
  );
}
