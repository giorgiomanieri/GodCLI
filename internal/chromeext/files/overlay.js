// What the person sees on a page while an agent works there: a glow around it and the agent's cursor.
//
// It runs in a JavaScript world of the extension's own, takes no click and no focus, and is not in the
// pictures the agent takes. It is on a short lease the worker renews, so nothing stays on the page when the
// agent, GodCLI or the debugger goes away.

const MOVE_MS = 320;

/**
 * Runs in the page (as text: it can use nothing from outside). `a`: lease (ms), x and y (where the cursor
 * goes), at (where it was on the page before), press, follow (go to the field that took the focus), hide, off,
 * bare (the glow only, no cursor).
 * Says whether the cursor moved.
 */
function agentOverlay(a) {
  let o = globalThis.godcliOverlay;
  const end = () => {
    clearTimeout(o?.timer);
    o?.host.remove();
    globalThis.godcliOverlay = undefined;
  };
  if (a.off) return end();
  if (!document.documentElement) return false;
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  if (!o || !o.host.isConnected) {
    if (o) end();
    // Styles set one by one and no markup: a page's security policy may refuse both.
    const box = (tag, css) => {
      const e = document.createElement(tag);
      e.style.cssText = css;
      return e;
    };
    const host = box('godcli-agent', 'all:initial;display:block;position:fixed;inset:0;width:100%;height:100%;max-width:none;max-height:none;margin:0;padding:0;border:0;background:none;overflow:hidden;pointer-events:none;z-index:2147483647');
    host.setAttribute('aria-hidden', 'true');
    const root = host.attachShadow({ mode: 'closed' });
    const glow = box('div', 'position:absolute;inset:0;box-shadow:inset 0 0 0 3px rgba(109,92,246,.95),inset 0 0 70px 10px rgba(109,92,246,.5)');
    const cursor = box('div', 'position:absolute;left:0;top:0;width:26px;height:26px;filter:drop-shadow(0 2px 4px rgba(0,0,0,.45))' + (still ? '' : ';transition:transform ' + a.move + 'ms cubic-bezier(.3,.7,.3,1)'));
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('viewBox', '0 0 26 26');
    const arrow = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    for (const [k, v] of Object.entries({ d: 'M2 2 L2 20.5 L7 16 L10.4 23.6 L14 22 L10.7 14.6 L17.5 14.2 Z', fill: '#6d5cf6', stroke: '#fff', 'stroke-width': '1.6', 'stroke-linejoin': 'round' })) arrow.setAttribute(k, v);
    svg.append(arrow);
    cursor.append(svg);
    if (a.bare) cursor.style.display = 'none';
    // A page that styles every ::backdrop would lay its veil under ours.
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(':host::backdrop{display:none!important}');
    root.adoptedStyleSheets = [sheet];
    root.append(glow, cursor);
    document.documentElement.append(host);
    host.popover = 'manual';
    if (!still) glow.animate({ opacity: [1, 0.55, 1] }, { duration: 2400, iterations: Infinity });
    o = globalThis.godcliOverlay = { host, root, cursor, box, x: a.at?.x ?? innerWidth / 2, y: a.at?.y ?? innerHeight / 2, focus: document.activeElement };
    // The tip of the arrow is 2px inside its box.
    o.place = () => (o.cursor.style.transform = 'translate(' + (o.x - 2) + 'px,' + (o.y - 2) + 'px)');
    o.place();
    cursor.getBoundingClientRect(); // so that the first move is a move
  }
  clearTimeout(o.timer);
  o.timer = setTimeout(end, a.lease);
  // Above the page's own dialogs too: the last one shown is on top.
  try {
    const open = o.host.matches(':popover-open');
    if (open && document.querySelector(':modal,:popover-open:not(godcli-agent)')) o.host.hidePopover();
    if (!o.host.matches(':popover-open')) o.host.showPopover();
  } catch {
    /* the z-index is enough on most pages */
  }
  if (a.hide !== undefined) {
    o.host.style.visibility = a.hide ? 'hidden' : 'visible';
    // The picture is taken once the page was painted without it. A page nobody sees paints nothing.
    if (a.hide) return new Promise((done) => {
      requestAnimationFrame(() => requestAnimationFrame(() => done(false)));
      setTimeout(done, 150, false);
    });
    return false;
  }
  let { x, y } = a;
  if (a.follow) {
    const f = document.activeElement;
    if (f && f !== o.focus && f !== document.body && f.tagName !== 'IFRAME') {
      const r = f.getBoundingClientRect();
      x = Math.min(Math.max(r.left + Math.min(r.width / 2, 120), 0), innerWidth);
      y = Math.min(Math.max(r.top + r.height / 2, 0), innerHeight);
    }
    o.focus = f;
  }
  const moved = x !== undefined && (Math.abs(x - o.x) > 1 || Math.abs(y - o.y) > 1);
  if (moved) {
    o.x = x;
    o.y = y;
    o.place();
  }
  if (a.press) {
    o.focus = undefined;
    const ring = o.box('div', 'position:absolute;width:44px;height:44px;border-radius:50%;box-sizing:border-box;border:3px solid #6d5cf6;background:rgba(109,92,246,.25);left:' + (o.x - 22) + 'px;top:' + (o.y - 22) + 'px');
    o.root.append(ring);
    ring.animate({ transform: ['scale(.2)', 'scale(1)'], opacity: [1, 0] }, { duration: 500, easing: 'ease-out' });
    setTimeout(() => ring.remove(), 480);
  }
  // Without animations it jumps there, and the person is still given the time to see where.
  return moved && !document.hidden;
}
