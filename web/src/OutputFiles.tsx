import { createResource, For, Show } from 'solid-js';

import { api } from '@/api';
import { FileTile } from '@/AttachmentFiles';
import { formatSize } from '@/attachments';
import { annotatable, openAnnotate, openImage } from '@/dialogs';
import { insideFolder, onThisComputer, statPath, type FsEntry } from '@/fsStat';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { wsApi } from '@/workspaceApi';

/** At most this many cards under one answer: the rest are named in a line. */
export const MAX_CARDS = 10;

// Code, plain text and the agent's own notes are read in the Files view and the work rows: no card for them.
const SKIP = new Set(
  ('go ts tsx js jsx mjs cjs json jsonc css scss less html htm vue svelte rs py rb java kt kts c h cpp hpp cc cs swift php sql ' +
    'yaml yml toml ini cfg env xml sh bash ps1 psm1 bat cmd lock mod sum gradle lua dart ex exs erl scala r pl proto graphql md mdx txt log map snap gitignore').split(' '),
);
const extOf = (p: string) => /\.([A-Za-z0-9]{1,10})$/.exec(p)?.[1]?.toLowerCase() ?? '';
const MEDIA = /\.(png|jpe?g|gif|webp|bmp|avif|ico|mp4|m4v|webm|mov|ogv|mp3|wav|ogg|oga|m4a|flac|pdf)$/i;
const baseName = (p: string) => p.split(/[\\/]/).pop() ?? p;

/** A file the agent wrote that deserves a card: not code. */
export const isDeliverable = (path: string) => !SKIP.has(extOf(path)) && !/[\\/]\.git[\\/]/.test(path);

function OutputCard(props: { entry: FsEntry; cwd: string }) {
  const name = () => baseName(props.entry.path);
  const rel = () => insideFolder(props.entry.path, props.cwd);
  // Inside the project, the workspace serves it; outside (an agent's captures elsewhere), only media and PDFs.
  const raw = () =>
    rel()
      ? wsApi.rawUrl(props.cwd, rel()!, props.entry.mtime)
      : MEDIA.test(name())
        ? '/api/fs/media?path=' + encodeURIComponent(props.entry.path) + '&v=' + props.entry.mtime
        : '';
  const kind = () => annotatable(name());
  const local = onThisComputer();
  const open = () => {
    const k = kind();
    if (k === 'pdf' && raw()) return openAnnotate('pdf', raw(), props.entry.path, name());
    if (k === 'image' && raw()) return openImage(raw(), name());
    if (local) return void api('/open-file', { method: 'POST', json: { path: props.entry.path } }).catch(() => undefined);
    if (raw()) {
      const a = document.createElement('a');
      a.href = raw();
      a.download = name();
      document.body.appendChild(a);
      a.click();
      a.remove();
    }
  };
  const usable = () => local || !!raw();
  const isVideo = () => /\.(mp4|m4v|webm|mov|ogv)$/i.test(name());
  return (
    <span class="msg-file-wrap" classList={{ 'with-preview': !!raw() && (kind() === 'image' || isVideo()) }}>
      <Show when={raw() && kind() === 'image'}>
        <button type="button" class="out-preview" onClick={open} title={props.entry.path} aria-label={t('out.open', { name: name() })}>
          <img src={raw()} alt={name()} loading="lazy" />
        </button>
      </Show>
      <Show when={raw() && isVideo()}>
        <video class="out-preview" src={raw()} controls preload="metadata" title={props.entry.path} />
      </Show>
      <button type="button" class="file-chip msg-file out-file" disabled={!usable()} onClick={open} title={props.entry.path} aria-label={t('out.open', { name: name() })}>
        <FileTile name={name()} />
        <span class="file-text">
          <span class="file-name">{name()}</span>
          <span class="file-size">{formatSize(props.entry.size)}</span>
        </span>
        <span class="file-action" aria-hidden="true">
          <Icon name={kind() === 'pdf' ? 'note' : kind() === 'image' ? 'image' : local ? 'external' : 'download'} size={15} />
        </span>
      </button>
      <Show when={local}>
        <button
          type="button"
          class="icon-btn sm msg-file-open"
          onClick={() => void api('/desktop/reveal', { method: 'POST', json: { path: props.entry.path } }).catch(() => undefined)}
          aria-label={t('out.reveal', { name: name() })}
          title={t('out.revealHint')}
        >
          <Icon name="folder" size={15} />
        </button>
      </Show>
    </span>
  );
}

/**
 * The files an agent wrote in a turn (not code), as cards under its answer: a click opens
 * one (PDF in the annotator, picture in the viewer, anything else in its Windows program;
 * from a phone it downloads). Files deleted since are left out; at most MAX_CARDS show.
 */
export function OutputFiles(props: { paths: string[]; cwd: string; attached?: boolean }) {
  const [entries] = createResource(
    // What the agent attached shows whatever its type.
    () => (props.attached ? props.paths : props.paths.filter(isDeliverable)).join('\n'),
    async (key) => {
      const list = await Promise.all(key.split('\n').filter(Boolean).map((p) => statPath(p)));
      // One card per file, even when it was both written and named, or found by two ways.
      const seen = new Set<string>();
      return list.filter((e): e is FsEntry => {
        if (e?.kind !== 'file') return false;
        const k = e.path.toLowerCase().replace(/\\/g, '/');
        if (seen.has(k)) return false;
        seen.add(k);
        return true;
      });
    },
  );
  const shown = () => (entries() ?? []).slice(0, MAX_CARDS);
  const rest = () => (entries() ?? []).slice(MAX_CARDS);
  return (
    <Show when={shown().length}>
      <div class="msg-files out-files" role="group" aria-label={t('out.files')}>
        <For each={shown()}>{(e) => <OutputCard entry={e} cwd={props.cwd} />}</For>
        <Show when={rest().length}>
          <span class="out-more muted" title={rest().map((e) => e.path).join('\n')}>
            {t('out.more', { n: rest().length })}
          </span>
        </Show>
      </div>
    </Show>
  );
}
