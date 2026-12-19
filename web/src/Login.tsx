import { createSignal, Show } from 'solid-js';

import { api, ApiError } from '@/api';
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
      setError(e instanceof ApiError ? e.message : 'Server non raggiungibile');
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
            <div class="auth-tag">Claude Code e Codex in una chat</div>
          </div>
        </div>
        <div>
          <h1>{props.setup ? 'Crea l’account' : 'Accedi'}</h1>
          <p class="auth-sub">{props.setup ? 'Serve solo la prima volta, per proteggere l’accesso a GodCLI.' : 'Inserisci utente e password.'}</p>
        </div>
        <label class="field">
          <span>Utente</span>
          <input class="input" autocomplete="username" value={username()} onInput={(e) => setUsername(e.currentTarget.value)} required autofocus />
        </label>
        <label class="field">
          <span>Password</span>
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
            <small class="field-hint">Almeno 8 caratteri.</small>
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
          {props.setup ? 'Crea account' : 'Accedi'}
        </button>
      </form>
    </main>
  );
}
