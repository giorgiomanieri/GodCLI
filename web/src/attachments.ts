import { createSignal, onCleanup } from 'solid-js';

import { upload } from '@/api';
import { errorText } from '@/format';
import { t } from '@/i18n';
import type { Asset } from '@/types';

export const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
const MAX_BYTES = 10 * 1024 * 1024;

/** An image picked for the next message: uploading, uploaded (asset) or failed (error). */
export type Attachment = { id: number; name: string; preview: string; asset?: Asset; error?: string };

let nextId = 0;

/** The images of the message being written; each is uploaded as soon as it is added. */
export function useAttachments() {
  const [items, setItems] = createSignal<Attachment[]>([]);
  const [notice, setNotice] = createSignal('');

  const patch = (id: number, p: Partial<Attachment>) => setItems((list) => list.map((a) => (a.id === id ? { ...a, ...p } : a)));

  const add = (files: Iterable<File>) => {
    setNotice('');
    for (const f of files) {
      if (!IMAGE_TYPES.includes(f.type)) {
        setNotice(t('att.imageOnly', { name: f.name }));
        continue;
      }
      if (f.size > MAX_BYTES) {
        setNotice(t('att.tooBig', { name: f.name }));
        continue;
      }
      const item: Attachment = { id: ++nextId, name: f.name || t('att.image'), preview: URL.createObjectURL(f) };
      setItems((list) => [...list, item]);
      upload<Asset>('/assets', f)
        .then((asset) => patch(item.id, { asset }))
        .catch((e: unknown) => patch(item.id, { error: errorText(e) }));
    }
  };

  const remove = (id: number) => {
    const found = items().find((a) => a.id === id);
    if (found) URL.revokeObjectURL(found.preview);
    setItems((list) => list.filter((a) => a.id !== id));
  };

  const clear = () => {
    items().forEach((a) => URL.revokeObjectURL(a.preview));
    setItems([]);
    setNotice('');
  };
  onCleanup(clear);

  return {
    items,
    notice,
    setNotice,
    add,
    remove,
    clear,
    /** The uploaded images, ready to send. */
    ready: (): Asset[] => items().flatMap((a) => (a.asset ? [a.asset] : [])),
    uploading: () => items().some((a) => !a.asset && !a.error),
  };
}

export type Attachments = ReturnType<typeof useAttachments>;

/** The image files of a paste or a drop. */
export function imageFiles(data: DataTransfer | null): File[] {
  if (!data) return [];
  return Array.from(data.files).filter((f) => f.type.startsWith('image/'));
}
