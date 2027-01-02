import { createSignal, onCleanup } from 'solid-js';

import { ApiError, upload } from '@/api';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { compressImage } from '@/imageOps';
import { askShareAsset } from '@/share';
import type { Asset } from '@/types';

/** The images the chat shows and the editor opens; any other file is attached as data. */
export const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
/** The largest attachment (as the server's maxAssetBytes). */
export const MAX_BYTES = 500 * 1024 * 1024;
/** An image over this is made smaller: the models take no larger one. */
export const MAX_IMAGE_BYTES = 10 * 1024 * 1024;
/** How many attachments one message takes (as the chat service's MaxAttachments). */
export const MAX_ATTACHMENTS = 10;

/** POST /api/assets also says the size and the name the file had. */
export type UploadedAsset = Asset & { size?: number; originalName?: string };

/**
 * A file picked for the next message: uploading, uploaded (asset) or failed (error).
 * Images have a preview and can be edited; other files show as a chip with their size.
 */
export type Attachment = { id: number; name: string; type: string; size: number; image: boolean; preview: string; asset?: UploadedAsset; error?: string };

let nextId = 0;

export const isImageType = (type: string) => IMAGE_TYPES.includes(type);

/** "12 KB" or "1.4 MB", as CodeCLI writes the size of an attached file. */
export function formatSize(size: number | undefined): string {
  if (typeof size !== 'number') return '';
  if (size < 1024) return size + ' B';
  if (size < 1024 * 1024) return Math.round(size / 1024) + ' KB';
  return (size / (1024 * 1024)).toFixed(1) + ' MB';
}

/** The files of the message being written; each is uploaded as soon as it is added. */
export function useAttachments(cwd?: () => string | undefined) {
  const [items, setItems] = createSignal<Attachment[]>([]);
  const [notice, setNotice] = createSignal('');

  const patch = (id: number, p: Partial<Attachment>) => setItems((list) => list.map((a) => (a.id === id ? { ...a, ...p } : a)));

  const add = (files: Iterable<File>) => {
    setNotice('');
    for (const f of files) {
      // An image over the limit is made smaller on this device, not refused.
      const shrink = f.size > MAX_IMAGE_BYTES && isImageType(f.type);
      if (f.size > MAX_BYTES && !shrink) {
        setNotice(t('att.tooBig', { name: f.name }));
        continue;
      }
      if (items().length >= MAX_ATTACHMENTS) {
        setNotice(t('images.att.tooMany', { n: MAX_ATTACHMENTS }));
        break;
      }
      const item = make(f);
      setItems((list) => [...list, item]);
      if (shrink) void shrinkAndSend(item.id, f);
      else send(item.id, f);
    }
  };

  const make = (f: File): Attachment => {
    const image = isImageType(f.type);
    return {
      id: ++nextId,
      name: f.name || (image ? t('att.image') : t('images.att.file')),
      type: f.type,
      size: f.size,
      image,
      preview: image ? URL.createObjectURL(f) : '',
    };
  };
  const send = (id: number, f: File) => {
    upload<UploadedAsset>('/assets', f)
      .then((asset) => {
        patch(id, { asset });
        askShareAsset(cwd?.() ?? '', asset.name, f.name);
      })
      // Away from home Cloudflare's tunnel refuses a request over 100 MB before GodCLI sees it.
      .catch((e: unknown) => patch(id, { error: e instanceof ApiError && e.status === 413 ? t('att.tunnelLimit', { name: f.name }) : errorText(e) }));
  };
  const shrinkAndSend = async (id: number, f: File) => {
    try {
      const small = await compressImage(f, MAX_IMAGE_BYTES);
      patch(id, { name: small.name, type: small.type, size: small.size });
      setNotice(t('att.compressed', { name: f.name, from: formatSize(f.size), to: formatSize(small.size) }));
      send(id, small);
    } catch {
      patch(id, { error: t('images.tooBig') });
    }
  };
  const revoke = (a: Attachment) => a.preview && URL.revokeObjectURL(a.preview);

  /** Puts an edited file where an attachment was: it is uploaded anew and the old one is dropped. */
  const replace = (id: number, f: File) => {
    const old = items().find((a) => a.id === id);
    if (!old) return;
    const item = make(f);
    revoke(old);
    setItems((list) => list.map((a) => (a.id === id ? item : a)));
    send(item.id, f);
  };

  const remove = (id: number) => {
    const found = items().find((a) => a.id === id);
    if (found) revoke(found);
    setItems((list) => list.filter((a) => a.id !== id));
  };

  const clear = () => {
    items().forEach(revoke);
    setItems([]);
    setNotice('');
  };
  onCleanup(clear);

  return {
    items,
    notice,
    setNotice,
    add,
    replace,
    remove,
    clear,
    /** The uploaded files, ready to send. */
    ready: (): UploadedAsset[] => items().flatMap((a) => (a.asset ? [a.asset] : [])),
    uploading: () => items().some((a) => !a.asset && !a.error),
  };
}

export type Attachments = ReturnType<typeof useAttachments>;

/** The image files of a paste or a drop. */
export function imageFiles(data: DataTransfer | null): File[] {
  if (!data) return [];
  return Array.from(data.files).filter((f) => f.type.startsWith('image/'));
}

/** Every file of a paste or a drop (folders, which come as empty typeless entries, are left out). */
export function droppedFiles(data: DataTransfer | null): File[] {
  if (!data) return [];
  const folders = new Set(
    Array.from(data.items ?? [])
      .map((it) => it.webkitGetAsEntry?.())
      .filter((e) => e?.isDirectory)
      .map((e) => e!.name),
  );
  return Array.from(data.files).filter((f) => !(folders.has(f.name) && !f.type));
}

/**
 * The composer that takes attachments from elsewhere (the image viewer's "Edit and attach"):
 * the one of the active session tab.
 */
const [target, setTarget] = createSignal<Attachments | undefined>();
export const attachTarget = target;

/** Called by a composer: it takes attachments while `active` is true. */
export function offerAttachTarget(a: Attachments, active: boolean) {
  if (active) setTarget(() => a);
  else if (target() === a) setTarget(undefined);
}
