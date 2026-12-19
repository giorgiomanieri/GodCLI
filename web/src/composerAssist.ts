import { createEffect, createMemo, createSignal, on } from 'solid-js';

import {
  commandUsage,
  composerApi,
  countCommand,
  filterCommands,
  findTrigger,
  mention,
  readHistory,
  recordHistory,
  type SlashCommand,
  type Trigger,
} from '@/composerApi';
import type { SuggestItem } from '@/ComposerMenus';
import { errorText } from '@/format';
import { fuzzy } from '@/fuzzy';
import { t } from '@/i18n';
import type { Provider } from '@/types';
import { baseName, parentOf } from '@/workspaceApi';
import { projectFiles } from '@/workspaceState';

const MAX_FILES = 50;
const FREQUENT = 5;
/** A list of commands older than this is read again when the menu opens. */
const COMMANDS_TTL_MS = 30_000;
const KIND_ORDER: SlashCommand['kind'][] = ['builtin', 'skill', 'project', 'user', 'plugin', 'prompt'];

function groupName(kind: SlashCommand['kind'] | 'frequent'): string {
  switch (kind) {
    case 'frequent':
      return t('extras.composer.group.frequent');
    case 'skill':
      return t('extras.composer.group.skill');
    case 'project':
      return t('extras.composer.group.project');
    case 'user':
      return t('extras.composer.group.user');
    case 'plugin':
      return t('extras.composer.group.plugin');
    case 'prompt':
      return t('extras.composer.group.prompt');
  }
  return t('extras.composer.group.builtin');
}

/** The built-ins are described in the user's language; the others by their files. */
function describe(c: SlashCommand, provider: Provider): string | undefined {
  if (c.kind !== 'builtin') return c.description;
  switch (c.name) {
    case '/clear':
      return t('extras.composer.cmd.clear');
    case '/compact':
      return t('extras.composer.cmd.compact');
    case '/context':
      return t('extras.composer.cmd.context');
    case '/cost':
      return t('extras.composer.cmd.cost');
    case '/init':
      return provider === 'codex' ? t('extras.composer.cmd.initCodex') : t('extras.composer.cmd.init');
    case '/review':
      return t('extras.composer.cmd.review');
    case '/security-review':
      return t('extras.composer.cmd.securityReview');
    case '/pr-comments':
      return t('extras.composer.cmd.prComments');
  }
  return c.description;
}

type Row = SuggestItem & { command?: SlashCommand; path?: string };

/** Where an arrow-key walk through the sent messages is. */
type HistoryNav = {
  /** The messages walked, read when the walk started. */
  list: string[];
  index: number;
  /** What was in the box before, given back past the newest message. */
  draft: string;
  /** The text put in the box: once it differs the user edited it and the arrows are theirs again. */
  recalled: string;
};

/**
 * What the message box adds to typing: the "/" menu of commands, the "@" menu
 * of project files (CodeCLI's useSlashCommands and useFileMentions) and the
 * arrow keys through the messages sent before (useInputHistory). The box
 * keeps the focus; onKeyDown answers true for a key it handled.
 */
export function useComposerAssist(o: {
  area: () => HTMLTextAreaElement;
  provider: () => Provider;
  sessionId: () => string | undefined;
  cwd: () => string | undefined;
  sessionKey: () => string;
  canClear: () => boolean;
  /** Puts text in the box as if typed (saved as the draft). */
  edit: (value: string, cursor: number) => void;
  /** Puts a sent message back in the box (not a draft). */
  show: (value: string) => void;
  /** Sends what is in the box. */
  submit: () => void;
}) {
  const [trigger, setTrigger] = createSignal<Trigger | null>(null);
  const [active, setActive] = createSignal(0);
  /** The start of a trigger closed with Esc: it stays closed until another is typed. */
  let dismissed = -1;

  const [commands, setCommands] = createSignal<SlashCommand[]>();
  const [commandsError, setCommandsError] = createSignal('');
  let commandsKey = '';
  let commandsAt = 0;
  let commandsGen = 0;
  const [files, setFiles] = createSignal<string[]>();
  const [filesError, setFilesError] = createSignal('');
  let filesRoot = '';

  const hasCommands = () => o.provider() === 'claude' || o.provider() === 'codex';

  const loadCommands = () => {
    const key = [o.provider(), o.sessionId() ?? '', o.cwd() ?? ''].join('|');
    if (key === commandsKey && Date.now() - commandsAt < COMMANDS_TTL_MS) return;
    if (key !== commandsKey) setCommands(undefined);
    commandsKey = key;
    commandsAt = Date.now();
    const gen = ++commandsGen;
    setCommandsError('');
    composerApi
      .commands(o.provider(), o.sessionId(), o.cwd())
      .then((r) => gen === commandsGen && setCommands(r.commands))
      .catch((e) => {
        if (gen !== commandsGen) return;
        commandsAt = 0;
        setCommandsError(errorText(e));
      });
  };

  const loadFiles = () => {
    const root = o.cwd();
    if (!root) return;
    if (root !== filesRoot) {
      filesRoot = root;
      setFiles(undefined);
    }
    setFilesError('');
    projectFiles(root)
      .then((list) => root === filesRoot && setFiles(list))
      .catch((e) => root === filesRoot && setFilesError(errorText(e)));
  };

  /** Reads what the caret completes, after typing, a click or a caret move. */
  const refresh = () => {
    const el = o.area();
    if (el.selectionStart !== el.selectionEnd) return setTrigger(null);
    let tr = findTrigger(el.value, el.selectionStart, o.provider());
    if (tr && tr.kind === 'command' && !hasCommands()) tr = null;
    if (!tr || tr.start !== dismissed) dismissed = -1;
    if (tr && tr.start === dismissed) tr = null;
    const before = trigger();
    if (!tr) return setTrigger(null);
    if (!before || before.kind !== tr.kind || before.start !== tr.start) {
      if (tr.kind === 'command') loadCommands();
      else loadFiles();
    }
    if (!before || before.query !== tr.query || before.kind !== tr.kind) setActive(0);
    setTrigger(tr);
  };

  const rows = createMemo<Row[]>(() => {
    const tr = trigger();
    if (!tr) return [];
    const provider = o.provider();
    if (tr.kind === 'file') {
      const list = files() ?? [];
      const q = tr.query;
      let shown: string[];
      if (!q) shown = list.slice(0, MAX_FILES);
      else {
        const scored: { p: string; s: number }[] = [];
        for (const p of list) {
          const byName = fuzzy(q, baseName(p));
          const s = byName !== null ? byName + 100 : fuzzy(q, p);
          if (s !== null) scored.push({ p, s });
        }
        shown = scored
          .sort((a, b) => b.s - a.s)
          .slice(0, MAX_FILES)
          .map((x) => x.p);
      }
      return shown.map((p) => ({ id: 'f:' + p, label: baseName(p), detail: parentOf(p), icon: 'file' as const, path: p }));
    }
    const all = (commands() ?? []).filter((c) => c.name !== '/clear' || o.canClear());
    const row = (c: SlashCommand, group?: string): Row => ({
      id: group + c.name,
      label: c.name,
      detail: describe(c, provider),
      hint: c.kind === 'skill' ? t('extras.composer.group.skill') : c.plugin,
      group,
      icon: c.kind === 'skill' || c.kind === 'plugin' ? 'sparkle' : 'command',
      command: c,
    });
    if (tr.query) return filterCommands(all, tr.query).map((c) => row(c));
    // With nothing typed after "/": the most picked first, then each kind under its title.
    const usage = commandUsage(provider);
    const frequent = all
      .filter((c) => (usage[c.name] ?? 0) > 0)
      .sort((a, b) => usage[b.name] - usage[a.name])
      .slice(0, FREQUENT);
    const out = frequent.map((c) => row(c, groupName('frequent')));
    for (const kind of KIND_ORDER) {
      for (const c of all) if (c.kind === kind) out.push(row(c, groupName(kind)));
    }
    return out;
  });

  /** The line shown instead of rows: loading, nothing found, an error. */
  const note = createMemo(() => {
    const tr = trigger();
    if (!tr) return '';
    if (tr.kind === 'file') {
      if (!o.cwd()) return t('extras.composer.files.noProject');
      if (filesError()) return t('extras.composer.files.error', { error: filesError() });
      if (!files()) return t('extras.composer.files.loading');
      return rows().length ? '' : t('extras.composer.files.empty');
    }
    if (commandsError()) return t('extras.composer.cmd.error', { error: commandsError() });
    if (!commands()) return t('extras.composer.cmd.loading');
    return rows().length ? '' : t('extras.composer.cmd.empty');
  });
  const isError = () => (trigger()?.kind === 'file' ? !!filesError() : !!commandsError());
  const open = () => !!trigger();

  /** Replaces what was typed after the trigger with the picked text. */
  const replaceToken = (tr: Trigger, text: string) => {
    const el = o.area();
    const value = el.value;
    let end = tr.start + 1 + tr.query.length;
    while (end < value.length && !/\s/.test(value[end])) end++;
    const tail = value.slice(end);
    const glue = tail.startsWith(' ') || text.endsWith(' ') ? '' : ' ';
    const next = value.slice(0, tr.start) + text + glue + tail;
    o.edit(next, tr.start + text.length + glue.length);
    return next;
  };

  /**
   * Picks a row. A command with nothing to add runs at once with Enter (as in
   * CodeCLI), Tab only puts it in the box; a skill, a command taking text and a
   * file always go in the box.
   */
  const pick = (index: number, how: 'run' | 'insert') => {
    const r = rows()[index];
    const tr = trigger();
    if (!r || !tr) return;
    if (r.path !== undefined) {
      setTrigger(null);
      replaceToken(tr, mention(r.path) + ' ');
      return;
    }
    const c = r.command!;
    countCommand(o.provider(), c.name);
    const value = o.area().value;
    const tokenEnd = tr.start + 1 + tr.query.length;
    const alone = !value.slice(0, tr.start).trim() && !value.slice(tokenEnd).trim();
    setTrigger(null);
    if (how === 'run' && !c.args && alone) {
      o.edit(c.name, c.name.length);
      o.submit();
      return;
    }
    replaceToken(tr, c.name + ' ');
  };

  /* ---------- Sent messages on the arrow keys ---------- */

  let nav: HistoryNav | undefined;
  createEffect(on(o.sessionKey, () => (nav = undefined)));
  const recall = (list: string[], index: number, draft: string) => {
    const recalled = list[index];
    nav = { list, index, draft, recalled };
    o.show(recalled);
  };
  /** ArrowUp on the first line of an empty box (or of a message brought back) goes to older messages, ArrowDown on the last line back. */
  const historyKey = (e: KeyboardEvent): boolean => {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return false;
    const el = o.area();
    const value = el.value;
    const untouched = !!nav && value === nav.recalled;
    if (e.key === 'ArrowUp') {
      if (value.slice(0, el.selectionStart).includes('\n')) return false;
      if (value !== '' && !untouched) return false;
      const list = untouched ? nav!.list : readHistory(o.sessionKey());
      if (!list.length) return false;
      e.preventDefault();
      if (untouched && nav!.index === 0) return true;
      recall(list, untouched ? nav!.index - 1 : list.length - 1, untouched ? nav!.draft : value);
      return true;
    }
    if (e.key !== 'ArrowDown' || !untouched || value.slice(el.selectionEnd).includes('\n')) return false;
    e.preventDefault();
    const n = nav!;
    if (n.index >= n.list.length - 1) {
      nav = undefined;
      o.show(n.draft);
      return true;
    }
    recall(n.list, n.index + 1, n.draft);
    return true;
  };

  /** Keys first offered to the menus and the history; true when one used it. */
  const onKeyDown = (e: KeyboardEvent): boolean => {
    if (open()) {
      const n = rows().length;
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        dismissed = trigger()!.start;
        setTrigger(null);
        return true;
      }
      if (n && (e.key === 'ArrowDown' || e.key === 'ArrowUp') && !e.altKey && !e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        setActive((active() + (e.key === 'ArrowDown' ? 1 : n - 1)) % n);
        return true;
      }
      if (n && ((e.key === 'Enter' && !e.shiftKey && !e.altKey) || (e.key === 'Tab' && !e.shiftKey))) {
        e.preventDefault();
        pick(Math.min(active(), n - 1), e.key === 'Enter' ? 'run' : 'insert');
        return true;
      }
    }
    return historyKey(e);
  };

  return {
    open,
    trigger,
    rows,
    note,
    isError,
    active,
    setActive,
    pick,
    refresh,
    close: () => setTrigger(null),
    onKeyDown,
    /** Notes a sent message for the arrow keys. */
    record: (value: string) => {
      nav = undefined;
      recordHistory(o.sessionKey(), value);
    },
    title: () => (trigger()?.kind === 'file' ? t('extras.composer.files.title') : t('extras.composer.cmd.title')),
    hint: () => (trigger()?.kind === 'file' ? t('extras.composer.files.hint') : t('extras.composer.cmd.hint')),
  };
}
