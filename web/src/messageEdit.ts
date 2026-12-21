import { createSignal } from 'solid-js';

import { api } from '@/api';
import { refreshCatalog } from '@/catalog';
import { renderMarkdown } from '@/markdown';
import { selectSession } from '@/store';
import { moveSession } from '@/tabs';
import type { Message, Provider } from '@/types';

/** A message being edited: the next send of its session replaces it (POST /api/chat/edit). */
export type EditTarget = { provider: string; sessionId: string; anchorId: string; messageId: string };

const [editing, setEditing] = createSignal<Record<string, EditTarget>>({});
const keyOf = (provider: string, sessionId: string) => provider + ':' + sessionId;

/** The message of a session that its next send replaces, if one is being edited. */
export const editFor = (provider: string, sessionId: string): EditTarget | undefined => (sessionId ? editing()[keyOf(provider, sessionId)] : undefined);

export function cancelEdit(provider: string, sessionId: string) {
  const { [keyOf(provider, sessionId)]: _, ...rest } = editing();
  setEditing(rest);
}

/**
 * The address the server cuts a conversation at: a Claude user row's uuid, or
 * for Codex the message's own id (its rollout offset; the server finds the
 * turn). Undefined where the message cannot be edited or forked.
 */
export function anchorOf(m: Message): string | undefined {
  const a = (m as Message & { transcriptAnchorId?: string }).transcriptAnchorId;
  if (a) return a;
  if (m.provider === 'codex' && /^codex-\d+$/.test(m.id)) return m.id;
  return undefined;
}

/**
 * Puts text in the composer of the conversation an element belongs to, as if
 * typed: the composer saves it as its draft and sizes itself.
 */
export function fillComposer(from: HTMLElement, text: string) {
  const area = from.closest('.chat')?.querySelector<HTMLTextAreaElement>('textarea[data-composer]');
  if (!area) return;
  area.value = text;
  area.dispatchEvent(new Event('input', { bubbles: true }));
  area.focus();
  area.setSelectionRange(text.length, text.length);
}

/** Loads a sent message back into the composer; its next send replaces it and what followed. */
export function beginEdit(m: Message, sessionId: string, from: HTMLElement) {
  const anchorId = anchorOf(m);
  if (!anchorId || !sessionId) return;
  setEditing({ ...editing(), [keyOf(m.provider, sessionId)]: { provider: m.provider, sessionId, anchorId, messageId: m.id } });
  fillComposer(from, m.content ?? '');
}

/** What the edit route answers: where the conversation goes on. */
export type EditResult = { provider: Provider; sessionId: string; terminalId: string; previousSessionId: string };

/** The edit was sent: the tabs of the old session move to the one the conversation continues in. */
export function editSent(target: EditTarget, res: EditResult) {
  cancelEdit(target.provider, target.sessionId);
  if (res.sessionId && res.sessionId !== target.sessionId) moveSession(res.provider, target.sessionId, res.sessionId);
  refreshCatalog();
}

/** Branches the conversation into a new session that ends at the message (or a whole copy, with no anchor), and opens it. */
export async function forkFrom(provider: string, sessionId: string, cwd: string, anchorId?: string): Promise<void> {
  const res = await api<{ provider: Provider; sessionId: string }>('/chat/fork', { method: 'POST', json: { provider, sessionId, anchorId, cwd } });
  refreshCatalog();
  selectSession({ provider: res.provider, id: res.sessionId, title: '', cwd, model: '', firstTimestamp: '', lastActivity: new Date().toISOString() });
}

/** Text on the clipboard; on a page without the clipboard API (plain http on a phone) through a hidden text box. */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through to the old way
  }
  const area = document.createElement('textarea');
  area.value = text;
  area.setAttribute('readonly', '');
  area.style.position = 'fixed';
  area.style.opacity = '0';
  document.body.appendChild(area);
  area.select();
  let ok = false;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  area.remove();
  return ok;
}

const BLOCKS = new Set(['P', 'DIV', 'PRE', 'LI', 'UL', 'OL', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'BLOCKQUOTE', 'TABLE', 'TR', 'HR']);

/** Markdown as plain text: what the reader sees, with paragraphs and list items on their own lines. */
export function markdownToText(md: string): string {
  const root = document.createElement('div');
  root.innerHTML = renderMarkdown(md); // sanitized by DOMPurify, never attached to the page
  const out: string[] = [];
  const walk = (n: Node) => {
    if (n.nodeType === Node.TEXT_NODE) {
      out.push(n.textContent ?? '');
      return;
    }
    if (!(n instanceof HTMLElement)) return;
    if (n.tagName === 'BR') return void out.push('\n');
    if (n.tagName === 'LI') out.push(n.parentElement?.tagName === 'OL' ? Array.from(n.parentElement.children).indexOf(n) + 1 + '. ' : '- ');
    if (n.tagName === 'TD' || n.tagName === 'TH') {
      if (n.previousElementSibling) out.push('\t');
    }
    n.childNodes.forEach(walk);
    if (BLOCKS.has(n.tagName)) out.push('\n');
  };
  root.childNodes.forEach(walk);
  return out
    .join('')
    .replace(/[ \t]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
}
