import { Show, createSignal } from 'solid-js';

import { SessionAccountItems } from '@/AccountSwitch';
import { requestChatTool } from '@/chatTools';
import { canClear, openAgents, requestClear } from '@/dialogs';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { usePopover } from '@/popover';
import { startNew } from '@/store';
import { closeTab } from '@/tabs';
import type { Session } from '@/types';
import { Kbd } from '@/ui';
import { TokenBreakdown } from '@/TokenBreakdown';

/** The whole session saved as a file, in each format. */
/** "⋯" in the session header: what can be done with this conversation. */
export function HeaderMenu(props: { session: Session; tabKey: string }) {
  const pop = usePopover();
  const [saving, setSaving] = createSignal(false);
  const run = (fn: () => void) => () => {
    pop.close(false);
    fn();
  };
  return (
    <div class="menu-anchor" ref={pop.root}>
      <button type="button" class="icon-btn" ref={pop.trigger} aria-haspopup="menu" aria-expanded={pop.open()} onClick={pop.toggle} aria-label={t('header.more')} title={t('header.more')}>
        <Icon name="more" size={18} />
      </button>
      <Show when={pop.open()}>
        <div class="menu header-menu" role="menu" aria-label={t('header.menuAria')} onKeyDown={pop.onKeyDown}>
          <Show when={canClear(props.tabKey)}>
            <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => requestClear(props.tabKey))}>
              <Icon name="eraser" size={15} />
              <span class="grow">{t('common.clearContext')}</span>
              <span class="menu-hint">/clear</span>
            </button>
          </Show>
          <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => startNew(props.session.cwd, props.session.provider))}>
            <Icon name="plus" size={15} />
            <span class="grow">{t('common.newInFolder')}</span>
          </button>
          <button type="button" role="menuitem" data-item class="menu-item" onClick={run(openAgents)}>
            <Icon name="settings" size={15} />
            <span class="grow">{t('common.agentsAndModels')}</span>
          </button>
          <SessionAccountItems session={props.session} onDone={() => pop.close()} />
          <Show when={props.session.id}>
            <div class="menu-sep" role="separator" />
            <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => requestChatTool(props.tabKey, { kind: 'find' }))}>
              <Icon name="search" size={15} />
              <span class="grow">{t('chattools.find.open')}</span>
              <Kbd keys="Ctrl+F" />
            </button>
          </Show>
          <Show when={props.session.id && props.session.provider === 'claude'}>
            <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => setSaving(true))}>
              <Icon name="gauge" size={15} />
              <span class="grow">{t('saving.menu')}</span>
            </button>
          </Show>
          <div class="menu-sep" role="separator" />
          <button type="button" role="menuitem" data-item class="menu-item" onClick={run(() => closeTab(props.tabKey))}>
            <Icon name="close" size={15} />
            <span class="grow">{t('palette.closeTab')}</span>
            <Kbd keys="Ctrl+W" />
          </button>
        </div>
      </Show>
      <Show when={saving()}>
        <TokenBreakdown sessionId={props.session.id} onClose={() => setSaving(false)} />
      </Show>
    </div>
  );
}
