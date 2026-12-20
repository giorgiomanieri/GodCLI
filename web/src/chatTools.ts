import { createSignal } from 'solid-js';

import { api } from '@/api';
import { stringify } from '@/format';
import { t } from '@/i18n';
import { renderMarkdown } from '@/markdown';
import { parseInput } from '@/tools';
import type { Message, Page, Provider, Session } from '@/types';
import { providerLabel } from '@/types';

/* ----- Requests from the header menu and the shortcuts to a tab's chat ----- */

export type ExportFormat = 'html' | 'md' | 'json';
export type ChatToolRequest = { tab: string; seq: number } & ({ kind: 'find' } | { kind: 'background' } | { kind: 'export'; format: ExportFormat });
type RequestBody = { kind: 'find' } | { kind: 'background' } | { kind: 'export'; format: ExportFormat };

const [request, setRequest] = createSignal<ChatToolRequest>();
let seq = 0;
/** The latest request; each tab's chat acts on those addressed to it. */
export const chatToolRequest = request;
export const requestChatTool = (tab: string, body: RequestBody) => setRequest({ tab, seq: ++seq, ...body } as ChatToolRequest);

/** Text quoted from a reply, for the composer whose input has this id. */
const [quote, setQuote] = createSignal<{ inputId: string; text: string; seq: number }>();
export const quoteRequest = quote;
export const quoteInto = (inputId: string, text: string) => setQuote({ inputId, text, seq: ++seq });

/* ----- Send to background (Claude Code's Ctrl+B) ----- */

/** The tools Claude Code can move to the background while they run. */
const BACKGROUND_TOOLS = /^(Bash|PowerShell|REPL|Agent|Task)$/;

/** A Claude session running in GodCLI is in a Bash command or an agent that can go on in the background. */
export const canBackground = (provider: Provider, running: boolean, state: string, tool: string | undefined) =>
  provider === 'claude' && running && state === 'working' && !!tool && BACKGROUND_TOOLS.test(tool);

/** Asks the server to press Ctrl+B in the session's CLI. */
export const sendToBackground = (provider: Provider, sessionId: string) =>
  api<{ ok: boolean }>('/chat/background', { method: 'POST', json: { provider, sessionId } });

export type BackgroundTask = { id: string; kind: 'shell' | 'agent'; label: string; full: string };

/** A command in a few words: the steps that only change folder go, the program keeps its name without the path. */
export function shortCommand(cmd: string): string {
  const steps = cmd.split(/\s*(?:&&|\|\||;|\n)\s*/).filter((x) => x.trim() && !/^\s*(cd|pushd|set|export)\s/.test(x));
  const words = (steps[0] ?? cmd).trim().match(/"[^"]*"|'[^']*'|\S+/g) ?? [];
  const [first, second] = words;
  if (!first) return cmd.trim();
  const prog = first.replace(/^["']|["']$/g, '').split(/[\\/]/).pop() || first;
  const next = second && !/^-/.test(second) && !/[\\/"']/.test(second) ? ' ' + second : '';
  return prog + next;
}

const launchedId = /(?:with ID|agentId|task[_ ]?id)\s*[:=]\s*([A-Za-z0-9_-]+)/i;

/**
 * The background commands and agents of a transcript that have not ended yet: those started
 * with run_in_background or moved there with Ctrl+B, minus those whose end the transcript
 * records (a <task-notification> naming them, or a call that stopped them).
 */
export function backgroundTasks(messages: Message[]): BackgroundTask[] {
  const open = new Map<string, BackgroundTask>();
  for (const m of messages) {
    const body = m.content ?? '';
    if (body.includes('<task-id>')) {
      for (const [, id] of body.matchAll(/<task-id>\s*([^<\s]+)\s*<\/task-id>/g)) open.delete(id);
    }
    if (m.kind !== 'tool_use' || !m.toolName) continue;
    const input = parseInput(m.toolInput);
    if (/^(KillShell|KillBash|TaskStop)$/.test(m.toolName)) {
      const id = input.shell_id ?? input.task_id ?? input.id;
      if (typeof id === 'string') open.delete(id);
      continue;
    }
    if (!BACKGROUND_TOOLS.test(m.toolName)) continue;
    const result = m.toolResult ? stringify(m.toolResult.content) : '';
    if (!(input.run_in_background === true || /background|async/i.test(result))) continue;
    const id = launchedId.exec(result)?.[1];
    if (!id) continue;
    const agent = m.toolName === 'Agent' || m.toolName === 'Task';
    const full = String(input.command ?? input.prompt ?? input.description ?? m.toolName).replace(/\s+/g, ' ').trim();
    const desc = typeof input.description === 'string' ? input.description.trim() : '';
    const label = desc || (typeof input.command === 'string' ? shortCommand(input.command) : full);
    open.set(id, { id, kind: agent ? 'agent' : 'shell', label: label.length > 48 ? label.slice(0, 47) + '…' : label, full });
  }
  return [...open.values()];
}

/* ----- Quote a reply ----- */

/** Selected text as a markdown blockquote, with a blank line for what is typed under it. */
export function quoteBlock(text: string): string {
  const lines = text.replace(/\r\n?/g, '\n').trim().split('\n');
  return lines.map((l) => (l.trim() ? '> ' + l.trimEnd() : '>')).join('\n') + '\n\n';
}

const squash = (s: string) => s.replace(/\s+/g, ' ').trim().toLowerCase();

/** Where a point falls in the text of an element: the character offset from its start. */
function offsetAt(el: HTMLElement, x: number, y: number): number | undefined {
  const doc = document as Document & { caretPositionFromPoint?: (x: number, y: number) => { offsetNode: Node; offset: number } | null };
  let node: Node | undefined;
  let offset = 0;
  const pos = doc.caretPositionFromPoint?.(x, y);
  if (pos) {
    node = pos.offsetNode;
    offset = pos.offset;
  } else {
    const r = document.caretRangeFromPoint?.(x, y);
    if (r) {
      node = r.startContainer;
      offset = r.startOffset;
    }
  }
  if (!node || !el.contains(node)) return undefined;
  const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  let total = 0;
  for (let n = walk.nextNode(); n; n = walk.nextNode()) {
    if (n === node) return total + offset;
    total += n.textContent?.length ?? 0;
  }
  return undefined;
}

/**
 * The quote a click in a sent message falls on: the run of "> " lines around the clicked
 * line, without the marks; undefined when the click is on a line that is not quoted.
 */
export function quoteAtPoint(el: HTMLElement, x: number, y: number): string | undefined {
  const text = el.textContent ?? '';
  const at = offsetAt(el, x, y);
  if (at === undefined || !text.includes('>')) return undefined;
  const lines = text.split('\n');
  let line = 0;
  for (let pos = 0; line < lines.length - 1 && pos + lines[line].length < at; line++) pos += lines[line].length + 1;
  const quoted = (i: number) => /^\s*>/.test(lines[i] ?? '');
  if (!quoted(line)) return undefined;
  let first = line;
  let last = line;
  while (first > 0 && quoted(first - 1)) first--;
  while (last < lines.length - 1 && quoted(last + 1)) last++;
  const body = lines
    .slice(first, last + 1)
    .map((l) => l.replace(/^\s*>\s?/, ''))
    .join('\n')
    .trim();
  return body || undefined;
}

/** The reply a quote was taken from: the last one before `before` whose text holds the quote's first line. */
export function findQuoteSource(root: HTMLElement, quoted: string, before: HTMLElement): HTMLElement | undefined {
  const head = squash(quoted.split('\n').find((l) => l.trim()) ?? '').slice(0, 120);
  if (!head) return undefined;
  const replies = [...root.querySelectorAll<HTMLElement>('.msg.assistant')].filter(
    (r) => r.compareDocumentPosition(before) & Node.DOCUMENT_POSITION_FOLLOWING,
  );
  return replies.reverse().find((r) => squash(r.textContent ?? '').includes(head));
}

/** Brings an element to the middle of the scroller and marks it for a moment. */
export function flash(scroller: HTMLElement, el: HTMLElement) {
  const top = el.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
  scroller.scrollTop += top - scroller.clientHeight / 3;
  el.classList.remove('chattools-flash');
  void el.offsetWidth;
  el.classList.add('chattools-flash');
  setTimeout(() => el.classList.remove('chattools-flash'), 1800);
}

/* ----- Find in chat ----- */

/** Every visible occurrence of `query` (case ignored) in the text under `root`, in reading order. */
export function findRanges(root: HTMLElement, query: string, max = 2000): Range[] {
  const needle = query.toLowerCase();
  if (!needle) return [];
  const out: Range[] = [];
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => (n.parentElement?.closest('.chattools-skip, script, style') ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT),
  });
  for (let n = walk.nextNode(); n && out.length < max; n = walk.nextNode()) {
    const hay = (n.textContent ?? '').toLowerCase();
    for (let i = hay.indexOf(needle); i >= 0 && out.length < max; i = hay.indexOf(needle, i + needle.length)) {
      const r = document.createRange();
      r.setStart(n, i);
      r.setEnd(n, i + needle.length);
      // Text inside a closed <details> or a hidden block has no box: it cannot be shown.
      if (r.getClientRects().length) out.push(r);
    }
  }
  return out;
}

type HighlightRegistry = { set: (name: string, h: unknown) => void; delete: (name: string) => void };
const registry = (): HighlightRegistry | undefined => (globalThis.CSS as unknown as { highlights?: HighlightRegistry } | undefined)?.highlights;
const HighlightCtor = (globalThis as unknown as { Highlight?: new (...r: Range[]) => unknown }).Highlight;

/** Paints the hits and the current one (CSS Custom Highlight API: the messages' DOM is not touched). */
export function paintHits(all: Range[], current: Range | undefined) {
  const reg = registry();
  if (!reg || !HighlightCtor) return;
  reg.set('chattools-hit', new HighlightCtor(...all));
  if (current) reg.set('chattools-current', new HighlightCtor(current));
  else reg.delete('chattools-current');
}

export function clearHits() {
  const reg = registry();
  reg?.delete('chattools-hit');
  reg?.delete('chattools-current');
}

/** Scrolls so that a hit sits in the upper third of the scroller. */
export function revealRange(scroller: HTMLElement, r: Range) {
  const rect = r.getBoundingClientRect();
  const box = scroller.getBoundingClientRect();
  if (rect.top >= box.top + 40 && rect.bottom <= box.bottom - 40) return;
  scroller.scrollTop += rect.top - box.top - scroller.clientHeight / 3;
}

/* ----- Export ----- */

const sessionTitle = (s: Session) => s.customTitle || s.title || t('chattools.export.untitled');

/** The whole transcript of a session, every page at once. */
export async function loadTranscript(s: Session): Promise<Message[]> {
  const page = await api<Page>('/sessions/' + s.provider + '/' + encodeURIComponent(s.id) + '/messages?limit=-1&offset=0');
  return page.messages;
}

const clipOut = (s: string, n = 4000) => (s.length > n ? s.slice(0, n) + '\n…' : s);
const toolArgs = (m: Message) => {
  const input = parseInput(m.toolInput);
  const main = input.command ?? input.file_path ?? input.path ?? input.pattern ?? input.url ?? input.description ?? input.prompt;
  return typeof main === 'string' ? main : Object.keys(input).length ? JSON.stringify(input) : '';
};
const fence = (s: string) => {
  const ticks = '`'.repeat(Math.max(3, ...[...s.matchAll(/`+/g)].map((x) => x[0].length + 1)));
  return ticks + '\n' + s + '\n' + ticks;
};
const isUser = (m: Message) => m.kind === 'text' && m.role === 'user';
const speaker = (m: Message, s: Session) => (isUser(m) ? t('chattools.export.you') : providerLabel[s.provider]);
const when = (iso: string) => {
  const d = new Date(iso);
  return isNaN(d.getTime()) ? '' : d.toLocaleString();
};

/** The transcript as Markdown: who spoke and when, tool calls with their result. */
export function transcriptMarkdown(s: Session, messages: Message[]): string {
  const out = [`# ${sessionTitle(s)}`, '', `${providerLabel[s.provider]} · \`${s.cwd}\` · ${t('chattools.export.exportedAt', { date: new Date().toLocaleString() })}`, ''];
  for (const m of messages) {
    if (m.kind === 'text') {
      if (!m.content?.trim()) continue;
      out.push(`## ${speaker(m, s)} · ${when(m.timestamp)}`, '', m.content.trim(), '');
    } else if (m.kind === 'tool_use') {
      const args = toolArgs(m);
      out.push(`**${t('chattools.export.tool')}: ${m.toolName ?? ''}**${args ? ' `' + args.replace(/`/g, "'").slice(0, 200) + '`' : ''}`, '');
      if (m.toolResult?.content !== undefined) out.push(fence(clipOut(stringify(m.toolResult.content))), '');
    } else if (m.kind === 'tool_result') {
      out.push(`**${t('chattools.export.result')}**`, '', fence(clipOut(stringify(m.content))), '');
    } else if (m.kind === 'thinking') {
      if (m.content?.trim()) out.push(`<details><summary>${t('chattools.export.thinking')}</summary>`, '', m.content.trim(), '', '</details>', '');
    } else if (m.summary || m.content) {
      out.push(`_${(m.summary || m.content || '').trim()}_`, '');
    }
  }
  return out.join('\n');
}

/** The transcript as JSON: the session and its messages as the server gives them. */
export function transcriptJson(s: Session, messages: Message[]): string {
  return JSON.stringify({ session: s, exportedAt: new Date().toISOString(), messages }, null, 2);
}

const esc = (s: string) => s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);

const HTML_STYLE = `
:root{color-scheme:light dark;--bg:#fff;--fg:#1f2328;--muted:#656d76;--line:#d0d7de;--user:#f0f4ff;--code:#f6f8fa}
@media (prefers-color-scheme:dark){:root{--bg:#0d1117;--fg:#e6edf3;--muted:#8d96a0;--line:#30363d;--user:#161b2e;--code:#161b22}}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.6 system-ui,-apple-system,"Segoe UI",sans-serif}
main{max-width:820px;margin:0 auto;padding:32px 20px 64px}
h1{font-size:1.6em;margin:0 0 4px}.meta{color:var(--muted);font-size:13px;margin-bottom:28px}
.msg{margin:18px 0}.who{font-size:12px;font-weight:600;color:var(--muted);text-transform:uppercase;letter-spacing:.04em;margin-bottom:4px}
.who time{font-weight:400;text-transform:none;letter-spacing:0;margin-left:6px}
.user .body{background:var(--user);border:1px solid var(--line);border-radius:10px;padding:10px 14px;white-space:pre-wrap}
details{border:1px solid var(--line);border-radius:8px;padding:6px 10px;margin:8px 0;font-size:13px}
summary{cursor:pointer;color:var(--muted)}summary code{color:var(--fg)}
pre{background:var(--code);border-radius:6px;padding:10px;overflow:auto;font-size:12.5px}
code{font-family:ui-monospace,SFMono-Regular,Consolas,monospace}
:not(pre)>code{background:var(--code);padding:1px 4px;border-radius:4px}
blockquote{margin:0 0 .8em;padding-left:12px;border-left:3px solid var(--line);color:var(--muted)}
table{border-collapse:collapse}td,th{border:1px solid var(--line);padding:4px 8px}
.note{color:var(--muted);font-style:italic;font-size:13px}img{max-width:100%}`;

/** The transcript as one self-contained HTML page: replies rendered from Markdown, tool calls folded. */
export function transcriptHtml(s: Session, messages: Message[]): string {
  const rows: string[] = [];
  for (const m of messages) {
    if (m.kind === 'text') {
      if (!m.content?.trim()) continue;
      const user = isUser(m);
      const body = user ? esc(m.content.trim()) : renderMarkdown(m.content);
      rows.push(
        `<section class="msg ${user ? 'user' : 'assistant'}"><div class="who">${esc(speaker(m, s))}<time>${esc(when(m.timestamp))}</time></div><div class="body">${body}</div></section>`,
      );
    } else if (m.kind === 'tool_use') {
      const args = toolArgs(m);
      const result = m.toolResult?.content !== undefined ? `<pre>${esc(clipOut(stringify(m.toolResult.content)))}</pre>` : '';
      rows.push(`<details><summary>${esc(t('chattools.export.tool'))}: <code>${esc(m.toolName ?? '')}</code> ${esc(args.slice(0, 200))}</summary>${result}</details>`);
    } else if (m.kind === 'tool_result') {
      rows.push(`<details><summary>${esc(t('chattools.export.result'))}</summary><pre>${esc(clipOut(stringify(m.content)))}</pre></details>`);
    } else if (m.kind === 'thinking') {
      if (m.content?.trim()) rows.push(`<details><summary>${esc(t('chattools.export.thinking'))}</summary>${renderMarkdown(m.content)}</details>`);
    } else if (m.summary || m.content) {
      rows.push(`<p class="note">${esc((m.summary || m.content || '').trim())}</p>`);
    }
  }
  const title = esc(sessionTitle(s));
  return `<!DOCTYPE html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>${title}</title><style>${HTML_STYLE}</style></head>
<body><main><h1>${title}</h1><div class="meta">${esc(providerLabel[s.provider])} · <code>${esc(s.cwd)}</code> · ${esc(t('chattools.export.exportedAt', { date: new Date().toLocaleString() }))}</div>
${rows.join('\n')}
</main></body></html>`;
}

const MIME: Record<ExportFormat, string> = { html: 'text/html', md: 'text/markdown', json: 'application/json' };

/** Builds the export of the whole session and hands it to the browser as a download. */
export async function exportTranscript(s: Session, format: ExportFormat) {
  const messages = await loadTranscript(s);
  const body = format === 'html' ? transcriptHtml(s, messages) : format === 'md' ? transcriptMarkdown(s, messages) : transcriptJson(s, messages);
  const name =
    sessionTitle(s)
      .replace(/[\\/:*?"<>|\u0000-\u001f]+/g, ' ')
      .replace(/\s+/g, ' ')
      .trim()
      .slice(0, 80) || 'chat';
  const url = URL.createObjectURL(new Blob([body], { type: MIME[format] + ';charset=utf-8' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = `${name}.${format}`;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}
