/**
 * The phone's Back closes what is open over the page (menu, dialog, sheet, panel, drawer), not the app.
 * While something is open there is one extra history entry: Back takes it (the Android app and a phone's
 * browser go back in history before closing) and the topmost layer is closed as Esc would.
 * With nothing over the page, Back returns to the previous view (see useBackStep).
 */
import { createEffect, onCleanup } from 'solid-js';

// Each is the element that hears Esc (the drawer's backdrop hears a click).
const LAYERS = '[data-modal] > .modal, .menu, .msg-sheet, .side-panel, .coda-panel, .drawer-open > .backdrop';

/** The layer on top: the last one in the page that is drawn. */
function topLayer(): HTMLElement | undefined {
  return Array.from(document.querySelectorAll<HTMLElement>(LAYERS)).reverse().find((el) => el.getClientRects().length > 0);
}

/** Screens that are not layers: each gives how to leave it, or nothing when it has no way back. */
const steps = new Set<() => (() => void) | undefined>();
let changed = () => {};

export function useBackStep(step: () => (() => void) | undefined) {
  steps.add(step);
  onCleanup(() => (steps.delete(step), changed()));
  createEffect(() => (step(), changed()));
}

/** What Back would do now: close the layer on top, else leave the current screen. */
function pending(): (() => void) | undefined {
  const el = topLayer();
  if (el) return () => close(el);
  for (const step of steps) {
    const back = step();
    if (back) return back;
  }
}

function close(el: HTMLElement) {
  if (el.classList.contains('backdrop')) return el.click();
  // A screen inside a panel goes back to the panel first.
  const inner = el.querySelector<HTMLElement>('[data-back]');
  if (inner) return inner.click();
  const target = el.contains(document.activeElement) ? (document.activeElement as HTMLElement) : el;
  target.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
}

export function installBackClose() {
  const phone = window.matchMedia('(pointer: coarse), (max-width: 899px)');
  let armed = false;
  /** Our own history.back(), taking the entry away after a layer was closed on screen. */
  let leaving = false;
  let queued = false;

  const sync = () => {
    queued = false;
    if (leaving) return;
    const open = phone.matches && !!pending();
    if (open && !armed) {
      history.pushState({ godcliBack: true }, '');
      armed = true;
    } else if (!open && armed) {
      armed = false;
      leaving = true;
      history.back();
    }
  };
  const later = () => {
    if (queued) return;
    queued = true;
    requestAnimationFrame(sync);
  };

  window.addEventListener('popstate', () => {
    if (leaving) {
      leaving = false;
      return later();
    }
    if (!armed) return;
    armed = false;
    pending()?.();
    later();
  });
  changed = later;
  later();
  new MutationObserver(later).observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['class'] });
}
