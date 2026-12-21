import { createEffect } from 'solid-js';

import { api } from '@/api';
import { fullPath, onThisComputer, statPath } from '@/fsStat';
import { t } from '@/i18n';
import { parseChatPath } from '@/links';
import { renderMarkdown } from '@/markdown';
import { copyText } from '@/messageEdit';

const COPY_SVG =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="8.5" y="8.5" width="11" height="11" rx="2"/><path d="M15.5 8.5V6A1.5 1.5 0 0 0 14 4.5H6A1.5 1.5 0 0 0 4.5 6v8A1.5 1.5 0 0 0 6 15.5h2.5"/></svg>';
const CHECK_SVG =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 12.5 4.5 4.5L19 7.5"/></svg>';

/** The language a fenced block names ("```ts" gives class "language-ts"). */
const langOf = (code: Element) => /(?:^|\s)language-([\w+#.-]+)/.exec(code.className)?.[1] ?? '';

/**
 * Gives each code block of rendered Markdown a bar with its language and a
 * copy button, and colours it when its language is known. The bar is built
 * here, outside the sanitized HTML (which may hold no buttons); the click is
 * handled once, on the message (onCodeClick).
 */
function enhance(root: HTMLElement) {
  for (const pre of Array.from(root.querySelectorAll('pre'))) {
    if (pre.parentElement?.classList.contains('code-wrap')) continue;
    const code = pre.querySelector('code');
    const wrap = document.createElement('div');
    wrap.className = 'code-wrap';
    const bar = document.createElement('div');
    bar.className = 'code-bar';
    const lang = document.createElement('span');
    lang.className = 'code-lang';
    lang.textContent = code ? langOf(code) : '';
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'code-copy';
    btn.title = t('msg.copyCode');
    btn.setAttribute('aria-label', t('msg.copyCode'));
    btn.innerHTML = COPY_SVG;
    bar.append(lang, btn);
    pre.replaceWith(wrap);
    wrap.append(bar, pre);
    if (code && lang.textContent) void highlight(code, lang.textContent);
  }
}

/** Colours a code block with CodeMirror's parsers, loaded the first time a block needs them. */
async function highlight(code: HTMLElement, lang: string) {
  const text = code.textContent ?? '';
  if (!text || text.length > 30000) return;
  try {
    const { highlightInto } = await import('@/codeHighlight');
    if (code.isConnected && code.textContent === text) await highlightInto(code, text, lang);
  } catch {
    // stays plain
  }
}

/** A click on a code block's copy button: its code on the clipboard, a check for a moment. */
function onCodeClick(e: MouseEvent) {
  const btn = e.target instanceof Element ? e.target.closest<HTMLButtonElement>('.code-copy') : null;
  if (!btn) return;
  e.preventDefault();
  const code = btn.closest('.code-wrap')?.querySelector('pre')?.textContent ?? '';
  void copyText(code.replace(/\n$/, '')).then((ok) => {
    if (!ok) return;
    btn.innerHTML = CHECK_SVG;
    btn.classList.add('done');
    setTimeout(() => {
      btn.innerHTML = COPY_SVG;
      btn.classList.remove('done');
    }, 1500);
  });
}

/**
 * Marks the paths of a message that name a file of the folder as links from
 * the start (CodeCLI's FilePathCode): underlined, reachable with Tab, opened by
 * Enter as by a click. The click itself is links.ts chatPathHandlers', which
 * opens the file in the Files view; paths outside the folder stay plain code.
 */
function markPaths(root: HTMLElement, cwd: string) {
  for (const el of Array.from(root.querySelectorAll<HTMLElement>('code, a[href]'))) {
    if (el.closest('pre')) continue;
    const href = el.tagName === 'A' ? (el.getAttribute('href') ?? '') : '';
    if (el.tagName === 'A' && /^(#|[a-z][\w+.-]*:)/i.test(href)) continue;
    let text = el.textContent ?? '';
    if (href) {
      try {
        text = decodeURIComponent(href);
      } catch {
        text = href;
      }
    }
    const p = parseChatPath(text, cwd);
    el.dataset.wsPath = p ? '1' : '0';
    if (!p) continue;
    el.classList.add('ws-path');
    el.title = t('cv.path.open');
    if (el.tagName === 'CODE') {
      el.setAttribute('role', 'link');
      el.tabIndex = 0;
    }
  }
}

const FOLDER_SVG =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.5 7a1.5 1.5 0 0 1 1.5-1.5h4l2 2h8a1.5 1.5 0 0 1 1.5 1.5v8.5A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5z"/></svg>';

// A bit of inline code that may be a folder: a full path, or one with a separator.
const FOLDERISH = /^(?:[A-Za-z]:[\\/]|\\\\|\.{0,2}[\\/]?)?[^\n<>:"|?*]*[\\/][^\n<>:"|?*]*$|^[A-Za-z]:[\\/][^\n<>:"|?*]*$|^[A-Za-z]:$/;

/**
 * The folders a message names (inline code that is an existing folder) become a card with the
 * folder's name: the full path is in its tooltip, a click opens it (on this computer, in the file
 * manager). The check is asked of the server for all of a message's paths at once.
 */
function markFolders(root: HTMLElement, cwd: string) {
  for (const el of Array.from(root.querySelectorAll<HTMLElement>('code'))) {
    if (el.closest('pre') || el.closest('a')) continue;
    const text = (el.textContent ?? '').trim();
    if (!text || text.length > 400 || !FOLDERISH.test(text) || /^[a-z][\w+.-]*:\/\//i.test(text)) continue;
    const abs = fullPath(text, cwd);
    if (!abs) continue;
    void statPath(abs).then((e) => {
      if (e?.kind !== 'dir' || !el.isConnected || (el.textContent ?? '').trim() !== text) return;
      const name = abs.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || abs;
      el.classList.remove('ws-path');
      el.classList.add('ws-folder');
      el.dataset.wsPath = '0';
      el.dataset.folder = abs;
      el.title = abs + (onThisComputer() ? '\n' + t('out.folderHint') : '');
      el.setAttribute('role', onThisComputer() ? 'link' : 'note');
      el.tabIndex = onThisComputer() ? 0 : -1;
      el.innerHTML = FOLDER_SVG;
      const label = document.createElement('span');
      label.textContent = name;
      el.append(label);
    });
  }
}

/** A click on a folder card: the folder in the file manager (only from the window on this computer). */
function onFolderClick(e: MouseEvent) {
  const el = e.target instanceof Element ? e.target.closest<HTMLElement>('.ws-folder') : null;
  if (!el?.dataset.folder) return false;
  e.preventDefault();
  if (onThisComputer()) void api('/open-file', { method: 'POST', json: { path: el.dataset.folder } }).catch(() => undefined);
  return true;
}

/** Enter (or Space) on a path marked by markPaths opens it, as a click does. */
function onPathKey(e: KeyboardEvent) {
  if (e.key !== 'Enter' && e.key !== ' ') return;
  const el = e.target instanceof HTMLElement && e.target.matches('code.ws-path, code.ws-folder') ? e.target : null;
  if (!el) return;
  e.preventDefault();
  el.click();
}

/** Markdown of a message, with code blocks that copy and colour themselves and, given the folder, file paths that open. */
export function MessageMarkdown(props: { text: string; class: string; cwd?: string }) {
  let el!: HTMLDivElement;
  createEffect(() => {
    // sanitized by DOMPurify in renderMarkdown
    el.innerHTML = renderMarkdown(props.text);
    enhance(el);
    if (props.cwd) {
      markPaths(el, props.cwd);
      markFolders(el, props.cwd);
    }
  });
  return <div class={props.class} ref={el} onClick={(e) => onFolderClick(e) || onCodeClick(e)} onKeyDown={onPathKey} />;
}
