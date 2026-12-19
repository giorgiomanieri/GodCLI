import { createSignal, onCleanup, onMount, Show, type JSX } from 'solid-js';

import { formatMessageTime, lazyPaused, watchNearViewport } from '@/chatView';
import { formatDate } from '@/i18n';

/**
 * A row of the chat that keeps its content only while near the visible part
 * of the scroller (CodeCLI's LazyMessageRow). A row starts with its content,
 * so it is measured as it really is; far away it gives way to an empty box of
 * the height it had, so scrolling, jumping to the latest message and loading
 * older pages see the same geometry. The box keeps `data-message-timestamp`.
 */
export function ChatViewLazyRow(props: { timestamp?: string; keep?: boolean; children: JSX.Element }) {
  let el!: HTMLDivElement;
  const [near, setNear] = createSignal(true);
  const [height, setHeight] = createSignal<number>();
  onMount(() => {
    const stop = watchNearViewport(el, (isNear) => {
      if (isNear === near()) return;
      if (!isNear) {
        // Measured now, while the content is there: a fraction of a pixel too
        // much would pull the row back into the band and make it flicker.
        const r = el.getBoundingClientRect();
        if (!r.width && !r.height) return;
        setHeight(r.height);
      }
      setNear(isNear);
    });
    onCleanup(stop);
  });
  // Find in chat and a quote's jump read the page: every row keeps its content meanwhile.
  // The newest rows (keep) are always there.
  const shown = () => near() || !!props.keep || lazyPaused();
  return (
    <div ref={el} class="cv-row" data-message-timestamp={props.timestamp || undefined} style={shown() ? undefined : { height: (height() ?? 0) + 'px' }}>
      <Show when={shown()}>{props.children}</Show>
    </div>
  );
}

/** When the message was written, shown while the pointer is on it (CodeCLI's MessageHoverTime). */
export function ChatViewTime(props: { timestamp?: string }) {
  const time = () => formatMessageTime(props.timestamp);
  return (
    <Show when={time()}>
      <time class="msg-act cv-time" dateTime={props.timestamp} title={formatDate(props.timestamp ?? '', { dateStyle: 'full', timeStyle: 'medium' })}>
        {time()}
      </time>
    </Show>
  );
}
