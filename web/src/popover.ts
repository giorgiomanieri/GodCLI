import { createEffect, createSignal, onCleanup } from 'solid-js';

const ITEMS = '[data-item]:not(:disabled)';

/**
 * A menu that opens under (or over) its button: a click outside, Esc or Tab
 * closes it, the arrow keys move between its items, focus returns to the button.
 */
export function usePopover() {
  const [open, setOpen] = createSignal(false);
  let root: HTMLElement | undefined;
  let trigger: HTMLElement | undefined;

  const close = (refocus = true) => {
    setOpen(false);
    if (refocus) trigger?.focus();
  };
  const onDocDown = (e: MouseEvent) => {
    if (root && e.target instanceof Node && !root.contains(e.target)) setOpen(false);
  };
  createEffect(() => {
    if (!open()) return;
    document.addEventListener('mousedown', onDocDown);
    onCleanup(() => document.removeEventListener('mousedown', onDocDown));
    // Focus the checked item, else the first one, once the menu is drawn.
    queueMicrotask(() => {
      const items = root ? Array.from(root.querySelectorAll<HTMLElement>(ITEMS)) : [];
      (items.find((el) => el.getAttribute('aria-checked') === 'true') ?? items[0])?.focus();
    });
  });

  /** For the menu's onKeyDown. */
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      // Handled here: the composer, request cards and dialogs leave it alone.
      e.preventDefault();
      e.stopPropagation();
      close();
      return;
    }
    if (e.key === 'Tab') {
      close(false);
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key) || !root) return;
    const items = Array.from(root.querySelectorAll<HTMLElement>(ITEMS));
    if (!items.length) return;
    e.preventDefault();
    const at = items.indexOf(document.activeElement as HTMLElement);
    let next = 0;
    if (e.key === 'End') next = items.length - 1;
    else if (e.key === 'ArrowDown') next = at < 0 ? 0 : (at + 1) % items.length;
    else if (e.key === 'ArrowUp') next = at < 0 ? items.length - 1 : (at - 1 + items.length) % items.length;
    items[next].focus();
  };

  return {
    open,
    toggle: () => setOpen(!open()),
    close,
    /** ref of the element that holds the button and the menu. */
    root: (el: HTMLElement) => (root = el),
    /** ref of the button. */
    trigger: (el: HTMLElement) => (trigger = el),
    onKeyDown,
  };
}
