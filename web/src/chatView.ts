/**
 * Helpers of the chat view extras (CodeCLI's messageTime, useLazyRowObserver,
 * TodoListContent and workflowScriptMeta): no rendering here, see ChatView*.tsx.
 */
import { createSignal } from 'solid-js';

import { lang } from '@/i18n';
import { isRecord } from '@/format';
import { parseInput } from '@/tools';
import type { Message } from '@/types';

/**
 * When a message was written, in the reader's language: the time alone for
 * today, the day with it for any other. Empty when the timestamp cannot be read.
 */
export function formatMessageTime(timestamp: string | undefined, now: Date = new Date()): string {
  if (!timestamp) return '';
  const date = new Date(timestamp);
  if (!Number.isFinite(date.getTime())) return '';
  const today = date.toDateString() === now.toDateString();
  return new Intl.DateTimeFormat(lang(), {
    ...(today ? {} : { day: 'numeric', month: 'short' }),
    ...(date.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }),
    hour: '2-digit',
    minute: '2-digit',
  }).format(date);
}

/* ---------- Lazy rows ---------- */

const [lazyHolds, setLazyHolds] = createSignal(0);

/** True while something reads the whole chat from the page (find in chat, a quote's jump): every row keeps its content. */
export const lazyPaused = () => lazyHolds() > 0;

/** Keeps every row's content until the returned release is called (once). */
export function holdLazyRows(): () => void {
  setLazyHolds((n) => n + 1);
  let held = true;
  return () => {
    if (held) setLazyHolds((n) => n - 1);
    held = false;
  };
}

/** How far beyond the visible part of the chat a row keeps (or gets back) its content. */
const LAZY_MARGIN_PX = 1200;

type Watcher = { io: IntersectionObserver; callbacks: Map<Element, (near: boolean) => void> };
const watchers = new WeakMap<Element, Watcher>();
let viewportWatcher: Watcher | undefined;

function watcherFor(root: Element | null): Watcher {
  const known = root ? watchers.get(root) : viewportWatcher;
  if (known) return known;
  const callbacks = new Map<Element, (near: boolean) => void>();
  const io = new IntersectionObserver(
    (entries) => {
      for (const e of entries) {
        // A zero box is a hidden chat (display: none), not a row scrolled away: keep its state.
        if (!e.isIntersecting && e.boundingClientRect.width === 0 && e.boundingClientRect.height === 0) continue;
        callbacks.get(e.target)?.(e.isIntersecting);
      }
    },
    { root, rootMargin: LAZY_MARGIN_PX + 'px 0px' },
  );
  const w = { io, callbacks };
  if (root) watchers.set(root, w);
  else viewportWatcher = w;
  return w;
}

/**
 * Tells `onChange` whether the row is near the visible part of its scroller
 * (the closest `.scroller`, else the window). One observer per scroller, shared
 * by its rows. Returns the cleanup; does nothing where IntersectionObserver is missing.
 */
export function watchNearViewport(el: Element, onChange: (near: boolean) => void): () => void {
  if (typeof IntersectionObserver === 'undefined') return () => {};
  const w = watcherFor(el.parentElement?.closest('.scroller') ?? null);
  w.callbacks.set(el, onChange);
  w.io.observe(el);
  return () => {
    w.callbacks.delete(el);
    w.io.unobserve(el);
  };
}

/* ---------- Todo lists ---------- */

export type TodoStatus = 'pending' | 'in_progress' | 'completed';
export type Todo = { content: string; status: TodoStatus };

const normalizeStatus = (s: string): TodoStatus => (s === 'completed' ? 'completed' : s === 'in_progress' ? 'in_progress' : 'pending');

/** A checklist tool: Claude's TodoWrite (Codex's update_plan arrives under the same name) and Codex's plan as is. */
export const isTodoTool = (m: Message) => m.kind === 'tool_use' && /^(todowrite|update_plan)$/i.test(m.toolName ?? '');

/** The items of a checklist call: `todos` ({content, status}) or a plan (`plan` of {step, status}). */
export function todosOf(input: unknown): Todo[] {
  const obj = parseInput(input);
  const list = Array.isArray(obj.todos) ? obj.todos : Array.isArray(obj.plan) ? obj.plan : [];
  const out: Todo[] = [];
  for (const it of list) {
    if (!isRecord(it)) continue;
    const content = typeof it.content === 'string' ? it.content : typeof it.step === 'string' ? it.step : '';
    if (content.trim()) out.push({ content, status: normalizeStatus(String(it.status ?? '')) });
  }
  return out;
}

/* ---------- Workflow runs ---------- */

export type WorkflowMeta = { name?: string; description?: string; phases: { title: string; detail?: string }[] };

/** A JS string literal in any of the three quotes; the second copy refers back to its own quote. */
const STRING_LITERAL = "(['\"`])((?:\\\\.|(?!\\1).)*)\\1";
const SECOND_STRING_LITERAL = STRING_LITERAL.replace(/\\1/g, '\\3');
const META_NAME = new RegExp(`\\bname:\\s*${STRING_LITERAL}`);
const META_DESCRIPTION = new RegExp(`\\bdescription:\\s*${STRING_LITERAL}`);
const META_PHASES = /\bphases:\s*\[([\s\S]*?)\]/;
const PHASE_ENTRY = new RegExp(`\\{\\s*title:\\s*${STRING_LITERAL}(?:\\s*,\\s*detail:\\s*${SECOND_STRING_LITERAL})?`, 'g');

/**
 * The `export const meta = { name, description, phases }` header a workflow
 * script opens with, read with regular expressions (nothing is evaluated): a
 * script that writes it some other way shows no phases.
 */
export function parseWorkflowMeta(script: string): WorkflowMeta {
  const start = script.indexOf('export const meta');
  if (start === -1) return { phases: [] };
  // Only the header: a `name:` further down belongs to something else.
  const header = script.slice(start, script.indexOf('\n}', start) + 1 || undefined);
  const phases: WorkflowMeta['phases'] = [];
  for (const m of (META_PHASES.exec(header)?.[1] ?? '').matchAll(PHASE_ENTRY)) phases.push({ title: m[2], detail: m[4] });
  return { name: META_NAME.exec(header)?.[2], description: META_DESCRIPTION.exec(header)?.[2], phases };
}

export const isWorkflowTool = (m: Message) => m.kind === 'tool_use' && m.toolName === 'Workflow';

/** The text of a launch acknowledgement, which is never the run's result. */
export const WORKFLOW_LAUNCH_ACK = 'Workflow launched in background';

/* ---------- Memory citations ---------- */

export type MemoryCitation = { source: string; note?: string };

/** The memory files a reply drew on, which the server lifts out of a Codex reply. */
export function citationsOf(m: Message): MemoryCitation[] {
  const list = (m as Message & { memoryCitations?: unknown }).memoryCitations;
  if (!Array.isArray(list)) return [];
  return list.filter((c): c is MemoryCitation => isRecord(c) && typeof c.source === 'string' && !!c.source);
}
