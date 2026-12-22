import { For, Show } from 'solid-js';

import { t, type Key } from '@/i18n';
import { ICON_GROUPS, closeRowIconPicker, picking, rowIcon, setRowIcon } from '@/rowIcons';
import { showNotice } from '@/sessionActions';
import { errorText } from '@/format';
import { Modal } from '@/ui';

/** The icon picker of a sidebar row (right click, "Cambia icona"). */
export function RowIconPickerHost() {
  return (
    <Show when={picking()}>
      {(p) => {
        const choose = (icon: string) => {
          // Read before closing: once the picker is gone, p() throws and nothing was saved.
          const { key } = p();
          closeRowIconPicker();
          void setRowIcon(key, icon).catch((e) => showNotice(errorText(e), 'error'));
        };
        return (
          <Modal label={t('rowIcon.title')} class="dialog row-icon-dialog" onClose={closeRowIconPicker}>
            <header class="dialog-head">
              <div>
                <h2>{t('rowIcon.title')}</h2>
                <p class="muted">{p().name}</p>
              </div>
            </header>
            <For each={ICON_GROUPS}>
              {(g) => (
                <section class="row-icon-group">
                  <h3>{t(('rowIcon.group.' + g.id) as Key)}</h3>
                  <div class="row-icon-grid">
                    <For each={g.icons}>
                      {(icon) => (
                        <button type="button" class="row-icon-btn" classList={{ on: rowIcon(p().key) === icon }} aria-pressed={rowIcon(p().key) === icon} onClick={() => choose(icon)}>
                          {icon}
                        </button>
                      )}
                    </For>
                  </div>
                </section>
              )}
            </For>
            <footer class="dialog-foot">
              <button type="button" class="btn" disabled={!rowIcon(p().key)} onClick={() => choose('')}>
                {t('rowIcon.reset')}
              </button>
              <button type="button" class="btn" onClick={closeRowIconPicker}>
                {t('common.cancel')}
              </button>
            </footer>
          </Modal>
        );
      }}
    </Show>
  );
}
