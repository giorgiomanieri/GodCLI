import { createEffect, createSignal, lazy, on, onCleanup, onMount, Show } from 'solid-js';

import { ApiError } from '@/api';
import type { EditorHandle } from '@/codeMirror';
import { errorText } from '@/format';
import { formatNumber, t } from '@/i18n';
import { Icon } from '@/icons';
import { renderMarkdown } from '@/markdown';
import { absolutePath, wsApi, type FileData } from '@/workspaceApi';
import { setDirty } from '@/workspaceState';

/** A size in bytes, short: 980 B, 12 KB, 3.4 MB. */
export function fileSize(n: number): string {
  if (n < 1024) return formatNumber(n) + ' B';
  if (n < 1024 * 1024) return formatNumber(n / 1024, { maximumFractionDigits: 0 }) + ' KB';
  return formatNumber(n / 1024 / 1024, { maximumFractionDigits: 1 }) + ' MB';
}

export type FileViewApi = { dirty: () => boolean; save: () => Promise<boolean> };

/** The largest file the server gives, and the largest PDF opened here (it is held in memory). */
const RAW_LIMIT = 500 * 1024 * 1024;
const PDF_LIMIT = 200 * 1024 * 1024;
const isMarkdown = (p: string) => /\.(md|markdown|mdx)$/i.test(p);
const isPdf = (p: string) => /\.pdf$/i.test(p);
/** PDFs and pictures open in the annotator, loaded with pdf.js the first time. */
const Annotator = lazy(() => import('@/Annotator').then((m) => ({ default: m.Annotator })));

/** One open file: the editor for text, a preview for pictures and Markdown, a note for the rest. */
export function FileView(props: {
  root: string;
  path: string;
  goto?: { line: number; col?: number; n: number };
  visible: boolean;
  onClose: () => void;
  onDirty: (dirty: boolean) => void;
  ref: (api: FileViewApi) => void;
  onReveal?: (abs: string) => void;
  /** The session tab the notes go to. */
  tabKey?: string;
}) {
  const [file, setFile] = createSignal<FileData>();
  const [error, setError] = createSignal('');
  /** Where the annotator keeps this file's notes (the key it always had). */
  const noteKey = () => 'godcli-annotations:' + props.root + '::' + props.path;
  const [dirty, setDirtyState] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [saveError, setSaveError] = createSignal('');
  /** The file changed on disk while it has unsaved changes here. */
  const [conflict, setConflict] = createSignal(false);
  const [preview, setPreview] = createSignal(false);
  const [previewHtml, setPreviewHtml] = createSignal('');
  let host!: HTMLDivElement;
  let editor: EditorHandle | undefined;
  const id = () => props.root + '::' + props.path;

  const markDirty = (d: boolean) => {
    setDirtyState(d);
    setDirty(id(), d);
    props.onDirty(d);
  };

  const mount = async (f: FileData) => {
    editor?.destroy();
    editor = undefined;
    if (f.kind !== 'text') return;
    const cm = await import('@/codeMirror');
    if (file() !== f) return;
    editor = cm.mountEditor(host, { text: f.content ?? '', fileName: f.name, onDirty: markDirty, onSave: () => void save() });
    const g = props.goto;
    if (g) editor.goto(g.line, g.col);
  };

  const load = async () => {
    setError('');
    try {
      const f = await wsApi.read(props.root, props.path);
      setFile(f);
      setConflict(false);
      setSaveError('');
      setPreview(false);
      markDirty(false);
      await mount(f);
    } catch (e) {
      setFile(undefined);
      setError(errorText(e));
    }
  };

  const save = async (force = false): Promise<boolean> => {
    const f = file();
    if (!f || !editor || saving()) return false;
    setSaving(true);
    setSaveError('');
    try {
      const text = editor.text();
      const done = await wsApi.write(props.root, props.path, { content: text, baseHash: f.hash, eol: f.eol, bom: f.bom, force });
      setFile({ ...f, ...done, content: text });
      editor.markSaved();
      setConflict(false);
      return true;
    } catch (e) {
      if (e instanceof ApiError && e.code === 'FILE_CHANGED') setConflict(true);
      else setSaveError(errorText(e));
      return false;
    } finally {
      setSaving(false);
    }
  };

  /** Looks at the disk again: an unchanged editor follows it, a changed one is told. */
  const recheck = async () => {
    const f = file();
    if (!f || f.kind !== 'text' || saving()) return;
    try {
      const now = await wsApi.read(props.root, props.path);
      if (now.hash === f.hash) return;
      if (!editor?.dirty() && now.kind === 'text') {
        setFile(now);
        editor?.reset(now.content ?? '');
      } else setConflict(true);
    } catch {
      // gone or unreadable: saving will say so
    }
  };

  props.ref({ dirty: () => dirty(), save: () => save() });
  onMount(() => void load());
  onCleanup(() => {
    editor?.destroy();
    setDirty(id(), false);
  });
  createEffect(on(() => props.goto?.n, () => props.goto && editor?.goto(props.goto.line, props.goto.col), { defer: true }));
  createEffect(on(() => props.visible, (v) => v && void recheck(), { defer: true }));
  const onFocus = () => props.visible && void recheck();
  window.addEventListener('focus', onFocus);
  onCleanup(() => window.removeEventListener('focus', onFocus));
  createEffect(() => {
    if (preview() && editor) setPreviewHtml(renderMarkdown(editor.text()));
  });

  const abs = () => absolutePath(props.root, props.path);
  const copy = () => void navigator.clipboard?.writeText(abs()).catch(() => undefined);

  return (
    <div class="ws-file">
      <header class="ws-file-head">
        <Icon name="file" size={15} />
        <span class="ws-file-path" title={abs()}>
          {props.path}
        </span>
        <Show when={dirty()}>
          <span class="ws-dirty" title={t('ws.unsaved')} aria-label={t('ws.unsaved')} />
        </Show>
        <span class="grow" />
        <Show when={file()?.kind === 'text' && isMarkdown(props.path)}>
          <div class="seg small" role="group" aria-label={t('ws.previewAria')}>
            <button type="button" aria-pressed={!preview()} onClick={() => setPreview(false)}>
              {t('ws.code')}
            </button>
            <button type="button" aria-pressed={preview()} onClick={() => setPreview(true)}>
              {t('ws.preview')}
            </button>
          </div>
        </Show>
        <Show when={file()?.kind === 'text'}>
          <button type="button" class="btn sm" classList={{ primary: dirty() }} disabled={!dirty() || saving()} onClick={() => void save()} title={t('ws.saveTitle')}>
            <Show when={saving()} fallback={<Icon name="check" size={14} />}>
              <span class="spinner" aria-hidden="true" />
            </Show>
            {t('ws.save')}
          </button>
        </Show>
        <button type="button" class="icon-btn sm" onClick={copy} aria-label={t('ws.copyPath')} title={t('ws.copyPath')}>
          <Icon name="copy" size={14} />
        </button>
        <Show when={props.onReveal}>
          <button type="button" class="icon-btn sm" onClick={() => props.onReveal?.(abs())} aria-label={t('ws.reveal')} title={t('ws.reveal')}>
            <Icon name="folder" size={14} />
          </button>
        </Show>
        <button type="button" class="icon-btn sm" onClick={() => props.onClose()} aria-label={t('ws.closeFile')} title={t('ws.closeFile')}>
          <Icon name="close" size={14} />
        </button>
      </header>
      <Show when={conflict()}>
        <div class="banner attention ws-banner" role="alert">
          <Icon name="alert" size={16} />
          <span class="banner-text">{t('ws.conflict')}</span>
          <button type="button" class="btn sm" onClick={() => void load()}>
            {t('ws.reload')}
          </button>
          <button type="button" class="btn sm danger" onClick={() => void save(true)}>
            {t('ws.overwrite')}
          </button>
        </div>
      </Show>
      <Show when={saveError() || error()}>
        <div class="banner error ws-banner" role="alert">
          <Icon name="alert" size={16} />
          <span class="banner-text">{saveError() || error()}</span>
          <Show when={error()}>
            <button type="button" class="btn sm" onClick={() => void load()}>
              {t('common.retry')}
            </button>
          </Show>
        </div>
      </Show>
      <div class="ws-file-body">
        <div ref={host} class="ws-editor" classList={{ hidden: file()?.kind !== 'text' || preview() }} />
        <Show when={preview() && file()?.kind === 'text'}>
          {/* sanitized by DOMPurify in renderMarkdown */}
          <div class="ws-md markdown" innerHTML={previewHtml()} />
        </Show>
        <Show when={file()?.kind === 'image' && file()} keyed>
          {(f) => <Annotator kind="image" src={wsApi.rawUrl(props.root, props.path, f.mtime)} label={absolutePath(props.root, props.path)} noteKey={noteKey()} tabKey={props.tabKey} />}
        </Show>
        <Show when={(file()?.kind === 'binary' || file()?.kind === 'large') && isPdf(props.path) && (file()?.size ?? 0) <= PDF_LIMIT && file()} keyed>
          {(f) => <Annotator kind="pdf" src={wsApi.rawUrl(props.root, props.path, f.mtime)} label={absolutePath(props.root, props.path)} noteKey={noteKey()} tabKey={props.tabKey} />}
        </Show>
        <Show when={(file()?.kind === 'binary' || file()?.kind === 'large') && !(isPdf(props.path) && (file()?.size ?? 0) <= PDF_LIMIT) && file()} keyed>
          {(f) => (
            <div class="ws-placeholder">
              <Icon name="file" size={28} />
              <p>{f.kind === 'large' ? t('ws.tooLarge', { size: fileSize(f.size) }) : t('ws.binary', { size: fileSize(f.size) })}</p>
              <Show when={f.size <= RAW_LIMIT}>
                <a class="btn sm" href={wsApi.rawUrl(props.root, props.path)} download={f.name}>
                  <Icon name="download" size={14} />
                  {t('ws.download')}
                </a>
              </Show>
            </div>
          )}
        </Show>
        <Show when={!file() && !error()}>
          <div class="ws-placeholder">
            <span class="spinner" aria-hidden="true" />
          </div>
        </Show>
      </div>
    </div>
  );
}
