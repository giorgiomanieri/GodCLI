import { onCleanup, onMount, Show } from 'solid-js';

import { loadProjects, refreshCatalog } from '@/catalog';
import { CommandPalette } from '@/CommandPalette';
import { EmptyState } from '@/EmptyState';
import { useEvent } from '@/events';
import { isEditable } from '@/format';
import { SessionView } from '@/SessionView';
import { ShortcutSheet } from '@/ShortcutSheet';
import { Sidebar } from '@/Sidebar';
import { closePalette, drawerOpen, help, narrow, openPalette, palette, session, setDrawerOpen, setHelp, sidebarOpen, toggleSidebar, toggleView } from '@/store';
import { useTerminalEvents } from '@/terminals';

/** The signed-in screen: where (projects and sessions) on the left, the session in the centre. */
export function Workspace() {
  useTerminalEvents();
  useEvent('session_started', refreshCatalog);
  onMount(() => void loadProjects());

  const onKey = (e: KeyboardEvent) => {
    const mod = e.ctrlKey || e.metaKey;
    const key = e.key.toLowerCase();
    if (mod && !e.altKey && (e.code === 'Backquote' || e.key === '`')) {
      e.preventDefault();
      toggleView();
      return;
    }
    // Inside the terminal every other key belongs to the CLI.
    if (e.target instanceof HTMLElement && e.target.closest('.xterm')) return;
    if (mod && !e.shiftKey && !e.altKey && key === 'k') {
      e.preventDefault();
      if (palette()) closePalette();
      else openPalette({ mode: 'all' });
    } else if (mod && !e.shiftKey && !e.altKey && key === 'n') {
      e.preventDefault();
      openPalette({ mode: 'new' });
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
        <Show when={session()} fallback={<EmptyState />}>
          <SessionView session={session()!} />
        </Show>
      </main>
      <Show when={palette()} keyed>
        {(m) => <CommandPalette mode={m} />}
      </Show>
      <Show when={help()}>
        <ShortcutSheet />
      </Show>
    </div>
  );
}
