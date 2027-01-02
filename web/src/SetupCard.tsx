import { For, onMount, Show, type JSX } from 'solid-js';

import { openSettings } from '@/dialogs';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { loadSetup, retrySetup, setup, type SetupItem } from '@/setup';

const STATE: Record<SetupItem['state'], Key> = { waiting: 'setup.waiting', installing: 'setup.installing', done: 'setup.done', failed: 'setup.failed' };

/** On a new computer: what GodCLI is installing by itself for the agents, and how it goes. */
export function SetupCard(): JSX.Element {
  onMount(() => void loadSetup());
  const failed = () => setup().items.some((i) => i.state === 'failed');
  return (
    <Show when={setup().items.length}>
      <section class="setup-card" aria-labelledby="setup-title">
        <h2 id="setup-title">{setup().running ? t('setup.title') : failed() ? t('setup.partly') : t('setup.ready')}</h2>
        <p class="muted">{setup().running ? t('setup.hint') : failed() ? t('setup.failedHint') : t('setup.signIn')}</p>
        <ul role="status">
          <For each={setup().items}>
            {(i) => (
              <li class={i.state} title={i.error}>
                <Show when={i.state !== 'installing'} fallback={<span class="spinner" aria-hidden="true" />}>
                  <Icon name={i.state === 'done' ? 'check' : i.state === 'failed' ? 'alert' : 'clock'} size={15} />
                </Show>
                <strong>{i.name}</strong>
                <span class="muted">{t(STATE[i.state])}</span>
              </li>
            )}
          </For>
        </ul>
        <Show when={!setup().running}>
          <div class="setup-actions">
            <Show when={failed()}>
              <button type="button" class="btn sm" onClick={() => void retrySetup()}>
                <Icon name="refresh" size={14} /> {t('setup.retry')}
              </button>
            </Show>
            <button type="button" class="btn sm ghost" onClick={() => openSettings('browser')}>
              {t('setup.chrome')}
            </button>
          </div>
        </Show>
      </section>
    </Show>
  );
}
