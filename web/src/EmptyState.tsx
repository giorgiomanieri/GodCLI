import { For, onMount, Show } from 'solid-js';

import { loadingMany, loadMany, recentSessions } from '@/catalog';
import { ago, folderName } from '@/format';
import { Icon, Logo } from '@/icons';
import { openPalette, selectSession, sidebarHidden, toggleSidebar } from '@/store';
import { PROVIDERS, providerLabel } from '@/types';
import { Kbd, ProviderDot } from '@/ui';

function greeting(): string {
  const h = new Date().getHours();
  if (h < 13) return 'Buongiorno';
  if (h < 18) return 'Buon pomeriggio';
  return 'Buonasera';
}

/** The start screen: start a session, or reopen a recent one from any project. */
export function EmptyState() {
  onMount(() => void loadMany(8));
  const recent = () => recentSessions(8);
  return (
    <div class="home">
      <Show when={sidebarHidden()}>
        <button class="icon-btn home-menu" onClick={toggleSidebar} aria-label="Mostra progetti e sessioni" title="Progetti e sessioni (Ctrl+B)">
          <Icon name="menu" size={18} />
        </button>
      </Show>
      <div class="home-inner">
        <Logo size={40} />
        <h1>{greeting()}</h1>
        <p class="home-sub">Avvia una sessione nuova o riprendi una di quelle recenti.</p>
        <div class="home-actions">
          <For each={PROVIDERS}>
            {(p) => (
              <button class={'start-card ' + p} onClick={() => openPalette({ mode: 'new', provider: p })}>
                <span class="start-icon">
                  <Icon name="plus" size={18} />
                </span>
                <span class="start-text">
                  <strong>Nuova sessione {providerLabel[p]}</strong>
                  <small>Scegli la cartella del progetto</small>
                </span>
              </button>
            )}
          </For>
        </div>
        <p class="home-hint">
          <Kbd keys="Ctrl+K" /> cerca sessioni, progetti e comandi · <Kbd keys="?" /> tutte le scorciatoie
        </p>
        <section class="recent" aria-labelledby="recent-title">
          <h2 id="recent-title">Sessioni recenti</h2>
          <Show
            when={recent().length}
            fallback={<p class="muted">{loadingMany() ? 'Carico le sessioni…' : 'Ancora nessuna sessione: avviane una qui sopra.'}</p>}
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
                        {folderName(s.cwd)}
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
