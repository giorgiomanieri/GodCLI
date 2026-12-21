import { createSignal, onCleanup, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { t } from '@/i18n';
import { Icon } from '@/icons';

type UpdateStatus = {
  current: string;
  latest?: string;
  notes?: string;
  url?: string;
  state: 'idle' | 'checking' | 'downloading' | 'ready' | 'error';
  error?: string;
  enabled: boolean;
  /** false on a phone: the restart is done from the computer. */
  local?: boolean;
};

/**
 * Restarts GodCLI into the downloaded version, then waits for it to answer again (the phone's
 * tunnel comes back with it) and reloads the page. Rejects when the restart was refused.
 */
export async function restartForUpdate(): Promise<void> {
  const before = await api<UpdateStatus>('/update').catch(() => undefined);
  await api('/update/restart', { method: 'POST' });
  const until = Date.now() + 3 * 60_000;
  await new Promise((r) => setTimeout(r, 4000));
  while (Date.now() < until) {
    const now = await api<UpdateStatus>('/update').catch(() => undefined);
    // A new version, or the previous one back after a failed start: either way GodCLI is up.
    if (now && (now.current !== before?.current || now.state !== 'ready')) break;
    await new Promise((r) => setTimeout(r, 3000));
  }
  location.reload();
}

/** A new version downloaded and verified: one click restarts GodCLI into it (closing it installs it too). */
export function UpdateNotice() {
  const [status, setStatus] = createSignal<UpdateStatus>();
  const [restarting, setRestarting] = createSignal(false);
  const load = () => {
    void api<UpdateStatus>('/update').then(setStatus).catch(() => undefined);
  };
  onMount(() => {
    const first = setTimeout(load, 20_000);
    const every = setInterval(load, 10 * 60_000);
    onCleanup(() => {
      clearTimeout(first);
      clearInterval(every);
    });
  });
  const restart = async () => {
    setRestarting(true);
    try {
      await restartForUpdate();
    } catch {
      setRestarting(false);
    }
  };
  const notes = (url: string) => void api('/open', { method: 'POST', json: { url } }).catch(() => window.open(url, '_blank', 'noopener'));

  return (
    <Show when={status()?.state === 'ready' && status()}>
      {(s) => (
        <div class="update-notice" role="status">
          <Icon name="download" size={16} />
          <div class="grow">
            <strong>{t('update.ready', { version: s().latest ?? '' })}</strong>
            <span>{restarting() ? t('update.restarting') : s().local === false ? t('about.remoteOnly') : t('update.hint')}</span>
          </div>
          <Show when={s().url}>
            {(url) => (
              <button class="btn ghost" onClick={() => notes(url())}>
                {t('update.notes')}
              </button>
            )}
          </Show>
          <Show when={s().local !== false}>
            <button class="btn primary" disabled={restarting()} onClick={() => void restart()}>
              {t('update.restart')}
            </button>
          </Show>
        </div>
      )}
    </Show>
  );
}
