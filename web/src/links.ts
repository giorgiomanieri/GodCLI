import { createEffect, createMemo, createSignal, on } from 'solid-js';

import { api } from '@/api';
import { useEvent, useReconnect } from '@/events';
import type { Session, SessionLink, SessionLinks } from '@/types';

const EMPTY: SessionLinks = { previous: [], next: [] };

/** The conversations a session continues from and continues in (/clear, agent switch). */
export function useLinks(session: () => Session) {
  const [links, setLinks] = createSignal<SessionLinks>(EMPTY);
  // What a session_started event said, in case the server's list is not written yet.
  const [hint, setHint] = createSignal<{ forId: string; link: SessionLink }>();

  const load = async (id: string) => {
    if (!id) return setLinks(EMPTY);
    try {
      const got = await api<SessionLinks>('/sessions/' + session().provider + '/' + encodeURIComponent(id) + '/links');
      if (session().id === id) setLinks({ previous: got?.previous ?? [], next: got?.next ?? [] });
    } catch {
      // no links (or an older server): nothing to show
      if (session().id === id) setLinks(EMPTY);
    }
  };

  createEffect(
    on(
      createMemo(() => session().id),
      (id) => {
        setLinks(EMPTY);
        void load(id);
      },
    ),
  );
  useEvent('session_started', (e) => {
    const id = session().id;
    if (!id || !e.previousSessionId) return;
    const reason = e.reason === 'switch' ? 'switch' : 'clear';
    if (e.previousSessionId === id || e.sessionId === id) void load(id);
    // The tab moves to the new id right after this event.
    if (e.provider === session().provider && (e.previousSessionId === id || e.sessionId === id))
      setHint({ forId: e.sessionId, link: { provider: e.provider, sessionId: e.previousSessionId, reason, at: new Date().toISOString() } });
  });
  useReconnect(() => void load(session().id));

  /** The links, with the event's hint while the server's list lacks it. */
  return (): SessionLinks => {
    const l = links();
    const h = hint();
    if (!h || h.forId !== session().id || l.previous.some((p) => p.sessionId === h.link.sessionId)) return l;
    return { previous: [...l.previous, h.link], next: l.next };
  };
}

/** A file named in the chat: its path relative to the session's folder, and where in it. */
export type ChatPath = { path: string; line?: number; col?: number };

// A bare name ("app.ts") counts as a file only with one of these; with a folder ("src/x") any name does.
const KNOWN_EXT = new Set(
  ('ts tsx js jsx mjs cjs json jsonc md mdx txt css scss less html htm vue svelte go rs py rb java kt kts c h cpp hpp cc cs ' +
    'swift php sql yaml yml toml ini cfg env xml svg png jpg jpeg gif webp ico sh bash ps1 psm1 bat cmd lock mod sum gradle ' +
    'dockerfile makefile csv log proto graphql lua dart ex exs erl scala r pl').split(' '),
);

const PATH_RE = /^(?:[A-Za-z]:[\\/]|\.{1,2}[\\/]|[\\/])?(?:[\w.@()+~ -]+[\\/])*[\w.@()+~-]+(?::(\d+)(?::(\d+))?|#L(\d+))?$/;

/**
 * Reads a file path out of a bit of chat text ("src/app.ts:12", "C:\\proj\\a.go",
 * "README.md"); undefined when it does not look like one or lies outside cwd.
 */
export function parseChatPath(raw: string, cwd: string): ChatPath | undefined {
  const text = raw.trim().replace(/^['"`]|['"`]$/g, '');
  if (!text || text.length > 400 || /^[a-z][\w+.-]*:\/\//i.test(text) || text.startsWith('//')) return undefined;
  const m = PATH_RE.exec(text);
  if (!m) return undefined;
  let path = text.replace(/(?::\d+(?::\d+)?|#L\d+)$/, '');
  const name = path.split(/[\\/]/).pop() ?? '';
  // "v1.2", "e.g." and plain words are not files: a dot with letters after it, or a folder.
  const ext = /\.([A-Za-z0-9]{1,10})$/.exec(name)?.[1]?.toLowerCase();
  if (!/[\\/]/.test(path) && (!ext || !KNOWN_EXT.has(ext))) return undefined;
  if (/^\d+(\.\d+)+$/.test(name)) return undefined;
  const norm = (p: string) => p.replace(/\\/g, '/').replace(/\/+$/, '');
  path = norm(path);
  const base = norm(cwd);
  if (/^([A-Za-z]:\/|\/)/.test(path)) {
    if (!base || !path.toLowerCase().startsWith(base.toLowerCase() + '/')) return undefined;
    path = path.slice(base.length + 1);
  }
  path = path.replace(/^\.\//, '');
  if (!path || path.split('/').includes('..')) return undefined;
  const line = Number(m[1] ?? m[3]) || undefined;
  const col = Number(m[2]) || undefined;
  return { path, line, col };
}

/** The element of a chat message that may name a file: inline code, or a link to a relative path. */
function pathElement(target: EventTarget | null): HTMLElement | undefined {
  if (!(target instanceof Element)) return undefined;
  const el = target.closest<HTMLElement>('.markdown code, .markdown a[href]');
  if (!el || el.closest('pre')) return undefined;
  return el;
}

function pathText(el: HTMLElement): string {
  if (el.tagName === 'A') {
    const href = el.getAttribute('href') ?? '';
    if (/^(#|[a-z][\w+.-]*:)/i.test(href)) return '';
    try {
      return decodeURIComponent(href);
    } catch {
      return href;
    }
  }
  return el.textContent ?? '';
}

/**
 * Makes file paths in the chat clickable: a click on inline code or a relative
 * link that names a file of the session's folder opens it in the Files view.
 * Returns the handlers for the conversation's container.
 */
export function chatPathHandlers(cwd: () => string, open: (p: ChatPath) => void) {
  return {
    onMouseOver: (e: MouseEvent) => {
      const el = pathElement(e.target);
      if (!el || el.dataset.wsPath) return;
      const p = parseChatPath(pathText(el), cwd());
      el.dataset.wsPath = p ? '1' : '0';
      if (p) el.classList.add('ws-path');
    },
    onClick: (e: MouseEvent) => {
      if (e.defaultPrevented || e.button !== 0) return;
      const el = pathElement(e.target);
      if (!el || window.getSelection()?.toString()) return;
      const p = parseChatPath(pathText(el), cwd());
      if (!p) return;
      e.preventDefault();
      open(p);
    },
  };
}
