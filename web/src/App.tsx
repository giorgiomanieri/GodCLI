import { createResource, Match, Switch } from 'solid-js';

import { api, type AuthStatus } from '@/api';
import { Login } from '@/Login';
import { Workspace } from '@/Workspace';

export function App() {
  const [status, { refetch }] = createResource(() => api<AuthStatus>('/auth/status'));
  return (
    <Switch fallback={<main class="app">…</main>}>
      <Match when={status.error}>
        <main class="app">Server non raggiungibile.</main>
      </Match>
      <Match when={status() && !status()!.signedIn}>
        <Login setup={status()!.needsSetup} onDone={refetch} />
      </Match>
      <Match when={status()?.signedIn}>
        <Workspace />
      </Match>
    </Switch>
  );
}
