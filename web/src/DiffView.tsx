import { createMemo, createSignal, For, Show } from 'solid-js';

import { t } from '@/i18n';

export type DiffLine = { kind: 'add' | 'del' | 'ctx' | 'hunk' | 'note'; text: string; old?: number; new?: number };
export type DiffFile = { path: string; lines: DiffLine[]; adds: number; dels: number };

/** A unified diff (as git writes it), per file, with the line numbers of both sides. */
export function parseDiff(text: string): DiffFile[] {
  const files: DiffFile[] = [];
  let cur: DiffFile | undefined;
  let oldN = 0;
  let newN = 0;
  let inHunk = false;
  const start = (path: string) => {
    cur = { path, lines: [], adds: 0, dels: 0 };
    files.push(cur);
    inHunk = false;
  };
  for (const raw of text.split('\n')) {
    const line = raw.endsWith('\r') ? raw.slice(0, -1) : raw;
    if (line.startsWith('diff --git ')) {
      const m = / b\/(.*)$/.exec(line);
      start(m ? m[1] : line.slice(11));
      continue;
    }
    if (!cur) {
      if (!line) continue;
      start('');
    }
    const f = cur as DiffFile;
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)$/.exec(line);
    if (hunk) {
      oldN = Number(hunk[1]);
      newN = Number(hunk[2]);
      inHunk = true;
      f.lines.push({ kind: 'hunk', text: line });
      continue;
    }
    if (!inHunk) {
      if (line.startsWith('+++ ') && line !== '+++ /dev/null') f.path = line.replace(/^\+\+\+ (b\/)?/, '');
      else if (/^(Binary files|rename from|rename to|new file mode|deleted file mode)/.test(line)) f.lines.push({ kind: 'note', text: line });
      continue;
    }
    if (line.startsWith('+')) {
      f.lines.push({ kind: 'add', text: line.slice(1), new: newN++ });
      f.adds++;
    } else if (line.startsWith('-')) {
      f.lines.push({ kind: 'del', text: line.slice(1), old: oldN++ });
      f.dels++;
    } else if (line.startsWith(' ')) {
      f.lines.push({ kind: 'ctx', text: line.slice(1), old: oldN++, new: newN++ });
    } else if (line.startsWith('\\')) {
      f.lines.push({ kind: 'note', text: line });
    }
  }
  return files.filter((x) => x.lines.length || x.path);
}

const SHOWN = 4000;

/** A diff drawn with both line numbers, additions and deletions coloured; canOpen says which files onOpen can show. */
export function DiffView(props: { diff: string; truncated?: boolean; onOpen?: (path: string, line?: number) => void; canOpen?: (path: string) => boolean }) {
  const openable = (path: string) => !!props.onOpen && !!path && (props.canOpen?.(path) ?? true);
  const files = createMemo(() => parseDiff(props.diff));
  const [all, setAll] = createSignal(false);
  const total = () => files().reduce((n, f) => n + f.lines.length, 0);
  return (
    <div class="ws-diff">
      <Show when={files().length} fallback={<p class="ws-empty muted">{t('ws.diff.empty')}</p>}>
        <For each={files()}>
          {(f, i) => {
            const before = () => files().slice(0, i()).reduce((n, x) => n + x.lines.length, 0);
            const lines = () => (all() ? f.lines : f.lines.slice(0, Math.max(0, SHOWN - before())));
            return (
              <Show when={lines().length || !f.lines.length}>
                <section class="ws-diff-file">
                  <header class="ws-diff-head">
                    <span class="ws-diff-path" title={f.path}>
                      {f.path}
                    </span>
                    <span class="ws-diff-count">
                      <span class="ws-add">+{f.adds}</span> <span class="ws-del">−{f.dels}</span>
                    </span>
                    <Show when={openable(f.path)}>
                      <button type="button" class="btn ghost sm" onClick={() => props.onOpen?.(f.path)}>
                        {t('ws.openFile')}
                      </button>
                    </Show>
                  </header>
                  <table class="ws-diff-table">
                    <tbody>
                      <For each={lines()}>
                        {(l) => (
                          <tr class={'ws-dl ' + l.kind} onDblClick={() => openable(f.path) && l.new && props.onOpen?.(f.path, l.new)}>
                            <td class="ws-ln">{l.old ?? ''}</td>
                            <td class="ws-ln">{l.new ?? ''}</td>
                            <td class="ws-sign">{l.kind === 'add' ? '+' : l.kind === 'del' ? '−' : ''}</td>
                            <td class="ws-code">{l.text}</td>
                          </tr>
                        )}
                      </For>
                    </tbody>
                  </table>
                </section>
              </Show>
            );
          }}
        </For>
        <Show when={!all() && total() > SHOWN}>
          <button type="button" class="btn sm ws-more" onClick={() => setAll(true)}>
            {t('ws.diff.showAll', { count: total() })}
          </button>
        </Show>
      </Show>
      <Show when={props.truncated}>
        <p class="ws-note muted">{t('ws.diff.truncated')}</p>
      </Show>
    </div>
  );
}
