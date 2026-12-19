import { For, Show } from 'solid-js';

import { lang, LANGS, setLang, t } from '@/i18n';
import { Icon } from '@/icons';
import { usePopover } from '@/popover';

/** The language of the interface: a globe button that opens the list of languages, each in its own name. */
export function LanguageMenu() {
  const pop = usePopover();
  return (
    <div class="menu-anchor" ref={pop.root}>
      <button
        type="button"
        class="icon-btn"
        ref={pop.trigger}
        aria-haspopup="menu"
        aria-expanded={pop.open()}
        onClick={pop.toggle}
        aria-label={t('common.language')}
        title={t('sidebar.languageTitle')}
      >
        <Icon name="globe" size={17} />
      </button>
      <Show when={pop.open()}>
        <div class="menu lang-menu" role="menu" aria-label={t('common.language')} onKeyDown={pop.onKeyDown}>
          <For each={LANGS}>
            {(l) => (
              <button
                type="button"
                role="menuitemradio"
                data-item
                class="menu-item"
                lang={l.code}
                aria-checked={lang() === l.code}
                onClick={() => {
                  setLang(l.code);
                  pop.close();
                }}
              >
                <Icon name="check" size={14} class="menu-check" />
                <span class="grow">{l.name}</span>
              </button>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}
