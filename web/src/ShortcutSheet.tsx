import { For } from 'solid-js';

import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { setHelp } from '@/store';
import { Kbd, Modal } from '@/ui';

const GROUPS: [Key, [string, Key][]][] = [
  [
    'sheet.general',
    [
      ['Ctrl+K', 'common.searchAll'],
      ['Ctrl+N', 'common.newSession'],
      ['Ctrl+B', 'common.toggleSidebar'],
      ['Ctrl+,', 'settings.title'],
      ['?', 'sheet.thisGuide'],
    ],
  ],
  [
    'sheet.tabs',
    [
      ['Ctrl+Tab', 'sheet.nextTab'],
      ['Ctrl+1', 'sheet.goTab'],
      ['Ctrl+W', 'sheet.closeTab'],
    ],
  ],
  [
    'sheet.session',
    [
      ['Ctrl+`', 'sheet.toggleView'],
      ['Enter', 'sheet.send'],
      ['Shift+Enter', 'sheet.newline'],
      ['Esc', 'common.stopTurn'],
      ['Ctrl+V', 'sheet.pasteImage'],
      ['Ctrl+F', 'chattools.find.open'],
      ['Alt+B', 'chattools.sheet.background'],
      ['/clear', 'sheet.clearCmd'],
    ],
  ],
  [
    'sheet.requests',
    [
      ['Enter', 'sheet.allow'],
      ['Esc', 'sheet.deny'],
      ['1-9', 'sheet.option'],
    ],
  ],
];

/** "?": every shortcut on one sheet. */
export function ShortcutSheet() {
  return (
    <Modal label={t('common.shortcuts')} class="sheet" onClose={() => setHelp(false)}>
      <header class="sheet-head">
        <h2>{t('common.shortcuts')}</h2>
        <button class="icon-btn" onClick={() => setHelp(false)} aria-label={t('common.close')}>
          <Icon name="close" />
        </button>
      </header>
      <For each={GROUPS}>
        {([title, rows]) => (
          <section class="sheet-group">
            <h3>{t(title)}</h3>
            <dl>
              <For each={rows}>
                {([keys, text]) => (
                  <div class="sheet-row">
                    <dt>
                      <Kbd keys={keys} />
                    </dt>
                    <dd>{t(text)}</dd>
                  </div>
                )}
              </For>
            </dl>
          </section>
        )}
      </For>
    </Modal>
  );
}
