import { createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import { SpeakButton } from '@/ComposerExtras';
import { ExtrasIcon } from '@/ExtrasIcons';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { renderMarkdown } from '@/markdown';
import { providerLabel, type Provider } from '@/types';

type Exchange = { id: number; question: string; answer: string; error: string; running: boolean };

let nextId = 0;

/** Reads the side question's answer, one JSON line at a time. */
async function ask(body: { provider: Provider; sessionId: string; question: string }, signal: AbortSignal, onText: (s: string) => void): Promise<void> {
  const res = await fetch('/api/extras/side', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok || !res.body) {
    const err = res.headers.get('Content-Type')?.includes('json') ? await res.json() : null;
    throw new Error(err?.error ?? res.statusText);
  }
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf = '';
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += value;
    let nl: number;
    while ((nl = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (!line) continue;
      const e = JSON.parse(line) as { type: string; text?: string; error?: string };
      if (e.type === 'text' && e.text) onText(e.text);
      else if (e.type === 'error') throw new Error(e.error ?? t('common.error'));
    }
  }
}

/**
 * The side panel of side questions: ask something about the session without
 * interrupting it or adding to it. The provider's CLI answers once, read-only,
 * in the session's folder, from a summary of its last messages.
 */
export function SideQuestionPanel(props: { provider: Provider; sessionId?: string; initial?: string; onClose: () => void }) {
  const [list, setList] = createSignal<Exchange[]>([]);
  const [question, setQuestion] = createSignal('');
  let controller: AbortController | undefined;
  let body!: HTMLDivElement;
  onCleanup(() => controller?.abort());

  const patch = (id: number, p: Partial<Exchange>) => setList((l) => l.map((x) => (x.id === id ? { ...x, ...p } : x)));
  const running = () => list().some((x) => x.running);
  const scrollDown = () => queueMicrotask(() => (body.scrollTop = body.scrollHeight));

  const submit = async () => {
    const q = question().trim();
    if (!q || running() || !props.sessionId) return;
    const id = ++nextId;
    setList((l) => [...l, { id, question: q, answer: '', error: '', running: true }]);
    setQuestion('');
    scrollDown();
    controller = new AbortController();
    let answer = '';
    try {
      await ask({ provider: props.provider, sessionId: props.sessionId, question: q }, controller.signal, (s) => {
        answer += s;
        patch(id, { answer });
        scrollDown();
      });
      patch(id, { running: false });
    } catch (e) {
      patch(id, { running: false, error: controller?.signal.aborted ? '' : errorText(e) });
    }
  };

  // "/btw question" in the composer: asked as soon as the panel opens.
  onMount(() => {
    if (props.initial?.trim()) {
      setQuestion(props.initial);
      void submit();
    }
  });

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    e.preventDefault();
    if (running()) controller?.abort();
    else props.onClose();
  };

  return (
    <aside class="side-panel xside" aria-label={t('extras.side.title')} onKeyDown={onKeyDown}>
      <header class="side-panel-head">
        <h2>
          <ExtrasIcon name="ask" size={16} /> {t('extras.side.title')}
        </h2>
        <Show when={list().length && !running()}>
          <button type="button" class="btn ghost sm" onClick={() => setList([])}>
            {t('extras.side.clear')}
          </button>
        </Show>
        <button type="button" class="icon-btn" onClick={() => props.onClose()} aria-label={t('extras.side.close')} title={t('common.closeEsc')}>
          <Icon name="close" size={16} />
        </button>
      </header>
      <div class="side-panel-body xside-body" ref={body} aria-live="polite">
        <p class="field-hint">{props.sessionId ? t('extras.side.hint', { agent: providerLabel[props.provider] }) : t('extras.side.needSession')}</p>
        <For each={list()}>
          {(x) => (
            <div class="xside-item">
              <div class="xside-q">
                <span class="xside-who">{t('extras.side.you')}</span>
                <p>{x.question}</p>
              </div>
              <div class="xside-a">
                <Show when={x.answer} fallback={<Show when={x.running}>{<p class="muted"><span class="spinner" aria-hidden="true" /> {t('extras.side.thinking')}</p>}</Show>}>
                  {/* sanitized by DOMPurify in renderMarkdown */}
                  <div class="markdown" innerHTML={renderMarkdown(x.answer)} />
                </Show>
                <Show when={x.error}>
                  <p class="field-hint field-error" role="alert">
                    {x.error}
                  </p>
                </Show>
                <Show when={!x.running && x.answer}>
                  <SpeakButton id={'side-' + x.id} text={x.answer} />
                </Show>
              </div>
            </div>
          )}
        </For>
      </div>
      <form
        class="xside-form"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <textarea
          class="input"
          rows={3}
          value={question()}
          disabled={!props.sessionId}
          placeholder={t('extras.side.placeholder')}
          aria-label={t('extras.side.placeholder')}
          onInput={(e) => setQuestion(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
              e.preventDefault();
              void submit();
            }
          }}
        />
        <Show
          when={running()}
          fallback={
            <button type="submit" class="btn primary sm" disabled={!question().trim() || !props.sessionId}>
              <Icon name="send" size={14} /> {t('extras.side.ask')}
            </button>
          }
        >
          <button type="button" class="btn stop sm" onClick={() => controller?.abort()}>
            <Icon name="stop" size={14} /> {t('extras.side.stop')}
          </button>
        </Show>
      </form>
    </aside>
  );
}
