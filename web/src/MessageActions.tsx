import { createSignal, onCleanup, Show, type JSX } from 'solid-js';
import { Portal } from 'solid-js/web';

import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { ChatViewTime } from '@/ChatViewRow';
import { anchorOf, beginEdit, cancelEdit, copyText, editFor, fillComposer, forkFrom, markdownToText } from '@/messageEdit';
import { usePopover } from '@/popover';
import { narrow } from '@/store';
import type { Message } from '@/types';

const COPIED_MS = 2000;

/** Copies text and shows a check for a moment. */
function useCopy() {
  const [copied, setCopied] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));
  const copy = async (text: string) => {
    if (!(await copyText(text))) return;
    setCopied(true);
    clearTimeout(timer);
    timer = setTimeout(() => setCopied(false), COPIED_MS);
  };
  return { copied, copy };
}

/** Where a message is: the session it can be edited or forked in. */
export type MessagePlace = { sessionId?: string; cwd: string };

/** The message can be replaced or branched from: a user turn of a saved Claude or Codex session. */
const canBranch = (m: Message, place: MessagePlace) => !!place.sessionId && (m.provider === 'claude' || m.provider === 'codex') && !!anchorOf(m);

/** How an assistant message is copied by default: as written (Markdown) or as read (text). */
const [copyFormat, setCopyFormat] = createSignal<'markdown' | 'text'>('markdown');

/**
 * The actions under a message, as CodeCLI's MessageComponent has them: on a
 * user message edit and resend, fork from here and copy (as text); on an
 * answer copy as Markdown or as text, next to what the caller adds (reading
 * aloud, the usage). On a desktop they show when the pointer is on the message;
 * on a phone copying is one tap and the rest is in a sheet, which a long press
 * on the message also opens (see useLongPress).
 */
export function MessageActions(props: { message: Message; place: MessagePlace; sheet: () => boolean; setSheet: (open: boolean) => void; children?: JSX.Element }) {
  const m = () => props.message;
  const user = () => m().role === 'user';
  const md = () => m().content ?? '';
  const { copied, copy } = useCopy();
  const pop = usePopover();
  const [error, setError] = createSignal('');
  const [forking, setForking] = createSignal(false);
  let row!: HTMLDivElement;

  const copyDefault = () => void copy(user() || copyFormat() === 'text' ? markdownToText(md()) : md());
  const copyAs = (format: 'markdown' | 'text') => {
    setCopyFormat(format);
    void copy(format === 'text' ? markdownToText(md()) : md());
  };
  const edit = () => props.place.sessionId && beginEdit(m(), props.place.sessionId, row);
  const fork = async () => {
    const anchor = anchorOf(m());
    if (!props.place.sessionId || !anchor || forking()) return;
    setError('');
    setForking(true);
    try {
      await forkFrom(m().provider, props.place.sessionId, props.place.cwd, anchor);
    } catch (e) {
      setError(t('msg.forkFailed', { error: errorText(e) }));
    } finally {
      setForking(false);
    }
  };
  /** From the sheet: after it has closed and given the focus back (the composer needs it for an edit). */
  const fromSheet = (action: () => void) => () => {
    props.setSheet(false);
    setTimeout(action, 0);
  };
  const copyLabel = () => (copied() ? t('msg.copied') : t('msg.copy'));

  return (
    <div class="msg-actions" classList={{ user: user(), phone: narrow() }} ref={row}>
      <Show
        when={!narrow()}
        fallback={
          <>
            <button type="button" class="icon-btn msg-act" onClick={copyDefault} aria-label={copyLabel()} title={copyLabel()}>
              <Icon name={copied() ? 'check' : 'copy'} size={16} />
            </button>
            <Show when={!user() || canBranch(m(), props.place)}>
              <button type="button" class="icon-btn msg-act" aria-haspopup="dialog" aria-expanded={props.sheet()} aria-label={t('msg.more')} onClick={() => props.setSheet(true)}>
                <Icon name="more" size={16} />
              </button>
            </Show>
          </>
        }
      >
        <Show when={user() && canBranch(m(), props.place)}>
          <button type="button" class="icon-btn sm msg-act" onClick={edit} aria-label={t('msg.edit')} title={t('msg.edit')}>
            <Icon name="edit" size={14} />
          </button>
          <button type="button" class="icon-btn sm msg-act" disabled={forking()} onClick={() => void fork()} aria-label={t('msg.fork')} title={t('msg.fork')}>
            <Icon name="branch" size={14} />
          </button>
        </Show>
        <div class="msg-copy menu-anchor" ref={pop.root}>
          <button type="button" class="icon-btn sm msg-act" onClick={copyDefault} aria-label={copyLabel()} title={copyLabel()}>
            <Icon name={copied() ? 'check' : 'copy'} size={14} />
          </button>
          <Show when={!user()}>
            <button type="button" class="msg-act msg-format" ref={pop.trigger} aria-haspopup="menu" aria-expanded={pop.open()} onClick={pop.toggle} title={t('msg.copy')}>
              {copyFormat() === 'markdown' ? 'MD' : 'TXT'}
              <Icon name="chevron" size={11} />
            </button>
            <Show when={pop.open()}>
              <div class="menu msg-format-menu" role="menu" onKeyDown={pop.onKeyDown}>
                <button type="button" role="menuitemradio" aria-checked={copyFormat() === 'markdown'} data-item class="menu-item" onClick={() => (pop.close(), copyAs('markdown'))}>
                  <Icon name="check" size={14} class="menu-check" />
                  <span class="grow">{t('msg.copyMarkdown')}</span>
                </button>
                <button type="button" role="menuitemradio" aria-checked={copyFormat() === 'text'} data-item class="menu-item" onClick={() => (pop.close(), copyAs('text'))}>
                  <Icon name="check" size={14} class="menu-check" />
                  <span class="grow">{t('msg.copyText')}</span>
                </button>
              </div>
            </Show>
          </Show>
        </div>
      </Show>
      {props.children}
      {/* When it was written, on hover (a phone has no hover: its sheet is enough). */}
      <Show when={!narrow()}>
        <ChatViewTime timestamp={m().timestamp} />
      </Show>
      <Show when={error()}>
        <span class="msg-act-error" role="alert">
          {error()}
        </span>
      </Show>

      <Show when={props.sheet()}>
        <Portal>
          <div class="msg-sheet-back" onClick={() => props.setSheet(false)}>
            <div
              class="msg-sheet"
              role="dialog"
              aria-label={t('msg.more')}
              onClick={(e) => e.stopPropagation()}
              onKeyDown={(e) => e.key === 'Escape' && props.setSheet(false)}
              ref={(el) => queueMicrotask(() => el.querySelector<HTMLElement>('button')?.focus())}
            >
              <Show when={!user()}>
                <button type="button" class="msg-sheet-item" onClick={fromSheet(() => copyAs('markdown'))}>
                  <Icon name="copy" size={18} /> {t('msg.copyMarkdown')}
                </button>
                <button type="button" class="msg-sheet-item" onClick={fromSheet(() => copyAs('text'))}>
                  <Icon name="file" size={18} /> {t('msg.copyText')}
                </button>
              </Show>
              <Show when={user()}>
                <button type="button" class="msg-sheet-item" onClick={fromSheet(() => void copy(markdownToText(md())))}>
                  <Icon name="copy" size={18} /> {t('msg.copy')}
                </button>
              </Show>
              <Show when={user() && canBranch(m(), props.place)}>
                <button type="button" class="msg-sheet-item" onClick={fromSheet(edit)}>
                  <Icon name="edit" size={18} /> {t('msg.edit')}
                </button>
                <button type="button" class="msg-sheet-item" onClick={fromSheet(() => void fork())}>
                  <Icon name="branch" size={18} /> {t('msg.fork')}
                </button>
              </Show>
            </div>
          </div>
        </Portal>
      </Show>
    </div>
  );
}

/** A long press (touch or pen) on a message opens its sheet; a move or a short tap does not. */
export function useLongPress(open: () => void) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let start: { x: number; y: number } | undefined;
  const stop = () => {
    clearTimeout(timer);
    start = undefined;
  };
  onCleanup(stop);
  return {
    onPointerDown: (e: PointerEvent) => {
      if (e.pointerType === 'mouse' || !narrow()) return;
      start = { x: e.clientX, y: e.clientY };
      timer = setTimeout(() => {
        start = undefined;
        open();
      }, 500);
    },
    onPointerMove: (e: PointerEvent) => {
      if (start && Math.hypot(e.clientX - start.x, e.clientY - start.y) > 10) stop();
    },
    onPointerUp: stop,
    onPointerCancel: stop,
  };
}

/** Over the message being edited: what the next send does, and a way back. */
export function EditingNote(props: { message: Message; sessionId?: string }) {
  const editing = () => {
    const e = props.sessionId ? editFor(props.message.provider, props.sessionId) : undefined;
    return e?.messageId === props.message.id;
  };
  let el!: HTMLDivElement;
  return (
    <Show when={editing()}>
      <div class="msg-editing" ref={el} role="status">
        <Icon name="edit" size={14} />
        <span class="grow">{t('msg.editing')}</span>
        <button
          type="button"
          class="btn ghost sm"
          onClick={() => {
            fillComposer(el, '');
            if (props.sessionId) cancelEdit(props.message.provider, props.sessionId);
          }}
        >
          {t('msg.editCancel')}
        </button>
      </div>
    </Show>
  );
}
