import { For, onMount, Show } from 'solid-js';

import { CloudMark } from '@/CloudMark';
import { agentFor, installed, loadAgents } from '@/agents';
import { loadingMany, loadMany, projects, recentSessions } from '@/catalog';
import { openAgents } from '@/dialogs';
import { ago, folderName } from '@/format';
import { t } from '@/i18n';
import { Icon, Logo } from '@/icons';
import { openExternal } from '@/remote';
import { SetupCard } from '@/SetupCard';
import { settingUp } from '@/setup';
import { openPalette, selectSession, startChoosing, sidebarHidden, toggleSidebar } from '@/store';
import { PROVIDERS, providerLabel, type Provider } from '@/types';
import { Kbd, ProviderDot } from '@/ui';

function greeting(): string {
  const h = new Date().getHours();
  if (h < 13) return t('home.morning');
  if (h < 18) return t('home.afternoon');
  return t('home.evening');
}

/** The start screen: start a session, or reopen a recent one from any project. */
export function EmptyState() {
  onMount(() => {
    void loadMany(8);
    void loadAgents();
  });
  // A missing Claude Code or Codex opens Agenti, whose button installs it; another CLI opens its official page.
  const installable = (p: Provider) => p === 'claude' || p === 'codex';
  const start = (p: Provider) => {
    const url = agentFor(p)?.installUrl;
    if (!installed(p) && installable(p)) openAgents();
    else if (!installed(p) && url) openExternal(url);
    else startChoosing('', p);
  };
  const recent = () => recentSessions(8);
  return (
    <div class="home">
      <Show when={sidebarHidden()}>
        <button class="icon-btn home-menu" onClick={toggleSidebar} aria-label={t('header.showSidebar')} title={t('header.showSidebarTitle')}>
          <Icon name="menu" size={18} />
        </button>
      </Show>
      <div class="home-inner">
        <Logo size={40} />
        <h1>{greeting()}</h1>
        <p class="home-sub">{t('home.sub')}</p>
        <SetupCard />
        <div class="home-actions">
          <For each={PROVIDERS}>
            {(p) => (
              <button class={'start-card ' + p} classList={{ 'more-missing': !installed(p) }} onClick={() => start(p)}>
                <span class="start-icon">
                  <Icon name={installed(p) ? 'plus' : 'download'} size={18} />
                </span>
                <span class="start-text">
                  <strong>{t('common.newAgent', { agent: providerLabel[p] })}</strong>
                  <small>{installed(p) ? t('home.pickFolder') : settingUp(p) ? t('setup.installing') : installable(p) ? t('agents.install') : t('more.notInstalledOpen')}</small>
                </span>
              </button>
            )}
          </For>
        </div>
        <p class="home-hint">
          <Kbd keys="Ctrl+K" /> {t('home.hintSearch')} · <Kbd keys="?" /> {t('home.hintShortcuts')}
        </p>
        <section class="recent" aria-labelledby="recent-title">
          <h2 id="recent-title">{t('common.recentSessions')}</h2>
          <Show
            when={recent().length}
            fallback={<p class="muted">{loadingMany() ? t('home.loadingSessions') : t('home.noSessions')}</p>}
          >
            <ul class="recent-list">
              <For each={recent()}>
                {(s) => (
                  <li>
                    <button class="recent-row" onClick={() => selectSession(s)} title={s.title}>
                      <ProviderDot provider={s.provider} />
                      <span class="recent-title">{s.title || s.id.slice(0, 8)}</span>
                      <span class="recent-project" title={s.cwd}>
                        <Icon name="folder" size={13} />
                        {projects()?.find((p) => p.path === s.cwd)?.name || folderName(s.cwd)}
                        <CloudMark path={s.cwd} />
                      </span>
                      <span class="recent-ago">{ago(s.lastActivity)}</span>
                    </button>
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </section>
      </div>
    </div>
  );
}
