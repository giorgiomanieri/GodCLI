import { createResource, Match, Switch } from 'solid-js';

import { api, type AuthStatus, whenSignedOut } from '@/api';
import { t } from '@/i18n';
import { Icon, Logo } from '@/icons';
import { Login } from '@/Login';
import { Workspace } from '@/Workspace';

export function App() {
  const [status, { refetch }] = createResource(() => api<AuthStatus>('/auth/status'));
  // A call refused for lack of a sign-in: ask again, and the sign-in screen comes back if it ran out.
  whenSignedOut(() => void refetch());
  return (
    <Switch
      fallback={
        <main class="splash" aria-busy="true">
          <Logo size={40} />
          <span class="spinner" aria-label={t('common.loadingAria')} />
        </main>
      }
    >
      <Match when={status.error}>
        <main class="splash">
          <div class="splash-card" role="alert">
            <Icon name="alert" size={24} />
            <h1>{t('app.unreachable')}</h1>
            <p>{t('app.unreachableText')}</p>
            <button class="btn primary" onClick={() => void refetch()}>
              {t('common.retry')}
            </button>
          </div>
        </main>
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
