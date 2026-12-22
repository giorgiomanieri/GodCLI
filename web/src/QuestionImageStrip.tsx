import { createSignal, For, onCleanup, Show } from 'solid-js';

import { openImage } from '@/dialogs';
import { t } from '@/i18n';
import { fileName, isVideoPath } from '@/questionImages';

/** Waits before asking again for a missing image: the transcript that names it may still be on its way to the disk. */
const RETRY_DELAYS_MS = [500, 1500, 3000];

/** The address of a local image a session names (internal/server/question_images_routes.go). */
export function questionImageUrl(provider: string, sessionId: string, path: string, attempt = 0): string {
  const q = new URLSearchParams({ provider, sessionId, path });
  if (attempt > 0) q.set('try', String(attempt));
  return '/api/question-images?' + q.toString();
}

/**
 * The images of a question as thumbnails under it; a click shows one large,
 * with the arrows moving between them. One that cannot be loaded is left out.
 */
export function QuestionImageStrip(props: { provider: string; sessionId: string; paths: string[] }) {
  const [attempts, setAttempts] = createSignal<Record<string, number>>({});
  const [failed, setFailed] = createSignal<Record<string, true>>({});
  const timers = new Set<number>();
  onCleanup(() => timers.forEach((id) => clearTimeout(id)));

  const src = (path: string) => questionImageUrl(props.provider, props.sessionId, path, attempts()[path] ?? 0);
  const shown = () => props.paths.filter((p) => !failed()[p]);
  const missing = (path: string) => {
    const n = attempts()[path] ?? 0;
    if (n >= RETRY_DELAYS_MS.length) {
      setFailed({ ...failed(), [path]: true });
      return;
    }
    const id = window.setTimeout(() => {
      timers.delete(id);
      setAttempts({ ...attempts(), [path]: n + 1 });
    }, RETRY_DELAYS_MS[n]);
    timers.add(id);
  };
  const open = (i: number) => {
    const pictures = shown().filter((p) => !isVideoPath(p));
    const list = pictures.map((p) => ({ src: src(p), alt: fileName(p) }));
    const n = pictures.indexOf(shown()[i]);
    openImage(list[n].src, list[n].alt, list, n);
  };

  return (
    <Show when={props.sessionId && shown().length}>
      <div class="question-images">
        <div class="question-images-row">
          <For each={shown()}>
            {(path, i) => (
              <Show
                when={!isVideoPath(path)}
                fallback={<video class="question-video" src={src(path)} controls playsinline preload="metadata" title={path} onError={() => missing(path)} />}
              >
              <button type="button" class="thumb" title={path} aria-label={t('more.openImage', { name: fileName(path) })} onClick={() => open(i())}>
                <img src={src(path)} alt="" loading="lazy" onError={() => missing(path)} />
              </button>
              </Show>
            )}
          </For>
        </div>
      </div>
    </Show>
  );
}
