import { createSignal, For, Show } from 'solid-js';

import { api } from '@/api';
import type { ScreenPrompt } from '@/events';
import { t } from '@/i18n';
import { Icon } from '@/icons';

/** The window on this computer can open links in the system browser; elsewhere a link opens where it is. */
const local = ['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname);

/** Words that are the screen's own key hints, not something to read. */
const hint = /^(press |↑\/↓|esc to|enter to)/i;
/** A one-time code, as sign-in screens show it. */
const code = /^[A-Z0-9]{3,6}(-[A-Z0-9]{3,6})+$/;

/**
 * A question a CLI shows in its terminal before it starts (theme, sign-in
 * method, a link and a code, a key to paste), asked in the chat instead. The
 * answers are typed in that terminal for the user.
 */
export function ScreenQuestion(props: {
  id: string;
  agent: string;
  prompt: ScreenPrompt;
  onDone: (closed: boolean) => void;
  onError: (message: string) => void;
  onOpenTerminal: () => void;
}) {
  const [busy, setBusy] = createSignal(false);
  const [text, setText] = createSignal('');
  const [copied, setCopied] = createSignal('');

  const send = async (body: Record<string, unknown>, closes = false) => {
    setBusy(true);
    try {
      await api<{ ok: boolean }>(`/chat/questions/${props.id}`, { method: 'POST', json: body });
      props.onDone(closes);
    } catch {
      props.onError(t('chat.trustFailed'));
    } finally {
      setBusy(false);
    }
  };

  const open = (url: string, e: MouseEvent) => {
    if (!local) return;
    e.preventDefault();
    void api(`/open`, { method: 'POST', json: { url } }).catch(() => window.open(url, '_blank', 'noopener'));
  };

  const copy = async (value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(value);
      setTimeout(() => setCopied(''), 1500);
    } catch {
      /* the clipboard is not available: the value stays selectable */
    }
  };

  const lines = () => props.prompt.lines.filter((l) => !hint.test(l) && !props.prompt.links.includes(l));

  return (
    <div class="screen-q" role="dialog" aria-label={props.prompt.title}>
      <div class="screen-q-head">
        <Icon name="terminal" size={18} />
        <div class="banner-text">
          <span class="screen-q-agent">{t('chat.screenAsks', { agent: props.agent })}</span>
          <strong>{props.prompt.title}</strong>
        </div>
      </div>
      <Show when={lines().length}>
        <div class="screen-q-lines">
          <For each={lines()}>
            {(l) => (
              <Show when={code.test(l)} fallback={<p>{l}</p>}>
                <div class="screen-q-code">
                  <code>{l}</code>
                  <button class="btn" onClick={() => void copy(l)}>
                    
                    {copied() === l ? t('chat.copied') : t('chat.copy')}
                  </button>
                </div>
              </Show>
            )}
          </For>
        </div>
      </Show>
      <Show when={props.prompt.links.length}>
        <div class="screen-q-links">
          <For each={props.prompt.links}>
            {(url) => (
              <div class="screen-q-link">
                <a class="btn primary" href={url} target="_blank" rel="noopener noreferrer" onClick={(e) => open(url, e)}>
                  <Icon name="link" size={14} />
                  {t('chat.openLink')}
                </a>
                <span class="screen-q-url" title={url}>
                  {url}
                </span>
                <button class="btn ghost" onClick={() => void copy(url)}>
                  {copied() === url ? t('chat.copied') : t('chat.copy')}
                </button>
              </div>
            )}
          </For>
        </div>
      </Show>
      <Show when={props.prompt.options.length}>
        <div class="screen-q-options" role="listbox">
          <For each={props.prompt.options}>
            {(o, i) => (
              <button class="screen-q-option" classList={{ current: i() === props.prompt.selected }} disabled={busy()} onClick={() => void send({ choice: i() })}>
                <span class="screen-q-label">{o.label}</span>
                <Show when={o.description}>
                  <span class="screen-q-desc">{o.description}</span>
                </Show>
              </button>
            )}
          </For>
        </div>
      </Show>
      <Show when={props.prompt.input}>
        <form
          class="screen-q-input"
          onSubmit={(e) => {
            e.preventDefault();
            if (text().trim()) void send({ text: text().trim() }).then(() => setText(''));
          }}
        >
          <input type="password" autocomplete="off" spellcheck={false} placeholder={t('chat.pasteHere')} value={text()} onInput={(e) => setText(e.currentTarget.value)} />
          <button class="btn primary" disabled={busy() || !text().trim()}>
            {t('chat.sendAnswer')}
          </button>
        </form>
      </Show>
      <div class="screen-q-foot">
        {/* An approval has its own "no" among the options; going back would refuse it too. */}
        <Show when={!props.prompt.approval}>
          <button class="btn ghost" disabled={busy()} onClick={() => void send({ cancel: true })}>
            {t('chat.back')}
          </button>
          <button class="btn ghost" disabled={busy()} onClick={() => void send({ choice: 'no' }, true)}>
            {t('chat.closeSession')}
          </button>
        </Show>
        <span class="grow" />
        <button class="btn ghost" onClick={() => props.onOpenTerminal()}>
          {t('chat.openTerminal')}
        </button>
      </div>
    </div>
  );
}
