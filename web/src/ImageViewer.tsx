import { createEffect, createMemo, createSignal, lazy, on, onCleanup, onMount, Show } from 'solid-js';
import { Portal } from 'solid-js/web';

import { agentPath } from '@/AttachmentFiles';
import { attachTarget } from '@/attachments';
import { openAnnotate } from '@/dialogs';

import { t } from '@/i18n';
import { Icon } from '@/icons';
import { ImgIcon } from '@/ImageIcons';
import { clamp, clampPan, newCanvas, zoomAround } from '@/imageOps';
import { Modal } from '@/ui';

/** path: the picture's file on this computer, when known (what the agent is told of it in notes). */
export type ViewImage = { src: string; alt: string; path?: string };

/** The editor is loaded when first opened, as in the composer. */
const ImageEditor = lazy(() => import('@/ImageEditor').then((m) => ({ default: m.ImageEditor })));

type View = { s: number | null; tx: number; ty: number };
const FIT: View = { s: null, tx: 0, ty: 0 };

/** The picture's bytes. A data: address is decoded here: the page's policy (connect-src) refuses to fetch it. */
async function imageBlob(src: string): Promise<Blob> {
  const data = /^data:([^;,]*);base64,/.exec(src);
  if (data) return new Blob([Uint8Array.from(atob(src.slice(data[0].length)), (c) => c.charCodeAt(0))], { type: data[1] });
  const res = await fetch(src);
  if (!res.ok) throw new Error('fetch');
  return await res.blob();
}

/** A PNG of any picture the page can show, for the clipboard (which only takes PNG everywhere). */
async function pngBlob(src: string): Promise<Blob> {
  const blob = await imageBlob(src);
  if (blob.type === 'image/png') return blob;
  const bmp = await createImageBitmap(blob);
  const c = newCanvas(bmp.width, bmp.height);
  c.getContext('2d')?.drawImage(bmp, 0, 0);
  bmp.close();
  return await new Promise<Blob>((resolve, reject) => c.toBlob((b) => (b ? resolve(b) : reject(new Error('encode'))), 'image/png'));
}

const EXT: Record<string, string> = { 'image/png': 'png', 'image/jpeg': 'jpg', 'image/webp': 'webp', 'image/gif': 'gif' };

/** Saves the picture as a file named after its caption. */
async function saveImage(src: string, alt: string) {
  const name = alt.replace(/[\\/:*?"<>|]+/g, '_').trim() || 'image';
  let href = src;
  let ext = '';
  let made = '';
  try {
    const blob = await imageBlob(src);
    ext = EXT[blob.type] ?? '';
    made = URL.createObjectURL(blob);
    href = made;
  } catch {
    // the address itself is saved
  }
  const a = document.createElement('a');
  a.href = href;
  a.download = /\.(png|jpe?g|webp|gif)$/i.test(name) ? name : name + '.' + (ext || 'png');
  document.body.appendChild(a);
  a.click();
  a.remove();
  if (made) setTimeout(() => URL.revokeObjectURL(made), 10_000);
}

/**
 * A picture full screen: wheel, pinch and double-click to zoom, drag to move, copy and
 * download; with several pictures (one message's images) the arrows move between them.
 * "Edit and attach" opens the picture in the image editor and adds the result to the
 * attachments of the active tab's composer, ready to send.
 */
export function ImageViewer(props: { src: string; alt: string; list?: ViewImage[]; index?: number; onClose: () => void }) {
  const list = (): ViewImage[] => (props.list?.length ? props.list : [{ src: props.src, alt: props.alt }]);
  const [idx, setIdx] = createSignal(clamp(props.index ?? 0, 0, list().length - 1));
  const cur = () => list()[idx()] ?? { src: props.src, alt: props.alt };
  const [nat, setNat] = createSignal({ w: 0, h: 0 });
  const [size, setSize] = createSignal({ w: 0, h: 0 });
  const [view, setView] = createSignal<View>(FIT);
  const [status, setStatus] = createSignal('');
  const [broken, setBroken] = createSignal(false);
  let stage!: HTMLDivElement;
  let img: HTMLImageElement | undefined;
  let statusTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(statusTimer));

  const fitScale = createMemo(() => {
    const n = nat();
    const s = size();
    return n.w && s.w ? Math.min(s.w / n.w, s.h / n.h, 1) : 1;
  });
  const maxScale = () => Math.max(8, fitScale() * 8);
  const scale = () => view().s ?? fitScale();

  const say = (text: string) => {
    setStatus(text);
    clearTimeout(statusTimer);
    statusTimer = setTimeout(() => setStatus(''), 3000);
  };

  /** Sets the scale, keeping the picture point under (px, py) (from the stage's centre) where it is. */
  function zoomTo(next: number, px = 0, py = 0, extraX = 0, extraY = 0) {
    const s0 = scale();
    const s1 = clamp(next, fitScale(), maxScale());
    if (s1 <= fitScale() * 1.001) {
      setView(FIT);
      return;
    }
    const v = view();
    const p = zoomAround(s0, s1, v.tx, v.ty, px, py);
    const n = nat();
    const z = size();
    setView({ s: s1, tx: clampPan(p.tx + extraX, n.w * s1, z.w), ty: clampPan(p.ty + extraY, n.h * s1, z.h) });
  }
  const zoomBy = (k: number, px = 0, py = 0) => zoomTo(scale() * k, px, py);

  function panBy(dx: number, dy: number) {
    const v = view();
    if (v.s === null) return;
    const n = nat();
    const z = size();
    setView({ s: v.s, tx: clampPan(v.tx + dx, n.w * v.s, z.w), ty: clampPan(v.ty + dy, n.h * v.s, z.h) });
  }

  function toggleZoom(px: number, py: number) {
    if (scale() > fitScale() * 1.05) setView(FIT);
    else zoomTo(fitScale() < 0.99 ? 1 : fitScale() * 2.5, px, py);
  }

  const go = (to: number) => {
    const n = list().length;
    if (n < 2) return;
    setIdx((to + n) % n);
  };
  createEffect(
    on(idx, () => {
      setMenu(undefined);
      setView(FIT);
      setNat({ w: 0, h: 0 });
      setBroken(false);
    }, { defer: true }),
  );

  async function copy() {
    if (!navigator.clipboard?.write || typeof ClipboardItem === 'undefined') {
      say(t('images.view.copyUnavailable'));
      return;
    }
    try {
      // The item takes a promise, so the browser still counts this as the click's own action.
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': pngBlob(cur().src) })]);
      say(t('images.view.copied'));
    } catch {
      say(t('images.view.copyFailed'));
    }
  }

  // The window has no context menu of its own (WebView2), so the picture has this one.
  const [menu, setMenu] = createSignal<{ x: number; y: number }>();
  let root!: HTMLDivElement;
  function openMenu(e: MouseEvent) {
    e.preventDefault();
    const r = root.getBoundingClientRect();
    setMenu({ x: clamp(e.clientX - r.left, 0, Math.max(0, r.width - 200)), y: clamp(e.clientY - r.top, 0, Math.max(0, r.height - 90)) });
  }
  const fromMenu = (act: () => Promise<void>) => {
    setMenu(undefined);
    void act();
  };

  // Pointers on the stage: one drags, two pinch; a quick second tap in the same place toggles the zoom.
  const pointers = new Map<number, { x: number; y: number }>();
  let tap: { at: number; x: number; y: number } | null = null;
  let travelled = 0;
  let downAt = 0;
  const rel = (x: number, y: number) => {
    const r = stage.getBoundingClientRect();
    return { x: x - r.left - r.width / 2, y: y - r.top - r.height / 2 };
  };
  const centre = () => {
    const pts = [...pointers.values()];
    return { x: (pts[0].x + pts[1].x) / 2, y: (pts[0].y + pts[1].y) / 2, d: Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y) };
  };

  function onDown(e: PointerEvent) {
    if (e.pointerType === 'mouse' && e.button !== 0) return;
    stage.setPointerCapture(e.pointerId);
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.size === 1) {
      travelled = 0;
      downAt = performance.now();
    } else travelled = 99;
  }
  function onMove(e: PointerEvent) {
    const p = pointers.get(e.pointerId);
    if (!p) return;
    if (pointers.size === 2) {
      const before = centre();
      pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
      const after = centre();
      const c = rel(after.x, after.y);
      if (before.d > 0) zoomTo(scale() * (after.d / before.d), c.x, c.y, after.x - before.x, after.y - before.y);
      return;
    }
    const dx = e.clientX - p.x;
    const dy = e.clientY - p.y;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    travelled += Math.abs(dx) + Math.abs(dy);
    panBy(dx, dy);
  }
  function onUp(e: PointerEvent) {
    const had = pointers.delete(e.pointerId);
    if (!had || pointers.size) return;
    const now = performance.now();
    if (travelled > 8 || now - downAt > 350) {
      tap = null;
      return;
    }
    // A click or tap on the empty stage, outside the picture, closes the viewer.
    const r = img?.isConnected && !broken() ? img.getBoundingClientRect() : undefined;
    if (!r || e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) {
      tap = null;
      props.onClose();
      return;
    }
    if (tap && now - tap.at < 320 && Math.hypot(e.clientX - tap.x, e.clientY - tap.y) < 30) {
      const c = rel(e.clientX, e.clientY);
      tap = null;
      toggleZoom(c.x, c.y);
    } else tap = { at: now, x: e.clientX, y: e.clientY };
  }

  onMount(() => {
    const ro = new ResizeObserver((entries) => {
      const r = entries[0]?.contentRect;
      if (r) setSize({ w: r.width, h: r.height });
    });
    ro.observe(stage);
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const c = rel(e.clientX, e.clientY);
      const unit = e.deltaMode === 1 ? 33 : 1;
      zoomBy(Math.exp((-e.deltaY * unit) / (e.ctrlKey ? 100 : 500)), c.x, c.y);
    };
    stage.addEventListener('wheel', onWheel, { passive: false });
    onCleanup(() => {
      ro.disconnect();
      stage.removeEventListener('wheel', onWheel);
    });
  });

  function onKeyDown(e: KeyboardEvent) {
    if (menu() && e.key === 'Escape') {
      // Esc closes the menu, not the viewer.
      e.preventDefault();
      e.stopPropagation();
      setMenu(undefined);
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    switch (e.key) {
      case 'ArrowLeft':
        go(idx() - 1);
        break;
      case 'ArrowRight':
        go(idx() + 1);
        break;
      case '+':
      case '=':
        zoomBy(1.25);
        break;
      case '-':
        zoomBy(1 / 1.25);
        break;
      case '0':
        setView(FIT);
        break;
      case '1':
        zoomTo(1);
        break;
      default:
        return;
    }
    e.preventDefault();
  }

  const many = () => list().length > 1;
  const [editing, setEditing] = createSignal<ViewImage | undefined>();
  const canAttach = () => !!attachTarget() && !broken();
  const attachEdited = (file: File) => {
    const target = attachTarget();
    setEditing(undefined);
    if (!target) return;
    target.add([file]);
    props.onClose();
  };
  const btn = (label: string, key?: string) => ({ 'aria-label': label, title: key ? label + ' (' + key + ')' : label });

  return (
    <Modal label={cur().alt || t('images.view.stage')} class="image-viewer" onClose={props.onClose}>
      <div
        ref={root}
        class="iv"
        classList={{ 'has-attach': canAttach() }}
        tabIndex={-1}
        onKeyDown={onKeyDown}
        onPointerDown={(e) => e.button === 0 && !(e.target as Element).closest('.iv-menu') && setMenu(undefined)}
        onWheel={() => setMenu(undefined)}
      >
        <div class="iv-bar">
          <span class="iv-info">
            <Show when={many()}>
              <span>{t('images.view.counter', { n: idx() + 1, total: list().length })}</span>
            </Show>
            <span class="iv-zoom" aria-live="off">
              {t('images.view.zoomLevel', { percent: Math.round(scale() * 100) })}
            </span>
          </span>
          <span class="iv-btns" role="toolbar" aria-label={t('images.view.stage')}>
            <button type="button" class="iv-btn" onClick={() => zoomBy(1 / 1.25)} {...btn(t('images.view.zoomOut'), '-')}>
              <ImgIcon name="zoomOut" />
            </button>
            <button type="button" class="iv-btn" onClick={() => zoomBy(1.25)} {...btn(t('images.view.zoomIn'), '+')}>
              <ImgIcon name="zoomIn" />
            </button>
            <button type="button" class="iv-btn" onClick={() => setView(FIT)} {...btn(t('images.view.fit'), '0')}>
              <ImgIcon name="fit" />
            </button>
            <button type="button" class="iv-btn text" onClick={() => zoomTo(1)} {...btn(t('images.view.actual'), '1')}>
              1:1
            </button>
            <Show when={!broken() && !/\.gif($|\?)/i.test(cur().src)}>
              <button type="button" class="iv-btn" onClick={() => openAnnotate('image', cur().src, agentPath(cur().path, cur().alt), cur().alt || t('att.image'))} {...btn(t('ann.open'))}>
                <Icon name="note" size={18} />
              </button>
            </Show>
            <button type="button" class="iv-btn" onClick={() => void copy()} {...btn(t('images.view.copy'))}>
              <Icon name="copy" size={18} />
            </button>
            <button type="button" class="iv-btn" onClick={() => void saveImage(cur().src, cur().alt)} {...btn(t('images.view.download'))}>
              <Icon name="download" size={18} />
            </button>
            <button type="button" class="iv-btn" onClick={props.onClose} {...btn(t('common.closeEsc'))}>
              <Icon name="close" size={18} />
            </button>
          </span>
        </div>

        <div class="iv-stage" ref={stage} classList={{ zoomed: view().s !== null }} onPointerDown={onDown} onPointerMove={onMove} onPointerUp={onUp} onPointerCancel={onUp} title={t('images.view.help')}>
          <Show when={!broken()} fallback={<p class="iv-broken" role="alert">{t('images.loadFailed')}</p>}>
            <img
              ref={img}
              class="iv-img"
              src={cur().src}
              alt={cur().alt}
              draggable={false}
              onContextMenu={openMenu}
              onLoad={(e) => setNat({ w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })}
              onError={() => setBroken(true)}
              style={{
                width: nat().w + 'px',
                height: nat().h + 'px',
                'margin-left': -nat().w / 2 + 'px',
                'margin-top': -nat().h / 2 + 'px',
                transform: 'translate(' + view().tx + 'px,' + view().ty + 'px) scale(' + scale() + ')',
                visibility: nat().w ? 'visible' : 'hidden',
              }}
            />
          </Show>
        </div>

        <Show when={many()}>
          <button type="button" class="iv-nav prev" onClick={() => go(idx() - 1)} {...btn(t('images.view.prev'), '←')}>
            <ImgIcon name="prev" size={22} />
          </button>
          <button type="button" class="iv-nav next" onClick={() => go(idx() + 1)} {...btn(t('images.view.next'), '→')}>
            <ImgIcon name="next" size={22} />
          </button>
        </Show>
        <Show when={canAttach()}>
          <button type="button" class="iv-attach" onClick={() => setEditing(cur())} title={t('images.view.editAttachTitle')}>
            <Icon name="edit" size={16} />
            {t('images.view.editAttach')}
          </button>
        </Show>
        <Show when={menu()}>
          {(m) => (
            <div class="menu iv-menu" role="menu" style={{ left: m().x + 'px', top: m().y + 'px' }}>
              <button type="button" class="menu-item" role="menuitem" ref={(el) => queueMicrotask(() => el.focus())} onClick={() => fromMenu(copy)}>
                <Icon name="copy" size={16} />
                {t('images.view.copy')}
              </button>
              <button type="button" class="menu-item" role="menuitem" onClick={() => fromMenu(() => saveImage(cur().src, cur().alt))}>
                <Icon name="download" size={16} />
                {t('images.view.download')}
              </button>
            </div>
          )}
        </Show>
        <p class="iv-status" role="status">
          {status()}
        </p>
      </div>
      <Show when={editing()} keyed>
        {(img) => (
          <Portal>
            <ImageEditor src={img.src} name={img.alt || t('att.image')} saveUnchanged onClose={() => setEditing(undefined)} onSave={attachEdited} />
          </Portal>
        )}
      </Show>
    </Modal>
  );
}
