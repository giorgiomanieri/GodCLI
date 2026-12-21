import { For, Show } from 'solid-js';

import { t } from '@/i18n';
import { Icon } from '@/icons';
import { openPalette } from '@/store';
import { activeKey, closeTab, focusTab, tabByKey, tabKeys, tabStatus, type TabStatus } from '@/tabs';
import { attentionFor } from '@/terminals';
import { sessionTitle } from '@/titles';
import { providerLabel } from '@/types';
import { ProviderDot } from '@/ui';

function TabItem(props: { tabKey: string; index: number }) {
  const tab = () => tabByKey(props.tabKey);
  const active = () => activeKey() === props.tabKey;
  const title = () => {
    const t = tab();
    return t ? sessionTitle(t.session) : '';
  };
  const status = (): TabStatus => {
    const t = tab();
    if (!t) return 'idle';
    if (t.session.id && attentionFor(t.session.provider, t.session.id)) return 'waiting';
    return tabStatus(props.tabKey) ?? 'idle';
  };
  const label = () => {
    const tb = tab();
    const s = status();
    const extra = s === 'working' ? t('tabs.working') : s === 'waiting' ? t('tabs.waiting') : '';
    return title() + (tb && !tb.choose ? ', ' + providerLabel[tb.session.provider] : '') + (extra ? ', ' + extra : '');
  };
  const hint = () => (props.index < 9 ? ' (' + t('key.ctrl') + '+' + (props.index + 1) + ')' : '');
  return (
    <Show when={tab()}>
      {(tb) => (
        <div class="tab" classList={{ active: active() }}>
          <button
            type="button"
            role="tab"
            class="tab-main"
            data-tab={props.tabKey}
            aria-selected={active()}
            aria-label={label()}
            tabIndex={active() || (!activeKey() && props.index === 0) ? 0 : -1}
            title={tb().session.cwd + hint()}
            onClick={() => focusTab(props.tabKey)}
            onMouseDown={(e) => e.button === 1 && e.preventDefault()}
            onAuxClick={(e) => e.button === 1 && closeTab(props.tabKey)}
          >
            <Show when={!tb().choose}>
              <ProviderDot provider={tb().session.provider} />
            </Show>
            <span class="tab-title">{title()}</span>
            <Show when={status() !== 'idle'}>
              <span class={'tab-status ' + status()} aria-hidden="true" />
            </Show>
          </button>
          <button
            type="button"
            class="tab-close"
            tabIndex={-1}
            aria-label={t('tabs.close', { title: title() })}
            title={t('tabs.closeTitle')}
            onClick={() => closeTab(props.tabKey)}
            onAuxClick={(e) => e.button === 1 && closeTab(props.tabKey)}
          >
            <Icon name="close" size={13} />
          </button>
        </div>
      )}
    </Show>
  );
}

/** The open conversations: click to show, middle-click or × to close, arrows to move. */
export function TabBar() {
  let bar!: HTMLDivElement;
  const focusKey = (key: string) => {
    focusTab(key);
    queueMicrotask(() => bar.querySelector<HTMLElement>('[data-tab="' + key + '"]')?.focus());
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const keys = tabKeys();
    const current = e.target instanceof HTMLElement ? e.target.dataset.tab : undefined;
    if (!current || !keys.length) return;
    const at = keys.indexOf(current);
    if (e.key === 'ArrowRight') focusKey(keys[(at + 1) % keys.length]);
    else if (e.key === 'ArrowLeft') focusKey(keys[(at - 1 + keys.length) % keys.length]);
    else if (e.key === 'Home') focusKey(keys[0]);
    else if (e.key === 'End') focusKey(keys[keys.length - 1]);
    else if (e.key === 'Delete') {
      closeTab(current);
      const next = activeKey();
      if (next) focusKey(next);
    } else return;
    e.preventDefault();
  };
  return (
    <div class="tabbar">
      <div class="tabs" role="tablist" aria-label={t('tabs.aria')} ref={bar} onKeyDown={onKeyDown}>
        <For each={tabKeys()}>{(key, i) => <TabItem tabKey={key} index={i()} />}</For>
      </div>
      <button type="button" class="icon-btn tab-new" onClick={() => openPalette({ mode: 'new' })} aria-label={t('common.newSession')} title={t('tabs.newTitle')}>
        <Icon name="plus" size={16} />
      </button>
    </div>
  );
}
