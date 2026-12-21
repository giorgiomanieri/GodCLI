import { createSignal, For, lazy, Show, untrack } from 'solid-js';
import { Portal } from 'solid-js/web';

import { FileTile } from '@/AttachmentFiles';
import { type Attachments, formatSize } from '@/attachments';
import { annotatable, openAnnotate, openImage } from '@/dialogs';
import { t } from '@/i18n';
import { Icon } from '@/icons';

/** The editor is loaded when first opened: it is large and most messages never use it. */
const ImageEditor = lazy(() => import('@/ImageEditor').then((m) => ({ default: m.ImageEditor })));

/**
 * The files picked for the next message, each with its state and a remove button: images as
 * thumbnails (a click edits one), other files as chips with their name and size.
 */
export function AttachmentStrip(props: { a: Attachments }) {
  const [editing, setEditing] = createSignal(0);
  /** A PDF or picture being attached, in the annotator: the notes join the same message. */
  const annotate = (id: number) => {
    const item = props.a.items().find((a) => a.id === id);
    const kind = item?.asset && annotatable(item.name, item.type);
    if (!item?.asset || !kind) return;
    openAnnotate(kind, item.image && item.preview ? item.preview : item.asset.url, item.asset.path || item.name, item.name);
  };
  const canAnnotate = (id: number) => {
    const item = props.a.items().find((a) => a.id === id);
    return !!item?.asset && !!annotatable(item.name, item.type);
  };
  const open = (id: number) => {
    const item = props.a.items().find((a) => a.id === id);
    if (!item) return;
    // An animated GIF would lose its frames in the editor: it is only shown.
    if (item.type === 'image/gif') openImage(item.preview, item.name);
    else setEditing(id);
  };
  return (
    <>
      <Show when={props.a.items().length || props.a.notice()}>
        <div class="attachments">
          <For each={props.a.items()}>
            {(item) => (
              <Show
                when={item.image}
                fallback={
                  <div class="file-chip attachment-file" classList={{ failed: !!item.error, busy: !item.asset && !item.error }} title={item.error ? item.name + ': ' + item.error : item.name}>
                    <FileTile name={item.name} />
                    <span class="file-text">
                      <span class="file-name">{item.name}</span>
                      <span class="file-size">{item.error ? item.error : formatSize(item.size)}</span>
                    </span>
                    <Show when={!item.asset && !item.error}>
                      <span class="file-action" aria-label={t('common.loadingAria')}>
                        <span class="spinner" aria-hidden="true" />
                      </span>
                    </Show>
                    <Show when={item.error}>
                      <span class="file-action" aria-label={t('att.errorAria', { error: item.error ?? '' })}>
                        <Icon name="alert" size={15} />
                      </span>
                    </Show>
                    <Show when={canAnnotate(item.id)}>
                      <button type="button" class="file-action file-annotate" onClick={() => annotate(item.id)} aria-label={t('ann.openNamed', { name: item.name })} title={t('ann.open')}>
                        <Icon name="note" size={15} />
                      </button>
                    </Show>
                    <button type="button" class="attachment-remove" onClick={() => props.a.remove(item.id)} aria-label={t('att.removeAria', { name: item.name })} title={t('att.remove')}>
                      <Icon name="close" size={12} />
                    </button>
                  </div>
                }
              >
                <div class="attachment" classList={{ failed: !!item.error, busy: !item.asset && !item.error }} title={item.error ? item.name + ': ' + item.error : item.name}>
                  <button type="button" class="attachment-img" onClick={() => open(item.id)} aria-label={t(item.type === 'image/gif' ? 'att.enlarge' : 'images.edit', { name: item.name })}>
                    <img src={item.preview} alt="" />
                  </button>
                  <Show when={item.type !== 'image/gif' && item.asset}>
                    <span class="attachment-edit" aria-hidden="true">
                      <Icon name="edit" size={11} />
                    </span>
                  </Show>
                  <Show when={canAnnotate(item.id)}>
                    <button type="button" class="attachment-annotate" onClick={() => annotate(item.id)} aria-label={t('ann.openNamed', { name: item.name })} title={t('ann.open')}>
                      <Icon name="note" size={11} />
                    </button>
                  </Show>
                  <Show when={!item.asset && !item.error}>
                    <span class="attachment-state" aria-label={t('common.loadingAria')}>
                      <span class="spinner" aria-hidden="true" />
                    </span>
                  </Show>
                  <Show when={item.error}>
                    <span class="attachment-state" aria-label={t('att.errorAria', { error: item.error ?? '' })}>
                      <Icon name="alert" size={16} />
                    </span>
                  </Show>
                  <button type="button" class="attachment-remove" onClick={() => props.a.remove(item.id)} aria-label={t('att.removeAria', { name: item.name })} title={t('att.remove')}>
                    <Icon name="close" size={12} />
                  </button>
                </div>
              </Show>
            )}
          </For>
          <Show when={props.a.notice()}>
            <span class="attachment-notice" role="alert">
              {props.a.notice()}
            </span>
          </Show>
        </div>
      </Show>
      {/* Keyed by the attachment's number, so an upload finishing in the background does not restart the editor. */}
      <Show when={editing()} keyed>
        {(id) => {
          const item = untrack(() => props.a.items().find((a) => a.id === id));
          return (
            item && (
              <Portal>
                <ImageEditor
                  src={item.preview}
                  name={item.name}
                  onClose={() => setEditing(0)}
                  onSave={(file) => {
                    props.a.replace(id, file);
                    setEditing(0);
                  }}
                />
              </Portal>
            )
          );
        }}
      </Show>
    </>
  );
}
