import { createMemo, Show } from 'solid-js';

import { DiffView } from '@/DiffView';
import { t } from '@/i18n';
import { parseChatPath } from '@/links';
import { parseInput } from '@/tools';
import type { Message } from '@/types';
import { openInFiles } from '@/workspaceState';

/** Claude's structured result of an edit: the hunks it applied, with real line numbers. */
type Hunk = { oldStart: number; oldLines: number; newStart: number; newLines: number; lines: string[] };

const EDIT_TOOLS = /^(edit|multiedit|write|str_replace_based_edit_tool|applypatch|apply_patch)$/i;

/** The tool changes files and its diff can be drawn (Edit, MultiEdit, Write, Codex's patches). */
export const isEditTool = (m: Message) => m.kind === 'tool_use' && EDIT_TOOLS.test(m.toolName ?? '');

const lines = (s: string) => (s === '' ? [] : s.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n'));

/**
 * The lines of a, b as one edit script (longest common subsequence): ' ' kept,
 * '-' removed, '+' added. Past a size where that costs too much, all of a
 * removed and all of b added.
 */
export function lineDiff(a: string[], b: string[]): string[] {
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) endA--, endB--;
  const head = a.slice(0, start).map((l) => ' ' + l);
  const tail = a.slice(endA).map((l) => ' ' + l);
  const x = a.slice(start, endA);
  const y = b.slice(start, endB);
  if (x.length * y.length > 2_000_000) return [...head, ...x.map((l) => '-' + l), ...y.map((l) => '+' + l), ...tail];
  // dp[i][j]: the common lines of x[i:] and y[j:].
  const w = y.length + 1;
  const dp = new Uint32Array((x.length + 1) * w);
  for (let i = x.length - 1; i >= 0; i--)
    for (let j = y.length - 1; j >= 0; j--) dp[i * w + j] = x[i] === y[j] ? dp[(i + 1) * w + j + 1] + 1 : Math.max(dp[(i + 1) * w + j], dp[i * w + j + 1]);
  const mid: string[] = [];
  let i = 0;
  let j = 0;
  while (i < x.length && j < y.length) {
    if (x[i] === y[j]) mid.push(' ' + x[i++]), j++;
    else if (dp[(i + 1) * w + j] >= dp[i * w + j + 1]) mid.push('-' + x[i++]);
    else mid.push('+' + y[j++]);
  }
  while (i < x.length) mid.push('-' + x[i++]);
  while (j < y.length) mid.push('+' + y[j++]);
  return [...head, ...mid, ...tail];
}

/** One hunk of an edit whose place in the file is not known (numbered from 1). */
function hunk(script: string[]): string {
  const old = script.filter((l) => l[0] !== '+').length;
  const now = script.filter((l) => l[0] !== '-').length;
  return `@@ -1,${old} +1,${now} @@\n` + script.join('\n');
}

/** A Codex patch (*** Begin Patch … *** End Patch) as a unified diff. */
export function patchToDiff(patch: string): string {
  const out: string[] = [];
  let adding = false;
  for (const raw of patch.replace(/\r\n/g, '\n').split('\n')) {
    const file = /^\*\*\* (Add|Update|Delete) File: (.+)$/.exec(raw);
    if (file) {
      const p = file[2].trim();
      out.push(`diff --git a/${p} b/${p}`);
      adding = file[1] === 'Add';
      if (file[1] === 'Delete') out.push('deleted file mode 100644');
      if (adding) out.push('new file mode 100644', '@@ -0,0 +1 @@');
      continue;
    }
    if (raw.startsWith('*** ')) continue;
    if (raw.startsWith('@@')) out.push('@@ -1 +1 @@' + raw.slice(2));
    else if (adding || /^[ +-]/.test(raw)) out.push(raw);
  }
  return out.join('\n');
}

/** The unified diff of an edit call and where its file is; undefined when the input holds none. */
export function editDiff(m: Message, display: (path: string) => string = (p) => p): { diff: string; path: string; numbered: boolean; badge?: 'new' | 'deleted' } | undefined {
  const input = parseInput(m.toolInput);
  const result = (m.toolResult as { toolUseResult?: unknown } | undefined)?.toolUseResult;
  const res = (result && typeof result === 'object' ? result : {}) as { structuredPatch?: Hunk[]; type?: string; content?: string };
  const path = String(input.file_path ?? input.path ?? input.notebook_path ?? '');
  const name = (m.toolName ?? '').toLowerCase();
  const head = (p: string) => `diff --git a/${display(p)} b/${display(p)}\n`;

  if (name === 'applypatch' || name === 'apply_patch' || (typeof input.patch === 'string' && !path)) {
    const patch = String(input.patch ?? input.input ?? input.value ?? '');
    return patch ? { diff: patchToDiff(patch), path: '', numbered: false } : undefined;
  }
  if (!path) return undefined;
  // What Claude reports it did has the true line numbers.
  if (Array.isArray(res.structuredPatch) && res.structuredPatch.length) {
    const body = res.structuredPatch.map((h) => `@@ -${h.oldStart},${h.oldLines} +${h.newStart},${h.newLines} @@\n` + h.lines.join('\n')).join('\n');
    return { diff: head(path) + body, path, numbered: true };
  }
  if (name === 'write' || typeof input.content === 'string') {
    const text = lines(String(input.content ?? input.new_string ?? ''));
    const created = res.type === 'create' || res.type === undefined;
    return {
      diff: head(path) + `@@ -0,0 +1,${text.length} @@\n` + text.map((l) => '+' + l).join('\n'),
      path,
      numbered: true,
      badge: created ? 'new' : undefined,
    };
  }
  const edits = Array.isArray(input.edits) ? (input.edits as { old_string?: unknown; new_string?: unknown }[]) : [input];
  const hunks = edits
    .filter((e) => typeof e.old_string === 'string' || typeof e.new_string === 'string')
    .map((e) => hunk(lineDiff(lines(String(e.old_string ?? '')), lines(String(e.new_string ?? '')))));
  if (!hunks.length) return undefined;
  return { diff: head(path) + hunks.join('\n'), path, numbered: false, badge: input.deleted ? 'deleted' : undefined };
}

/**
 * The change an edit call makes, as a diff in the expanded tool row (CodeCLI's
 * ToolDiffViewer): with real line numbers when Claude reported its hunks, a
 * click on the file opens it in the Files view when it is in the project.
 */
export function MessageDiff(props: { message: Message; cwd: string }) {
  // Files of the project are named from its folder, as in the tool row.
  const d = createMemo(() => editDiff(props.message, (p) => parseChatPath(p, props.cwd)?.path ?? p));
  const open = (path: string, line?: number) => {
    const p = parseChatPath(path, props.cwd);
    if (p) openInFiles(p.path, line);
  };
  return (
    <Show when={d()}>
      {(x) => (
        <div class="msg-diff" classList={{ plain: !x().numbered }}>
          <Show when={x().badge}>
            <span class="msg-diff-badge" classList={{ deleted: x().badge === 'deleted' }}>
              {x().badge === 'deleted' ? t('msg.deleted') : t('msg.newFile')}
            </span>
          </Show>
          <DiffView diff={x().diff} onOpen={(p, line) => open(p, line)} canOpen={(p) => !!parseChatPath(p, props.cwd)} />
        </div>
      )}
    </Show>
  );
}

