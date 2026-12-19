import { createSignal, For, onCleanup, onMount, type JSX } from 'solid-js';

import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { providerLabel, type Provider } from '@/types';

/** Key names that differ between languages; every other key is written as it is. */
const KEY_NAMES: Record<string, Key> = { Ctrl: 'key.ctrl', Enter: 'key.enter', Shift: 'key.shift', Esc: 'key.esc' };

/** Keys written as "Ctrl+K" (Enter, Shift, Ctrl and Esc are named in the current language), each in its own keycap. */
export function Kbd(props: { keys: string }) {
  return (
    <span class="keys">
      <For each={props.keys.split('+')}>{(k) => <kbd>{KEY_NAMES[k] ? t(KEY_NAMES[k]) : k}</kbd>}</For>
    </span>
  );
}

export function ProviderBadge(props: { provider: Provider }) {
  return <span class={'badge ' + props.provider}>{providerLabel[props.provider]}</span>;
}

export function ProviderDot(props: { provider: Provider }) {
  return <span class={'dot ' + props.provider} aria-hidden="true" />;
}

/** A link shown whole and selectable, with a button that copies it. */
export function CopyLink(props: { value: string; label: string }) {
  const [copied, setCopied] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(props.value);
      setCopied(true);
      clearTimeout(timer);
      timer = setTimeout(() => setCopied(false), 1500);
    } catch {
      /* the clipboard is not available: the link stays selectable */
    }
  };
  return (
    <div class="copy-link">
      <code class="copy-link-text" title={props.value}>
        {props.value}
      </code>
      <button type="button" class="btn sm" onClick={() => void copy()} aria-label={props.label}>
        <Icon name={copied() ? 'check' : 'copy'} size={14} />
        {copied() ? t('chat.copied') : t('chat.copy')}
      </button>
    </div>
  );
}

/** A panel shown as its own dialog, or as a section inside another one (the settings window). */
export function PanelFrame(props: { embedded?: boolean; label: string; class: string; onClose: () => void; children: JSX.Element }) {
  return props.embedded ? (
    <section class={'panel-embedded ' + props.class} aria-label={props.label}>
      {props.children}
    </section>
  ) : (
    <Modal label={props.label} class={'dialog ' + props.class} onClose={props.onClose}>
      {props.children}
    </Modal>
  );
}

const FOCUSABLE = 'input, textarea, button:not(:disabled), [href], [tabindex]:not([tabindex="-1"])';

/** A dialog over the page: Esc or a click outside closes it, Tab stays inside, focus returns where it was. */
export function Modal(props: { label: string; onClose: () => void; class?: string; children: JSX.Element }) {
  let panel!: HTMLDivElement;
  const previous = document.activeElement;
  onMount(() => (panel.querySelector<HTMLElement>(FOCUSABLE) ?? panel).focus());
  onCleanup(() => {
    if (previous instanceof HTMLElement && previous.isConnected) previous.focus();
  });
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.defaultPrevented) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      props.onClose();
      return;
    }
    if (e.key !== 'Tab') return;
    const items = Array.from(panel.querySelectorAll<HTMLElement>(FOCUSABLE));
    if (!items.length) return;
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  };
  return (
    <div class="overlay" data-modal onMouseDown={(e) => e.target === e.currentTarget && props.onClose()}>
      <div ref={panel} class={'modal ' + (props.class ?? '')} role="dialog" aria-modal="true" aria-label={props.label} tabIndex={-1} onKeyDown={onKeyDown}>
        {props.children}
      </div>
    </div>
  );
}
