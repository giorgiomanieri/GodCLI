import { Show } from 'solid-js';

import { canClear, openAgents, requestClear, requestSwitch } from '@/dialogs';
import { Icon } from '@/icons';
import { usePopover } from '@/popover';
import { startNew } from '@/store';
import { closeTab } from '@/tabs';
import { otherProvider, providerLabel, type Session } from '@/types';
import { Kbd } from '@/ui';

/** "⋯" in the session header: what can be done with this conversation. */
export function HeaderMenu(props: { session: Session; tabKey: string }) {
  const pop = usePopover();
  const run = (fn: () => void) => () => {
    pop.close(false);
    fn();
  };
  const other = () => otherProvider(props.session.provider);
  return (
    <div class="menu-anchor" ref={pop.root}>
      <button type="button" class="icon-btn" ref={pop.trigger} aria-haspopup="menu" aria-expanded={pop.open()} onClick={pop.toggle} aria-label="Altre azioni" title="Altre azioni">
        <Icon name="more" size={18} />
      </button>
      <Show when={pop.open()}>
        <div class="menu header-menu" role="menu" aria-label="Azioni della conversazione" onKeyDown={pop.onKeyDown}>
          <Show when={canClear(props.tabKey)}>
            <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => requestClear(props.tabKey))}>
              <Icon name="eraser" size={15} />
              <span class="grow">Azzera contesto</span>
              <span class="menu-hint">/clear</span>
            </button>
          </Show>
          <Show when={props.session.id}>
            <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => requestSwitch(props.tabKey))}>
              <Icon name="swap" size={15} />
              <span class="grow">Passa a {providerLabel[other()]}…</span>
            </button>
          </Show>
          <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => startNew(props.session.cwd, props.session.provider))}>
            <Icon name="plus" size={15} />
            <span class="grow">Nuova sessione in questa cartella</span>
          </button>
          <button type="button" role="menuitem" data-item class="menu-item" onClick={run(openAgents)}>
            <Icon name="settings" size={15} />
            <span class="grow">Agenti e modelli</span>
          </button>
          <div class="menu-sep" role="separator" />
          <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => closeTab(props.tabKey))}>
            <Icon name="close" size={15} />
            <span class="grow">Chiudi scheda</span>
            <Kbd keys="Ctrl+W" />
          </button>
        </div>
      </Show>
    </div>
  );
}
