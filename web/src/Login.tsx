import { createSignal, Show } from 'solid-js';

import { api, ApiError } from '@/api';
import { t } from '@/i18n';
import { Icon, Logo } from '@/icons';

/** The first-run account form, or the login form once the account exists. */
export function Login(props: { setup: boolean; onDone: () => void }) {
  const [username, setUsername] = createSignal('');
  const [password, setPassword] = createSignal('');
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);

  const submit = async (event: SubmitEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      await api(props.setup ? '/auth/register' : '/auth/login', {
        method: 'POST',
        json: { username: username(), password: password() },
      });
      props.onDone();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('app.unreachable'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main class="auth">
      <form class="auth-card" onSubmit={submit}>
        <div class="auth-brand">
          <Logo size={36} />
          <div>
            <div class="auth-name">GodCLI</div>
            <div class="auth-tag">{t('login.tagline')}</div>
          </div>
        </div>
        <div>
          <h1>{props.setup ? t('login.createTitle') : t('login.signIn')}</h1>
          <p class="auth-sub">{props.setup ? t('login.setupSub') : t('login.signInSub')}</p>
        </div>
        <label class="field">
          <span>{t('login.user')}</span>
          <input class="input" autocomplete="username" value={username()} onInput={(e) => setUsername(e.currentTarget.value)} required autofocus />
        </label>
        <label class="field">
          <span>{t('login.password')}</span>
          <input
            class="input"
            type="password"
            autocomplete={props.setup ? 'new-password' : 'current-password'}
            minLength={props.setup ? 8 : undefined}
            value={password()}
            onInput={(e) => setPassword(e.currentTarget.value)}
            required
          />
          <Show when={props.setup}>
            <small class="field-hint">{t('login.min8')}</small>
          </Show>
        </label>
        <Show when={error()}>
          <p class="banner error" role="alert">
            <Icon name="alert" />
            <span class="banner-text">{error()}</span>
          </p>
        </Show>
        <button class="btn primary block lg" type="submit" disabled={busy()}>
          <Show when={busy()}>
            <span class="spinner" aria-hidden="true" />
          </Show>
          {props.setup ? t('login.create') : t('login.signIn')}
        </button>
      </form>
    </main>
  );
}
