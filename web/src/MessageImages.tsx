import { For, Show } from 'solid-js';

import { openImage } from '@/dialogs';
import { t } from '@/i18n';
import type { MessageImage } from '@/types';

/** The address of a message image: its URL, or its data inline. */
export function imageSrc(img: MessageImage): string {
  if (img.url) return img.url;
  if (img.data) return 'data:' + (img.mediaType || 'image/png') + ';base64,' + img.data;
  return '';
}

/** A message's images as thumbnails; a click shows one large. */
export function MessageImages(props: { images: MessageImage[] | undefined; align?: 'end' }) {
  const list = () => (props.images ?? []).filter((img) => imageSrc(img));
  const all = () => list().map((img, i) => ({ src: imageSrc(img), alt: t('img.alt', { n: i + 1 }) }));
  return (
    <Show when={list().length}>
      <div class="msg-images" classList={{ end: props.align === 'end' }}>
        <For each={list()}>
          {(img, i) => (
            <button type="button" class="thumb" onClick={() => openImage(imageSrc(img), t('img.alt', { n: i() + 1 }), all(), i())} aria-label={t('img.enlarge', { n: i() + 1 })}>
              <img src={imageSrc(img)} alt="" loading="lazy" />
            </button>
          )}
        </For>
      </div>
    </Show>
  );
}
