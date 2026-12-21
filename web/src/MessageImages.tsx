import { For, Show } from 'solid-js';

import { MessageFiles } from '@/AttachmentFiles';
import { IMAGE_TYPES } from '@/attachments';

import { openImage } from '@/dialogs';
import { t } from '@/i18n';
import type { MessageImage } from '@/types';

/** The stored name of an uploaded image: what GET /api/assets/{name} serves. */
const STORED_IMAGE = /^[0-9]{13}-[0-9a-f]{16}\.(?:png|jpg|webp|gif)$/;

/** The address of a message image: its URL, its data inline, or the upload its path names. */
export function imageSrc(img: MessageImage): string {
  if (img.url) return img.url;
  if (img.data) return 'data:' + (img.mediaType || 'image/png') + ';base64,' + img.data;
  const name = img.path?.split(/[\\/]/).pop() ?? '';
  if (STORED_IMAGE.test(name)) return '/api/assets/' + encodeURIComponent(name);
  return '';
}

/** An upload that is not a picture (a message being sent lists its files with its images). */
const isFile = (img: MessageImage) => !!img.url?.startsWith('/api/assets/') && !!img.mediaType && !IMAGE_TYPES.includes(img.mediaType);

/** A message's images as thumbnails; a click shows one large. Attached files show as chips. */
export function MessageImages(props: { images: MessageImage[] | undefined; align?: 'end' }) {
  const list = () => (props.images ?? []).filter((img) => !isFile(img) && imageSrc(img));
  const files = () => (props.images ?? []).filter(isFile).map((img) => ({ path: img.url ?? '' }));
  const all = () => list().map((img, i) => ({ src: imageSrc(img), alt: t('img.alt', { n: i + 1 }), path: img.path }));
  return (
    <>
      <MessageFiles files={files()} align={props.align} />
      <Show when={list().length}>
        <div class="msg-images" classList={{ end: props.align === 'end' }}>
          <For each={list()}>
            {(img, i) => (
              <button type="button" class="thumb" onClick={() => openImage(imageSrc(img), t('img.alt', { n: i() + 1 }), all(), i())} aria-label={t('img.enlarge', { n: i() + 1 })}>
                <img src={imageSrc(img)} alt="" loading="lazy" onError={(e) => ((e.currentTarget.parentElement as HTMLElement).hidden = true)} />
              </button>
            )}
          </For>
        </div>
      </Show>
    </>
  );
}
