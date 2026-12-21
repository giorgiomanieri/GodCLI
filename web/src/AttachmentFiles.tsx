import { createSignal, For, Show } from 'solid-js';

import { api } from '@/api';

import { formatSize } from '@/attachments';
import { annotatable, openAnnotate } from '@/dialogs';
import { t } from '@/i18n';
import { Icon } from '@/icons';

/** A file attached to a user message, as the transcript reader finds it in a <files_input> block. */
export type MessageFile = { path: string; name?: string; size?: number };

/** The stored name of an upload: what GET /api/assets/{name} serves. */
const STORED = /^[0-9]{13}-[0-9a-f]{16}-([A-Za-z0-9._-]{1,100})$/;

const baseName = (p: string) => p.split(/[\\/]/).pop() ?? '';

/** The name to show: the original one, else the stored one without its prefix. */
export function fileLabel(f: MessageFile): string {
  if (f.name) return f.name;
  const base = baseName(f.path);
  return STORED.exec(base)?.[1] ?? base;
}

/** "PDF", "TXT"…: the kind of file, shown in its tile (at most 4 letters). */
export function fileKind(name: string): string {
  const m = /\.([a-z0-9]{1,8})$/i.exec(name);
  return m ? m[1].slice(0, 4).toUpperCase() : '';
}

/** The tile of a file chip: a page with the file's kind under it. */
export function FileTile(props: { name: string }) {
  return (
    <span class="file-tile" aria-hidden="true">
      <Icon name="file" size={18} />
      <Show when={fileKind(props.name)}>
        <span class="file-kind">{fileKind(props.name)}</span>
      </Show>
    </span>
  );
}

/** Saves an attached file under its own name (only uploads in the assets folder can be fetched). */
async function download(f: MessageFile, name: string) {
  const res = await fetch('/api/assets/' + encodeURIComponent(baseName(f.path)), { credentials: 'same-origin' });
  if (!res.ok) throw new Error(String(res.status));
  const url = URL.createObjectURL(await res.blob());
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

/** The file as the agent is told of it: its path on this computer, else its name. */
export const agentPath = (path: string | undefined, name: string) => (path && /^([a-zA-Z]:[\\/]|\\\\|\/(?!api\/))/.test(path) ? path : name);

function MessageFileChip(props: { file: MessageFile }) {
  const [busy, setBusy] = createSignal(false);
  const [failed, setFailed] = createSignal(false);
  const name = () => fileLabel(props.file);
  const stored = () => STORED.test(baseName(props.file.path));
  const src = () => '/api/assets/' + encodeURIComponent(baseName(props.file.path));
  /** A PDF opens in the annotator (its window can still download it). */
  const pdf = () => stored() && annotatable(name()) === 'pdf';
  const save = async () => {
    if (pdf()) return openAnnotate('pdf', src(), agentPath(props.file.path, name()), name());
    if (!stored() || busy()) return;
    setBusy(true);
    setFailed(false);
    try {
      await download(props.file, name());
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  };
  /** A file that is not a PDF opens in the computer's program for it, from the window on this computer. */
  const canOpen = () => onThisComputer() && !pdf() && (stored() || /^([a-zA-Z]:[\\/]|\\\\)/.test(props.file.path));
  return (
    <span class="msg-file-wrap">
      <button
        type="button"
        class="file-chip msg-file"
        classList={{ failed: failed() }}
        onClick={() => void save()}
        disabled={!stored() || busy()}
        aria-label={pdf() ? t('ann.openNamed', { name: name() }) : t('images.att.download', { name: name() })}
        title={failed() ? t('images.att.downloadFailed') : pdf() ? t('ann.open') : props.file.path}
      >
        <FileTile name={name()} />
        <span class="file-text">
          <span class="file-name">{name()}</span>
          <span class="file-size">{failed() ? t('images.att.downloadFailed') : formatSize(props.file.size) || t('images.att.file')}</span>
        </span>
        <Show when={stored()}>
          <span class="file-action" classList={{ busy: busy() }} aria-hidden="true">
            <Icon name={pdf() ? 'note' : 'download'} size={15} />
          </span>
        </Show>
      </button>
      <Show when={canOpen()}>
        <OpenButton file={props.file} name={name()} />
      </Show>
    </span>
  );
}

/** True in the window of the computer GodCLI runs on: only there a file opens in the computer's own programs. */
const onThisComputer = () => ['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname);

/** "Open with the default program": a DWG in AutoCAD, say. Uploads go by their stored name, other files by their path. */
function OpenButton(props: { file: MessageFile; name: string }) {
  const [state, setState] = createSignal<'' | 'busy' | 'failed'>('');
  const [why, setWhy] = createSignal('');
  const open = async () => {
    if (state() === 'busy') return;
    setState('busy');
    const base = baseName(props.file.path);
    try {
      await api('/open-file', { method: 'POST', json: STORED.test(base) ? { asset: base } : { path: props.file.path } });
      setState('');
    } catch (e) {
      setWhy(e instanceof Error ? e.message : String(e));
      setState('failed');
    }
  };
  return (
    <button
      type="button"
      class="icon-btn sm msg-file-open"
      classList={{ failed: state() === 'failed' }}
      disabled={state() === 'busy'}
      onClick={() => void open()}
      aria-label={t('images.att.openWithNamed', { name: props.name })}
      title={state() === 'failed' ? t('images.att.openFailed') + (why() ? '\n' + why() : '') : t('images.att.openWith')}
    >
      <Icon name={state() === 'failed' ? 'alert' : 'external'} size={15} />
    </button>
  );
}

/** The files attached to a user message, as downloadable chips (CodeCLI's ChatMessageFiles). */
export function MessageFiles(props: { files: MessageFile[] | undefined; align?: 'end' }) {
  return (
    <Show when={props.files?.length}>
      <div class="msg-files" classList={{ end: props.align === 'end' }}>
        <For each={props.files}>{(f) => <MessageFileChip file={f} />}</For>
      </div>
    </Show>
  );
}
