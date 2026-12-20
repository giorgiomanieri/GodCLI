import { createSignal, For, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { loadProjects, projects } from '@/catalog';
import { closeDialog, openTerminalDialog } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { openExternal } from '@/remote';
import { activeTab } from '@/tabs';
import { Modal } from '@/ui';

const WEB = 'https://claude.ai/code';

/**
 * Claude Code on the web: bring a cloud session to this computer (claude --teleport, in a
 * terminal, from the list when no link is given), or queue a message in one (claude -p --cloud).
 * A cloud session cannot be read from here: its answers are on claude.ai/code.
 */
export function CloudDialog() {
  onMount(() => void loadProjects());
  const [dir, setDir] = createSignal(activeTab()?.session.cwd ?? '');
  const [link, setLink] = createSignal('');
  const [target, setTarget] = createSignal('');
  const [text, setText] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [sent, setSent] = createSignal('');
  const folder = () => dir() || projects()?.[0]?.path || '';

  const teleport = async () => {
    setBusy(true);
    setError('');
    try {
      const term = await api<{ id: string }>('/cloud/teleport', { method: 'POST', json: { target: link().trim(), dir: folder(), cols: 120, rows: 32 } });
      openTerminalDialog(term.id, t('cloud.terminalTitle'));
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };
  const send = async () => {
    setBusy(true);
    setError('');
    setSent('');
    try {
      const r = await api<{ url: string }>('/cloud/send', { method: 'POST', json: { target: target().trim(), text: text() } });
      setSent(r.url || WEB);
      setText('');
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal label={t('cloud.title')} class="dialog" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon claude">
          <Icon name="globe" size={18} />
        </span>
        <div class="grow">
          <h2>{t('cloud.title')}</h2>
          <p class="muted">{t('cloud.sub')}</p>
        </div>
        <button type="button" class="btn ghost" onClick={() => openExternal(WEB)}>
          {t('cloud.openWeb')}
        </button>
      </header>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>

      <section class="cloud-section">
        <h3>{t('cloud.teleportTitle')}</h3>
        <p class="field-hint">{t('cloud.teleportHint')}</p>
        <label class="field">
          <span>{t('cloud.folder')}</span>
          <select value={folder()} onChange={(e) => setDir(e.currentTarget.value)}>
            <Show when={dir() && !(projects() ?? []).some((p) => p.path === dir())}>
              <option value={dir()}>{dir()}</option>
            </Show>
            <For each={projects() ?? []}>{(p) => <option value={p.path}>{p.name + ' — ' + p.path}</option>}</For>
          </select>
        </label>
        <label class="field">
          <span>{t('cloud.link')}</span>
          <input value={link()} onInput={(e) => setLink(e.currentTarget.value)} placeholder="https://claude.ai/code/session_…" spellcheck={false} autocomplete="off" />
          <small class="field-hint">{t('cloud.linkHint')}</small>
        </label>
        <div class="dialog-foot">
          <button type="button" class="btn primary" disabled={busy() || !folder()} onClick={() => void teleport()}>
            <Icon name="download" size={15} />
            {t('cloud.teleport')}
          </button>
        </div>
      </section>

      <section class="cloud-section">
        <h3>{t('cloud.sendTitle')}</h3>
        <p class="field-hint">{t('cloud.sendHint')}</p>
        <label class="field">
          <span>{t('cloud.target')}</span>
          <input value={target()} onInput={(e) => setTarget(e.currentTarget.value)} placeholder="https://claude.ai/code/session_…" spellcheck={false} autocomplete="off" />
        </label>
        <label class="field">
          <span>{t('cloud.message')}</span>
          <textarea rows={3} value={text()} onInput={(e) => setText(e.currentTarget.value)} />
        </label>
        <div class="dialog-foot">
          <Show when={sent()}>
            {(url) => (
              <span class="grow" role="status">
                {t('cloud.sent')}{' '}
                <button type="button" class="btn ghost sm" onClick={() => openExternal(url())}>
                  {t('cloud.openWeb')}
                </button>
              </span>
            )}
          </Show>
          <button type="button" class="btn primary" disabled={busy() || !target().trim() || !text().trim()} onClick={() => void send()}>
            <Icon name="send" size={15} />
            {t('cloud.send')}
          </button>
        </div>
      </section>
    </Modal>
  );
}
