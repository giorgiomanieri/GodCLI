import { createSignal, Show } from 'solid-js';

import { api, ApiError } from '@/api';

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
    <form class="login" onSubmit={submit}>
      <h1>GodCLI</h1>
      <p>{props.setup ? 'Crea l’account per usare GodCLI.' : 'Accedi.'}</p>
      <label>
        Utente
        <input autocomplete="username" value={username()} onInput={(e) => setUsername(e.currentTarget.value)} required />
      </label>
      <label>
        Password
        <input
          type="password"
          autocomplete={props.setup ? 'new-password' : 'current-password'}
          minLength={props.setup ? 8 : undefined}
          value={password()}
          onInput={(e) => setPassword(e.currentTarget.value)}
          required
        />
      </label>
      <Show when={error()}>
        <p class="error" role="alert">{error()}</p>
      </Show>
      <button type="submit" disabled={busy()}>{props.setup ? 'Crea account' : 'Accedi'}</button>
    </form>
  );
}
