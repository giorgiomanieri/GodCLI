import { For } from 'solid-js';

import { Icon } from '@/icons';
import { setHelp } from '@/store';
import { Kbd, Modal } from '@/ui';

const GROUPS: [string, [string, string][]][] = [
  [
    'Generale',
    [
      ['Ctrl+K', 'Cerca sessioni, progetti e comandi'],
      ['Ctrl+N', 'Nuova sessione'],
      ['Ctrl+B', 'Mostra o nascondi progetti e sessioni'],
      ['?', 'Questa guida'],
    ],
  ],
  [
    'Schede',
    [
      ['Ctrl+Tab', 'Scheda successiva (Ctrl+Maiusc+Tab: precedente)'],
      ['Ctrl+1', 'Vai alla scheda 1…8 (Ctrl+9: l’ultima)'],
      ['Ctrl+W', 'Chiudi la scheda (anche clic centrale)'],
    ],
  ],
  [
    'Sessione',
    [
      ['Ctrl+`', 'Passa da chat a terminale e ritorno (il tasto sotto Esc)'],
      ['Invio', 'Invia il messaggio'],
      ['Maiusc+Invio', 'A capo, continuando gli elenchi'],
      ['Esc', 'Interrompi il turno in corso'],
      ['Ctrl+V', 'Incolla un’immagine nel messaggio'],
      ['/clear', 'Azzera il contesto (Claude)'],
    ],
  ],
  [
    'Richieste e domande',
    [
      ['Invio', 'Consenti, invia le risposte o approva il piano'],
      ['Esc', 'Nega, annulla o rifiuta'],
      ['1-9', 'Scegli un’opzione della domanda'],
    ],
  ],
];

/** "?": every shortcut on one sheet. */
export function ShortcutSheet() {
  return (
    <Modal label="Scorciatoie da tastiera" class="sheet" onClose={() => setHelp(false)}>
      <header class="sheet-head">
        <h2>Scorciatoie da tastiera</h2>
        <button class="icon-btn" onClick={() => setHelp(false)} aria-label="Chiudi">
          <Icon name="close" />
        </button>
      </header>
      <For each={GROUPS}>
        {([title, rows]) => (
          <section class="sheet-group">
            <h3>{title}</h3>
            <dl>
              <For each={rows}>
                {([keys, text]) => (
                  <div class="sheet-row">
                    <dt>
                      <Kbd keys={keys} />
                    </dt>
                    <dd>{text}</dd>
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
