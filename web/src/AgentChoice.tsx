import { For, onMount, Show } from 'solid-js';

import { agentFor, installed, loadAgents } from '@/agents';
import { openAgents } from '@/dialogs';
import { folderName } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { openExternal } from '@/remote';
import { chooseAgent, sidebarHidden, toggleSidebar } from '@/store';
import { tabByKey } from '@/tabs';
import { PROVIDERS, providerLabel, type Provider } from '@/types';

/** A new conversation whose agent is still to be chosen: a card per agent; a click starts the chat with it. */
export function AgentChoice(props: { tabKey: string; active: boolean }) {
  onMount(() => void loadAgents());
  const cwd = () => tabByKey(props.tabKey)?.session.cwd ?? '';
  // A missing Claude Code or Codex opens Agenti, whose button installs it; another CLI opens its official page.
  const installable = (p: Provider) => p === 'claude' || p === 'codex';
  const start = (p: Provider) => {
    const url = agentFor(p)?.installUrl;
    if (!installed(p) && installable(p)) openAgents();
    else if (!installed(p) && url) openExternal(url);
    else chooseAgent(props.tabKey, p);
  };
  return (
    <section class="session agent-choice" classList={{ hidden: !props.active }} aria-hidden={!props.active}>
      <Show when={sidebarHidden()}>
        <button class="icon-btn home-menu" onClick={toggleSidebar} aria-label={t('header.showSidebar')} title={t('header.showSidebarTitle')}>
          <Icon name="menu" size={18} />
        </button>
      </Show>
      <div class="home-inner">
        <div class="new-hero">
          <h2>{t('chat.newIn', { folder: folderName(cwd()) })}</h2>
          <p>{t('sidebar.choose.hint')}</p>
          <p class="muted mono" title={cwd()}>
            {cwd()}
          </p>
        </div>
        <div class="home-actions" role="group" aria-label={t('sidebar.choose.hint')}>
          <For each={PROVIDERS}>
            {(p) => (
              <button class={'start-card ' + p} classList={{ 'more-missing': !installed(p) }} onClick={() => start(p)}>
                <span class="start-icon">
                  <Icon name={installed(p) ? 'plus' : 'download'} size={18} />
                </span>
                <span class="start-text">
                  <strong>{providerLabel[p]}</strong>
                  <small>{installed(p) ? t('sidebar.choose.start') : installable(p) ? t('agents.install') : t('more.notInstalledOpen')}</small>
                </span>
              </button>
            )}
          </For>
        </div>
      </div>
    </section>
  );
}
