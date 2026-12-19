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
};

/** Only the window on this computer updates GodCLI; a phone never sees this. */
const local = ['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname);

/** A new version downloaded and verified: one click restarts GodCLI into it (closing it installs it too). */
export function UpdateNotice() {
  const [status, setStatus] = createSignal<UpdateStatus>();
  const [restarting, setRestarting] = createSignal(false);
  const load = () => {
    if (local) void api<UpdateStatus>('/update').then(setStatus).catch(() => undefined);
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
      await api('/update/restart', { method: 'POST' });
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
            <span>{restarting() ? t('update.restarting') : t('update.hint')}</span>
          </div>
          <Show when={s().url}>
            {(url) => (
              <button class="btn ghost" onClick={() => notes(url())}>
                {t('update.notes')}
              </button>
            )}
          </Show>
          <button class="btn primary" disabled={restarting()} onClick={() => void restart()}>
            {t('update.restart')}
          </button>
        </div>
      )}
    </Show>
  );
}
