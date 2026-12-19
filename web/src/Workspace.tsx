import { createSignal, Match, Show, Switch } from 'solid-js';

import { api, ApiError } from '@/api';
import { Conversation } from '@/Conversation';
import { Sidebar } from '@/Sidebar';
import { TerminalView } from '@/TerminalView';
import type { Provider, Session } from '@/types';

type TerminalInfo = { id: string; kind: string; dir: string; exited: boolean };

/** The signed-in screen: projects and sessions on the left, the conversation or its terminal on the right. */
export function Workspace() {
  const [session, setSession] = createSignal<Session>();
  const [terminal, setTerminal] = createSignal<TerminalInfo>();
  const [error, setError] = createSignal('');

  const select = (s: Session) => {
    setTerminal(undefined);
    setSession(s);
  };

  /** An empty conversation for a folder: its first message creates the session. */
  const startNew = (cwd: string, provider: Provider) => {
    setTerminal(undefined);
    // Unmount any conversation first, so nothing of it (a message still being sent) carries over.
    setSession(undefined);
    setSession({ provider, id: '', title: '', cwd, model: '', firstTimestamp: '', lastActivity: '' });
  };

  const created = (id: string) => {
    const s = session();
    if (s) setSession({ ...s, id, lastActivity: new Date().toISOString() });
  };

  const resume = async () => {
    const s = session();
    if (!s) return;
    setError('');
    try {
      setTerminal(await api<TerminalInfo>('/terminals', { method: 'POST', json: { kind: s.provider, dir: s.cwd, resume: s.id } }));
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Errore');
    }
  };

  return (
    <div class="workspace">
      <aside class="sidebar">
        <h1>GodCLI</h1>
        <Sidebar selected={session()} onSelect={select} onNew={startNew} />
      </aside>
      <main class="main">
        <Show when={error()}>
          <p class="error banner">{error()}</p>
        </Show>
        <Switch fallback={<p class="hint">Scegli una sessione.</p>}>
          <Match when={terminal()} keyed>
            {(t) => (
              <div class="terminal-pane">
                <header class="conversation-head">
                  <strong>{session()?.title}</strong>
                  <button onClick={() => setTerminal(undefined)}>Torna alla conversazione</button>
                </header>
                <TerminalView id={t.id} />
              </div>
            )}
          </Match>
          <Match when={session()}>
            <Conversation session={session()!} onResume={resume} onCreated={created} />
          </Match>
        </Switch>
      </main>
    </div>
  );
}
