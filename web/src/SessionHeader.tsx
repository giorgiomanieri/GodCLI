import { Show } from 'solid-js';

import { folderName } from '@/format';
import { Icon } from '@/icons';
import { openPalette, setView, sidebarHidden, toggleSidebar, view } from '@/store';
import type { Session } from '@/types';
import { ProviderBadge } from '@/ui';

/** The live state shown in the header pill. */
export type HeaderState = { kind: 'new' } | { kind: 'idle' } | { kind: 'working'; tool?: string } | { kind: 'waiting' };

function StatePill(props: { state: HeaderState }) {
  const text = () => {
    const s = props.state;
    if (s.kind === 'new') return 'Nuova';
    if (s.kind === 'waiting') return 'Ti serve una risposta';
    if (s.kind === 'working') return s.tool ? 'Al lavoro: ' + s.tool : 'Al lavoro';
    return 'In attesa';
  };
  return (
    <span class={'pill ' + props.state.kind} role="status" aria-live="polite" title={text()}>
      <span class="pill-dot" aria-hidden="true" />
      <span class="pill-text">{text()}</span>
    </span>
  );
}

/** Title, agent, folder and state of the session, with the Chat | Terminale switch. */
export function SessionHeader(props: { session: Session; state: HeaderState }) {
  const title = () => props.session.title || (props.session.id ? 'Sessione ' + props.session.id.slice(0, 8) : 'Nuova sessione');
  const canTerminal = () => !!props.session.id;
  return (
    <header class="session-head">
      <Show when={sidebarHidden()}>
        <button class="icon-btn" onClick={toggleSidebar} aria-label="Mostra progetti e sessioni" title="Progetti e sessioni (Ctrl+B)">
          <Icon name="menu" size={18} />
        </button>
      </Show>
      <div class="head-main">
        <h1 class="head-title" title={title()}>
          {title()}
        </h1>
        <div class="head-meta">
          <ProviderBadge provider={props.session.provider} />
          <span class="folder-chip" title={props.session.cwd}>
            <Icon name="folder" size={13} />
            {folderName(props.session.cwd)}
          </span>
          <Show when={props.session.model}>
            <span class="head-model">{props.session.model}</span>
          </Show>
        </div>
      </div>
      <StatePill state={props.state} />
      <div class="seg" role="group" aria-label="Vista della sessione">
        <button aria-pressed={view() === 'chat'} onClick={() => setView('chat')} title="Chat (Ctrl+`)">
          <Icon name="chat" size={15} />
          <span class="seg-label">Chat</span>
        </button>
        <button
          aria-pressed={view() === 'terminal'}
          disabled={!canTerminal()}
          onClick={() => setView('terminal')}
          title={canTerminal() ? 'Terminale della sessione (Ctrl+`, il tasto sotto Esc)' : 'Disponibile dopo il primo messaggio'}
        >
          <Icon name="terminal" size={15} />
          <span class="seg-label">Terminale</span>
        </button>
      </div>
      <button class="icon-btn" onClick={() => openPalette({ mode: 'all' })} aria-label="Comandi" title="Comandi e ricerca (Ctrl+K)">
        <Icon name="command" size={18} />
      </button>
    </header>
  );
}
