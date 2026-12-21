import { openExternal } from '@/remote';

/**
 * Links to other sites open outside GodCLI: in the computer's browser from the
 * GodCLI window (which has no back button: a page opened in it left no way out
 * but closing the window), in a new tab in a browser elsewhere. Links inside
 * GodCLI, and those a component already handled, are left alone.
 */
export function externalUrl(href: string, origin: string): string | undefined {
  let url: URL;
  try {
    url = new URL(href, origin);
  } catch {
    return undefined;
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return undefined;
  return url.origin === origin ? undefined : url.href;
}

function onLink(e: MouseEvent) {
  // Left click, or middle click (auxclick); a component that took the click keeps it.
  if (e.defaultPrevented || (e.type === 'click' && e.button !== 0) || (e.type === 'auxclick' && e.button !== 1)) return;
  const a = e.target instanceof Element ? e.target.closest<HTMLAnchorElement>('a[href]') : null;
  if (!a || a.hasAttribute('download')) return;
  const url = externalUrl(a.href, location.origin);
  if (!url) return;
  e.preventDefault();
  openExternal(url);
}

/** Installs the handler once, for the whole page (after the components' own, which Solid puts on document). */
export function installExternalLinks() {
  window.addEventListener('click', onLink);
  window.addEventListener('auxclick', onLink);
}
