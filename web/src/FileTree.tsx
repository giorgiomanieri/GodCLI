import { createEffect, createMemo, createSignal, For, on, onMount, Show } from 'solid-js';

import { api, ApiError } from '@/api';
import { errorText } from '@/format';
import { fuzzy } from '@/fuzzy';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { createRowMenu, RowMenuList, type MenuEntry } from '@/RowMenu';
import { desktopInfo, loadDesktop } from '@/settings';
import { absolutePath, baseName, joinPath, MAX_UPLOAD, parentOf, uploadFile, wsApi, type Entry } from '@/workspaceApi';
import { askConfirm, askName } from '@/WorkspaceDialogs';
import { forgetFiles, projectFiles } from '@/workspaceState';

type Upload = { id: number; name: string; dir: string; file: File; progress: number; error?: string; exists?: boolean; done?: boolean };

/** Shows a file or folder in Explorer, only in the GodCLI window on Windows. */
export const canReveal = () => desktopInfo()?.available === true;
export const revealInExplorer = (abs: string) => api('/desktop/reveal', { method: 'POST', json: { path: abs } });

/** The project's files: folders open on click (loaded then), a filter by name, a menu on right click. */
export function FileTree(props: {
  root: string;
  selected?: string;
  onOpen: (path: string) => void;
  onRenamed: (from: string, to: string) => void;
  onDeleted: (path: string) => void;
  onError: (message: string) => void;
}) {
  const [children, setChildren] = createSignal<Record<string, Entry[]>>({});
  const [expanded, setExpanded] = createSignal<ReadonlySet<string>>(new Set());
  const [loadingDirs, setLoadingDirs] = createSignal<ReadonlySet<string>>(new Set());
  const [rootError, setRootError] = createSignal('');
  const [truncated, setTruncated] = createSignal<ReadonlySet<string>>(new Set());
  const [filter, setFilter] = createSignal('');
  const [allFiles, setAllFiles] = createSignal<string[]>();
  const [uploads, setUploads] = createSignal<Upload[]>([]);
  const [dropDir, setDropDir] = createSignal<string>();
  const [target, setTarget] = createSignal<Entry | { kind: 'root' }>({ kind: 'root' });
  const menu = createRowMenu();
  let picker!: HTMLInputElement;
  let pickDir = '';
  let treeEl!: HTMLDivElement;
  let uploadId = 0;

  const load = async (dir: string) => {
    setLoadingDirs(new Set([...loadingDirs(), dir]));
    try {
      const l = await wsApi.tree(props.root, dir);
      setChildren({ ...children(), [dir]: l.entries });
      const tr = new Set(truncated());
      if (l.truncated) tr.add(dir);
      else tr.delete(dir);
      setTruncated(tr);
      if (dir === '') setRootError('');
    } catch (e) {
      if (dir === '') setRootError(e instanceof ApiError && e.code === 'ROOT_NOT_ALLOWED' ? t('ws.notProject') : errorText(e));
      else props.onError(errorText(e));
    } finally {
      const next = new Set(loadingDirs());
      next.delete(dir);
      setLoadingDirs(next);
    }
  };

  /** Loads again every folder shown. */
  const refresh = () => {
    forgetFiles(props.root);
    setAllFiles(undefined);
    void load('');
    for (const d of expanded()) void load(d);
  };

  const toggle = (dir: string, open = !expanded().has(dir)) => {
    const next = new Set(expanded());
    if (open) {
      next.add(dir);
      if (!children()[dir]) void load(dir);
    } else next.delete(dir);
    setExpanded(next);
  };

  /** Opens every folder down to a file and selects it (a file opened from elsewhere). */
  const expandTo = (path: string) => {
    const parts = path.split('/');
    const next = new Set(expanded());
    for (let i = 1; i < parts.length; i++) {
      const d = parts.slice(0, i).join('/');
      next.add(d);
      if (!children()[d]) void load(d);
    }
    setExpanded(next);
  };

  createEffect(on(() => props.selected, (s) => s && expandTo(s), { defer: true }));
  onMount(() => {
    void load('');
    if (!desktopInfo()) void loadDesktop();
    if (props.selected) expandTo(props.selected);
  });

  // The filter searches every file of the project, not only the folders opened.
  const filtered = createMemo(() => {
    const q = filter().trim();
    if (!q) return undefined;
    const list = allFiles();
    if (!list) {
      void projectFiles(props.root)
        .then(setAllFiles)
        .catch((e) => props.onError(errorText(e)));
      return [];
    }
    const scored: { p: string; s: number }[] = [];
    for (const p of list) {
      const byName = fuzzy(q, baseName(p));
      const s = byName !== null ? byName + 100 : fuzzy(q, p);
      if (s !== null) scored.push({ p, s });
    }
    return scored
      .sort((a, b) => b.s - a.s)
      .slice(0, 200)
      .map((x) => x.p);
  });

  const parentOfEntry = (e: Entry) => parentOf(e.path);

  const newEntry = async (dir: string, kind: 'file' | 'dir') => {
    const name = await askName({
      title: kind === 'file' ? t('ws.newFile') : t('ws.newFolder'),
      label: dir ? t('ws.inFolder', { folder: dir }) : t('ws.inProject'),
      confirm: t('ws.create'),
    });
    if (!name) return;
    try {
      const e = await wsApi.create(props.root, joinPath(dir, name), kind);
      forgetFiles(props.root);
      setAllFiles(undefined);
      if (dir) toggle(dir, true);
      await load(dir);
      if (kind === 'file') props.onOpen(e.path);
    } catch (err) {
      props.onError(errorText(err));
    }
  };

  const rename = async (e: Entry) => {
    const name = await askName({ title: t('ws.rename'), label: t('ws.newName'), value: e.name, confirm: t('ws.rename'), selectStem: e.kind === 'file' });
    if (!name || name === e.name) return;
    const to = joinPath(parentOfEntry(e), name);
    try {
      await wsApi.rename(props.root, e.path, to);
      forgetFiles(props.root);
      setAllFiles(undefined);
      await load(parentOfEntry(e));
      if (e.kind === 'dir' && expanded().has(e.path)) {
        const next = new Set([...expanded()].filter((d) => d !== e.path && !d.startsWith(e.path + '/')));
        next.add(to);
        setExpanded(next);
        void load(to);
      }
      props.onRenamed(e.path, to);
    } catch (err) {
      props.onError(errorText(err));
    }
  };

  const remove = async (e: Entry) => {
    const ok = await askConfirm({ title: t('ws.deleteTitle', { name: e.name }), text: t('ws.deleteTrashText'), confirm: t('ws.toTrash'), icon: 'trash' });
    if (!ok) return;
    try {
      try {
        await wsApi.remove(props.root, e.path, false);
      } catch (err) {
        if (!(err instanceof ApiError && err.code === 'TRASH_UNAVAILABLE')) throw err;
        const sure = await askConfirm({ title: t('ws.deleteTitle', { name: e.name }), text: t('ws.deleteForeverText'), confirm: t('ws.deleteForever'), danger: true });
        if (!sure) return;
        await wsApi.remove(props.root, e.path, true);
      }
      forgetFiles(props.root);
      setAllFiles(undefined);
      await load(parentOfEntry(e));
      props.onDeleted(e.path);
    } catch (err) {
      props.onError(errorText(err));
    }
  };

  const copy = (text: string) => void navigator.clipboard?.writeText(text).catch(() => undefined);
  const revealIn = (rel: string) => void revealInExplorer(absolutePath(props.root, rel)).catch((e) => props.onError(errorText(e)));

  const pickUpload = (dir: string) => {
    pickDir = dir;
    picker.value = '';
    picker.click();
  };

  const startUpload = (u: Upload, overwrite = false) => {
    const patch = (p: Partial<Upload>) => setUploads(uploads().map((x) => (x.id === u.id ? { ...x, ...p } : x)));
    patch({ error: undefined, exists: false, progress: 0 });
    uploadFile(props.root, u.dir, u.file, overwrite, (p) => patch({ progress: p }))
      .then(() => {
        patch({ done: true, progress: 1 });
        forgetFiles(props.root);
        setAllFiles(undefined);
        void load(u.dir);
        setTimeout(() => setUploads(uploads().filter((x) => x.id !== u.id)), 2500);
      })
      .catch((e) => patch({ error: errorText(e), exists: e instanceof ApiError && e.code === 'PATH_EXISTS' }));
  };

  const upload = (dir: string, files: FileList | File[]) => {
    const added: Upload[] = [];
    for (const file of Array.from(files)) {
      const u: Upload = { id: ++uploadId, name: file.name, dir, file, progress: 0 };
      if (file.size > MAX_UPLOAD) u.error = t('ws.uploadTooLarge');
      added.push(u);
    }
    setUploads([...uploads(), ...added]);
    if (dir) toggle(dir, true);
    for (const u of added) if (!u.error) startUpload(u);
  };

  const menuEntries = (): MenuEntry[] => {
    const tg = target();
    const dir = tg.kind === 'root' ? '' : tg.kind === 'dir' ? (tg as Entry).path : parentOf((tg as Entry).path);
    const items: MenuEntry[] = [];
    if (tg.kind === 'file') items.push({ icon: 'file', label: t('ws.open'), run: () => props.onOpen((tg as Entry).path) });
    if (tg.kind !== 'file') {
      items.push(
        { icon: 'plus', label: t('ws.newFile'), run: () => void newEntry(dir, 'file') },
        { icon: 'folder', label: t('ws.newFolder'), run: () => void newEntry(dir, 'dir') },
        { icon: 'paperclip', label: t('ws.uploadHere'), run: () => pickUpload(dir) },
      );
    }
    if (tg.kind !== 'root') {
      const e = tg as Entry;
      items.push(
        { icon: 'edit', label: t('ws.rename'), run: () => void rename(e), separator: true },
        { icon: 'copy', label: t('ws.copyPath'), run: () => copy(absolutePath(props.root, e.path)) },
        { icon: 'copy', label: t('ws.copyRelative'), run: () => copy(e.path) },
      );
      if (canReveal()) items.push({ icon: 'folder', label: t('ws.reveal'), run: () => revealIn(e.path) });
      items.push({ icon: 'trash', label: t('ws.delete'), run: () => void remove(e), danger: true, separator: true });
    } else {
      items.push({ icon: 'refresh', label: t('ws.refresh'), run: refresh, separator: true });
      if (canReveal()) items.push({ icon: 'folder', label: t('ws.reveal'), run: () => revealIn('') });
    }
    return items;
  };

  const openMenu = (e: MouseEvent, tg: Entry | { kind: 'root' }) => {
    e.stopPropagation();
    setTarget(tg);
    menu.atPointer(e);
  };

  const entryAt = (el: Element | null): Entry | undefined => {
    const row = el?.closest<HTMLElement>('[data-path]');
    if (!row) return undefined;
    const path = row.dataset.path ?? '';
    return children()[parentOf(path)]?.find((x) => x.path === path);
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const rows = Array.from(treeEl.querySelectorAll<HTMLElement>('.ws-row'));
    const at = rows.indexOf(document.activeElement as HTMLElement);
    const entry = entryAt(document.activeElement);
    const move = (i: number) => rows[Math.max(0, Math.min(rows.length - 1, i))]?.focus();
    if (e.key === 'ArrowDown') move(at + 1);
    else if (e.key === 'ArrowUp') move(at - 1);
    else if (e.key === 'Home') move(0);
    else if (e.key === 'End') move(rows.length - 1);
    else if (e.key === 'ArrowRight' && entry?.kind === 'dir') toggle(entry.path, true);
    else if (e.key === 'ArrowLeft' && entry) {
      if (entry.kind === 'dir' && expanded().has(entry.path)) toggle(entry.path, false);
      else treeEl.querySelector<HTMLElement>('[data-path="' + CSS.escape(parentOf(entry.path)) + '"]')?.focus();
    } else if (e.key === 'F2' && entry) void rename(entry);
    else if (e.key === 'Delete' && entry) void remove(entry);
    else if ((e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10')) && entry) {
      const r = (document.activeElement as HTMLElement).getBoundingClientRect();
      setTarget(entry);
      menu.atPointer(new MouseEvent('contextmenu', { clientX: r.left + 24, clientY: r.bottom }));
    } else return;
    e.preventDefault();
  };

  const dropProps = (dir: string) => ({
    onDragOver: (e: DragEvent) => {
      if (!e.dataTransfer?.types.includes('Files')) return;
      e.preventDefault();
      e.stopPropagation();
      setDropDir(dir);
    },
    onDragLeave: () => setDropDir(undefined),
    onDrop: (e: DragEvent) => {
      if (!e.dataTransfer?.files.length) return;
      e.preventDefault();
      e.stopPropagation();
      setDropDir(undefined);
      upload(dir, e.dataTransfer.files);
    },
  });

  function Rows(p: { dir: string; depth: number }) {
    return (
      <>
        <For each={children()[p.dir] ?? []}>
          {(e) => (
            <>
              <button
                type="button"
                class="ws-row"
                classList={{ dim: !!(e.hidden || e.ignored), selected: props.selected === e.path, drop: dropDir() === e.path }}
                style={{ 'padding-left': 8 + p.depth * 14 + 'px' }}
                data-path={e.path}
                title={e.path}
                aria-expanded={e.kind === 'dir' ? expanded().has(e.path) : undefined}
                onClick={() => (e.kind === 'dir' ? toggle(e.path) : props.onOpen(e.path))}
                onContextMenu={(ev) => openMenu(ev, e)}
                {...(e.kind === 'dir' ? dropProps(e.path) : dropProps(p.dir))}
              >
                <Show when={e.kind === 'dir'} fallback={<span class="ws-chev-space" />}>
                  <Icon name="chevron" size={12} class={'ws-chev' + (expanded().has(e.path) ? ' open' : '')} />
                </Show>
                <Icon name={e.kind === 'dir' ? 'folder' : 'file'} size={14} class={e.kind === 'dir' ? 'ws-ico-dir' : 'ws-ico-file'} />
                <span class="ws-row-name">{e.name}</span>
                <Show when={e.link}>
                  <Icon name="link" size={11} class="muted" />
                </Show>
                <Show when={loadingDirs().has(e.path)}>
                  <span class="spinner sm" aria-hidden="true" />
                </Show>
              </button>
              <Show when={e.kind === 'dir' && expanded().has(e.path)}>
                <Rows dir={e.path} depth={p.depth + 1} />
              </Show>
            </>
          )}
        </For>
        <Show when={truncated().has(p.dir)}>
          <p class="ws-note muted" style={{ 'padding-left': 8 + p.depth * 14 + 'px' }}>
            {t('ws.truncated')}
          </p>
        </Show>
      </>
    );
  }

  return (
    <div class="ws-tree-wrap">
      <div class="ws-tree-tools">
        <div class="ws-filter">
          <Icon name="search" size={14} />
          <input
            class="ws-filter-input"
            value={filter()}
            onInput={(e) => setFilter(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && filter()) {
                e.preventDefault();
                e.stopPropagation();
                setFilter('');
              } else if (e.key === 'Enter') {
                const first = filtered()?.[0];
                if (first) props.onOpen(first);
              }
            }}
            placeholder={t('ws.filter')}
            aria-label={t('ws.filter')}
            spellcheck={false}
          />
        </div>
        <button type="button" class="icon-btn sm" onClick={() => void newEntry('', 'file')} aria-label={t('ws.newFile')} title={t('ws.newFile')}>
          <Icon name="plus" size={15} />
        </button>
        <button type="button" class="icon-btn sm" onClick={() => void newEntry('', 'dir')} aria-label={t('ws.newFolder')} title={t('ws.newFolder')}>
          <Icon name="folder" size={15} />
        </button>
        <button type="button" class="icon-btn sm" onClick={() => pickUpload('')} aria-label={t('ws.upload')} title={t('ws.upload')}>
          <Icon name="paperclip" size={15} />
        </button>
        <button type="button" class="icon-btn sm" onClick={refresh} aria-label={t('ws.refresh')} title={t('ws.refresh')}>
          <Icon name="refresh" size={15} />
        </button>
      </div>
      <input ref={picker} type="file" multiple hidden onChange={(e) => e.currentTarget.files && upload(pickDir, e.currentTarget.files)} />
      <div
        ref={treeEl}
        class="ws-tree"
        classList={{ drop: dropDir() === '' }}
        role="tree"
        aria-label={t('ws.files')}
        onKeyDown={onKeyDown}
        onContextMenu={(e) => openMenu(e, { kind: 'root' })}
        {...dropProps('')}
      >
        <Show when={!rootError()} fallback={<p class="ws-empty muted">{rootError()}</p>}>
          <Show
            when={filtered()}
            fallback={
              <Show when={children()['']} fallback={<div class="ws-placeholder"><span class="spinner" aria-hidden="true" /></div>}>
                <Show when={children()['']?.length} fallback={<p class="ws-empty muted">{t('ws.emptyFolder')}</p>}>
                  <Rows dir="" depth={0} />
                </Show>
              </Show>
            }
          >
            {(list) => (
              <Show when={list().length} fallback={<p class="ws-empty muted">{allFiles() ? t('ws.noMatch') : t('common.loading')}</p>}>
                <For each={list()}>
                  {(p) => (
                    <button type="button" class="ws-row flat" classList={{ selected: props.selected === p }} title={p} onClick={() => props.onOpen(p)}>
                      <Icon name="file" size={14} class="ws-ico-file" />
                      <span class="ws-row-name">{baseName(p)}</span>
                      <span class="ws-row-dir">{parentOf(p)}</span>
                    </button>
                  )}
                </For>
              </Show>
            )}
          </Show>
        </Show>
      </div>
      <Show when={uploads().length}>
        <ul class="ws-uploads" aria-label={t('ws.uploads')}>
          <For each={uploads()}>
            {(u) => (
              <li class="ws-upload" classList={{ error: !!u.error }}>
                <span class="ws-upload-name" title={joinPath(u.dir, u.name)}>
                  {u.name}
                </span>
                <Show when={!u.error} fallback={<span class="ws-upload-error">{u.error}</span>}>
                  <progress max="1" value={u.progress} aria-label={t('ws.uploading', { name: u.name })} />
                </Show>
                <Show when={u.exists}>
                  <button type="button" class="btn sm" onClick={() => startUpload(u, true)}>
                    {t('ws.replace')}
                  </button>
                </Show>
                <Show when={u.error || u.done}>
                  <button type="button" class="icon-btn sm" aria-label={t('common.close')} onClick={() => setUploads(uploads().filter((x) => x.id !== u.id))}>
                    <Icon name="close" size={12} />
                  </button>
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <RowMenuList menu={menu} entries={menuEntries()} label={t('ws.menu')} />
    </div>
  );
}
