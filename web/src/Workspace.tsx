import { createSignal, For, Show } from 'solid-js';

import { api, ApiError } from '@/api';
import { TerminalView } from '@/TerminalView';

type TerminalInfo = { id: string; kind: string; dir: string; exited: boolean };

/** The signed-in screen: the terminals, and a form to start one. */
export function Workspace() {
  const [terminals, setTerminals] = createSignal<TerminalInfo[]>([]);
  const [active, setActive] = createSignal<string>();
  const [dir, setDir] = createSignal('');
  const [kind, setKind] = createSignal('claude');
  const [error, setError] = createSignal('');

  const refresh = async () => setTerminals(await api<TerminalInfo[]>('/terminals'));
  void refresh();

  const start = async (event: SubmitEvent) => {
    event.preventDefault();
    setError('');
    try {
      const term = await api<TerminalInfo>('/terminals', { method: 'POST', json: { kind: kind(), dir: dir() } });
      await refresh();
      setActive(term.id);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Errore');
    }
  };

  return (
    <div class="workspace">
      <aside class="sidebar">
        <h1>GodCLI</h1>
        <form class="new-terminal" onSubmit={start}>
          <input placeholder="Cartella del progetto" value={dir()} onInput={(e) => setDir(e.currentTarget.value)} required />
          <select value={kind()} onChange={(e) => setKind(e.currentTarget.value)}>
            <option value="claude">Claude</option>
            <option value="codex">Codex</option>
            <option value="shell">Terminale</option>
          </select>
          <button type="submit">Avvia</button>
        </form>
        <Show when={error()}>
          <p class="error">{error()}</p>
        </Show>
        <ul class="terminal-list">
          <For each={terminals()}>
            {(t) => (
              <li classList={{ active: active() === t.id, exited: t.exited }} onClick={() => setActive(t.id)}>
                <strong>{t.kind}</strong> <span>{t.dir}</span>
              </li>
            )}
          </For>
        </ul>
      </aside>
      <main class="main">
        <Show when={active()} keyed fallback={<p class="hint">Avvia o scegli un terminale.</p>}>
          {(id) => <TerminalView id={id} onClosed={() => void refresh()} />}
        </Show>
      </main>
    </div>
  );
}
