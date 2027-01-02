import { createEffect, createMemo, createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import { MAX_IMAGE_BYTES } from '@/attachments';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { ImgIcon, type ImgIconName } from '@/ImageIcons';
import {
  aspectFit,
  applyOp,
  cloneCanvas,
  dragCrop,
  exportImage,
  fitSize,
  hitHandle,
  moveCrop,
  newCanvas,
  normHex,
  normRect,
  type Handle,
  type Op,
  type Rect,
} from '@/imageOps';
import { Modal } from '@/ui';

type Tool = 'crop' | 'pen' | 'arrow' | 'rect' | 'hl' | 'text' | 'blur' | 'pixel';

const TOOLS: { id: Tool; key: string; icon: ImgIconName; label: Key }[] = [
  { id: 'crop', key: 'C', icon: 'crop', label: 'images.tool.crop' },
  { id: 'pen', key: 'P', icon: 'pen', label: 'images.tool.pen' },
  { id: 'arrow', key: 'A', icon: 'arrow', label: 'images.tool.arrow' },
  { id: 'rect', key: 'R', icon: 'rect', label: 'images.tool.rect' },
  { id: 'hl', key: 'H', icon: 'hl', label: 'images.tool.hl' },
  { id: 'text', key: 'T', icon: 'text', label: 'images.tool.text' },
  { id: 'blur', key: 'B', icon: 'blur', label: 'images.tool.blur' },
  { id: 'pixel', key: 'X', icon: 'pixel', label: 'images.tool.pixel' },
];
const ASPECTS: { label: Key | ''; text?: string; ratio: number }[] = [
  { label: 'images.aspect.free', ratio: 0 },
  { label: '', text: '1:1', ratio: 1 },
  { label: '', text: '4:3', ratio: 4 / 3 },
  { label: '', text: '16:9', ratio: 16 / 9 },
];
const FIXED_COLORS = ['#e5484d', '#ffd60a', '#30a46c', '#3e63dd', '#000000', '#ffffff'];
const THEME_VARS = ['--accent', '--danger', '--success', '--text'];

/** The colours offered: some of the theme's, then fixed ones. */
function paletteColors(): string[] {
  const style = getComputedStyle(document.documentElement);
  const out: string[] = [];
  for (const c of [...THEME_VARS.map((v) => normHex(style.getPropertyValue(v))), ...FIXED_COLORS]) if (c && !out.includes(c)) out.push(c);
  return out;
}

/** The name of the edited copy: the old name without its extension. */
function editedName(name: string, ext: string): string {
  const base = name.replace(/\.[a-z0-9]{1,5}$/i, '').trim() || 'image';
  return base + '.' + ext;
}

const isTextField = (el: EventTarget | null): boolean => el instanceof HTMLInputElement && el.type !== 'range' && el.type !== 'color';

/**
 * The image editor shown before sending: crop, rotate, draw, arrows, boxes, highlighter,
 * text, blur and pixelate. Everything happens on canvases in the page; nothing leaves it
 * until the parent uploads the saved file.
 * `saveUnchanged` saves the picture even with no edits (the viewer's "Edit and attach" attaches
 * it either way); otherwise saving without edits only closes the editor.
 */
export function ImageEditor(props: { src: string; name: string; saveUnchanged?: boolean; onSave: (file: File) => void; onClose: () => void }) {
  let view!: HTMLCanvasElement;
  let ov!: HTMLCanvasElement;
  let stage!: HTMLDivElement;
  let root!: HTMLDivElement;
  let textInput: HTMLInputElement | undefined;
  let base: HTMLCanvasElement | undefined;
  let ops: Op[] = [];
  let redoOps: Op[] = [];
  let crop: Rect | null = null;
  let draft: Op | null = null;
  let anchor = { x: 0, y: 0 };
  let drag: { id: number; handle: Handle | 'move'; start: Rect; x: number; y: number } | null = null;
  let drawing: number | null = null;

  const colors = paletteColors();
  const [ready, setReady] = createSignal(false);
  const [loadError, setLoadError] = createSignal(false);
  const [dims, setDims] = createSignal({ w: 0, h: 0 });
  const [box, setBox] = createSignal({ w: 0, h: 0 });
  const [tool, setToolSignal] = createSignal<Tool>('pen');
  const [color, setColor] = createSignal(colors[0] ?? '#e5484d');
  const [level, setLevel] = createSignal(4);
  const [ratio, setRatio] = createSignal(0);
  const [counts, setCounts] = createSignal({ undo: 0, redo: 0 });
  const [textAt, setTextAt] = createSignal<{ x: number; y: number } | null>(null);
  const [confirming, setConfirming] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [failure, setFailure] = createSignal('');

  const fit = createMemo(() => {
    const d = dims();
    const b = box();
    return d.w && b.w ? Math.min(b.w / d.w, b.h / d.h, 2) : 1;
  });
  /** One unit of line width, in image pixels: bigger images get thicker lines. */
  const unit = () => Math.max(1, Math.max(dims().w, dims().h) / 800);
  const textSize = () => (10 + level() * 5) * unit();

  const refresh = () => setCounts({ undo: ops.length, redo: redoOps.length });

  /** Puts a canvas on screen, resizing both layers when its size changed. */
  function blit(src: HTMLCanvasElement) {
    const w = src.width;
    const h = src.height;
    if (view.width !== w || view.height !== h) {
      view.width = w;
      view.height = h;
      ov.width = w;
      ov.height = h;
      setDims({ w, h });
    }
    const g = view.getContext('2d');
    if (!g) return;
    g.clearRect(0, 0, w, h);
    g.drawImage(src, 0, 0);
  }

  function initCrop() {
    const full: Rect = { x: 0, y: 0, w: view.width, h: view.height };
    crop = aspectFit(full, ratio());
  }

  function paint() {
    const g = ov.getContext('2d');
    if (!g) return;
    g.clearRect(0, 0, ov.width, ov.height);
    const px = 1 / fit();
    if (draft) {
      if (draft.k === 'blur' || draft.k === 'pixel') {
        g.save();
        g.setLineDash([6 * px, 4 * px]);
        g.lineWidth = 2 * px;
        g.strokeStyle = '#ffffff';
        g.strokeRect(draft.x, draft.y, draft.w, draft.h);
        g.strokeStyle = '#000000';
        g.lineDashOffset = 6 * px;
        g.strokeRect(draft.x, draft.y, draft.w, draft.h);
        g.restore();
      } else applyOp(ov, draft);
    }
    if (tool() === 'crop' && crop) {
      const { x, y, w, h } = crop;
      g.fillStyle = 'rgb(0 0 0 / .55)';
      g.fillRect(0, 0, ov.width, y);
      g.fillRect(0, y + h, ov.width, ov.height - y - h);
      g.fillRect(0, y, x, h);
      g.fillRect(x + w, y, ov.width - x - w, h);
      g.lineWidth = px;
      g.strokeStyle = 'rgb(255 255 255 / .55)';
      g.beginPath();
      for (let i = 1; i < 3; i++) {
        g.moveTo(x + (w * i) / 3, y);
        g.lineTo(x + (w * i) / 3, y + h);
        g.moveTo(x, y + (h * i) / 3);
        g.lineTo(x + w, y + (h * i) / 3);
      }
      g.stroke();
      g.lineWidth = 2 * px;
      g.strokeStyle = '#ffffff';
      g.strokeRect(x, y, w, h);
      const hs = 6 * px;
      g.fillStyle = '#ffffff';
      g.strokeStyle = '#000000';
      g.lineWidth = px;
      for (const hx of [x, x + w / 2, x + w]) {
        for (const hy of [y, y + h / 2, y + h]) {
          if (hx === x + w / 2 && hy === y + h / 2) continue;
          g.fillRect(hx - hs, hy - hs, hs * 2, hs * 2);
          g.strokeRect(hx - hs, hy - hs, hs * 2, hs * 2);
        }
      }
    }
  }

  /** Adds a step: draws it, remembers it for undo and forgets what was undone. */
  function commit(op: Op, keepRedo = false) {
    const out = applyOp(view, op);
    if (out !== view) blit(out);
    ops.push(op);
    if (!keepRedo) redoOps = [];
    if (tool() === 'crop') initCrop();
    refresh();
    paint();
  }

  /** Draws the original again with the steps in order (after an undo). */
  function replay() {
    if (!base) return;
    let cur = cloneCanvas(base);
    for (const op of ops) cur = applyOp(cur, op);
    blit(cur);
    if (tool() === 'crop') initCrop();
    refresh();
    paint();
  }

  const undo = () => {
    finishText(true);
    const op = ops.pop();
    if (!op) return;
    redoOps.push(op);
    replay();
  };
  const redo = () => {
    finishText(true);
    const op = redoOps.pop();
    if (op) commit(op, true);
  };
  const rotate = (dir: 1 | -1) => {
    if (!ready()) return;
    finishText(true);
    commit({ k: 'rotate', dir });
  };

  function setTool(next: Tool) {
    if (!ready()) return;
    finishText(true);
    setToolSignal(next);
    draft = null;
    drag = null;
    if (next === 'crop') initCrop();
    else crop = null;
    paint();
  }

  function applyCrop() {
    if (!crop) return;
    const full = crop.x <= 0.5 && crop.y <= 0.5 && Math.abs(crop.w - view.width) < 1 && Math.abs(crop.h - view.height) < 1;
    if (full) return;
    commit({ k: 'crop', ...crop });
  }

  function chooseRatio(r: number) {
    setRatio(r);
    if (crop) {
      crop = aspectFit(crop, r);
      paint();
    }
  }

  function finishText(save: boolean) {
    const at = textAt();
    if (!at) return;
    const value = textInput?.value.trim() ?? '';
    setTextAt(null);
    // The field is gone: keep the keyboard (shortcuts, Esc) inside the editor.
    if (document.activeElement === textInput || document.activeElement === document.body) root.focus({ preventScroll: true });
    if (save && value) commit({ k: 'text', x: at.x, y: at.y, text: value, color: color(), size: textSize() });
  }

  const point = (e: PointerEvent) => {
    const r = ov.getBoundingClientRect();
    return { x: ((e.clientX - r.left) * ov.width) / r.width, y: ((e.clientY - r.top) * ov.height) / r.height };
  };

  function onDown(e: PointerEvent) {
    if (!ready() || (e.pointerType === 'mouse' && e.button !== 0) || drawing !== null || drag) return;
    const p = point(e);
    const tl = tool();
    if (tl === 'text') {
      e.preventDefault();
      finishText(true);
      setTextAt(p);
      setTimeout(() => textInput?.focus(), 0);
      return;
    }
    if (tl === 'crop') {
      if (!crop) return;
      const hit = hitHandle(crop, p.x, p.y, 22 / fit());
      if (!hit) return;
      drag = { id: e.pointerId, handle: hit, start: { ...crop }, x: p.x, y: p.y };
      ov.setPointerCapture(e.pointerId);
      return;
    }
    drawing = e.pointerId;
    ov.setPointerCapture(e.pointerId);
    anchor = p;
    const w = tl === 'pen' ? level() * unit() : tl === 'hl' ? level() * unit() * 3.5 : Math.max(2, level() * unit() * 0.8);
    if (tl === 'pen' || tl === 'hl') draft = { k: tl, pts: [p.x, p.y], color: color(), size: w };
    else if (tl === 'arrow') draft = { k: 'arrow', x1: p.x, y1: p.y, x2: p.x, y2: p.y, color: color(), size: w };
    else if (tl === 'rect') draft = { k: 'rect', x: p.x, y: p.y, w: 0, h: 0, color: color(), size: w };
    else draft = { k: tl, x: p.x, y: p.y, w: 0, h: 0, block: Math.max(6, Math.round(unit() * (tl === 'blur' ? 10 : 8))) };
    paint();
  }

  function onMove(e: PointerEvent) {
    if (drag && drag.id === e.pointerId && crop) {
      const p = point(e);
      crop =
        drag.handle === 'move'
          ? moveCrop(drag.start, p.x - drag.x, p.y - drag.y, ov.width, ov.height)
          : dragCrop(drag.start, drag.handle, p.x, p.y, ov.width, ov.height, ratio());
      paint();
      return;
    }
    if (drawing !== e.pointerId || !draft) return;
    const p = point(e);
    if (draft.k === 'pen' || draft.k === 'hl') {
      const n = draft.pts.length;
      if (Math.hypot(p.x - draft.pts[n - 2], p.y - draft.pts[n - 1]) >= 1.5) draft.pts.push(p.x, p.y);
    } else if (draft.k === 'arrow') {
      draft.x2 = p.x;
      draft.y2 = p.y;
    } else {
      Object.assign(draft, normRect(anchor.x, anchor.y, p.x, p.y));
    }
    paint();
  }

  function onUp(e: PointerEvent) {
    if (drag && drag.id === e.pointerId) {
      drag = null;
      return;
    }
    if (drawing !== e.pointerId) return;
    drawing = null;
    const op = draft;
    draft = null;
    if (!op) return;
    const tiny = (op.k === 'rect' || op.k === 'blur' || op.k === 'pixel') && (op.w < 3 || op.h < 3);
    const noArrow = op.k === 'arrow' && Math.hypot(op.x2 - op.x1, op.y2 - op.y1) < 4;
    if (tiny || noArrow) paint();
    else commit(op);
  }

  function onCancel(e: PointerEvent) {
    if (drag && drag.id === e.pointerId) drag = null;
    if (drawing === e.pointerId) {
      drawing = null;
      draft = null;
      paint();
    }
  }

  const hasEdits = () => ops.length > 0 || !!textAt();
  function requestClose() {
    if (saving()) return;
    if (hasEdits()) setConfirming(true);
    else props.onClose();
  }

  async function save() {
    if (saving() || !ready()) return;
    finishText(true);
    if (!ops.length && !props.saveUnchanged) {
      props.onClose();
      return;
    }
    setSaving(true);
    setFailure('');
    try {
      const { blob, type } = await exportImage(view, MAX_IMAGE_BYTES);
      props.onSave(new File([blob], editedName(props.name, type === 'image/png' ? 'png' : 'jpg'), { type }));
    } catch (e) {
      setFailure(e instanceof Error && e.message === 'TOO_BIG' ? t('images.tooBig') : t('images.saveFailed', { error: errorText(e) }));
      setSaving(false);
    }
  }

  function onKeyDown(e: KeyboardEvent) {
    const typing = isTextField(e.target);
    if (e.key === 'Escape') {
      e.preventDefault();
      if (textAt()) finishText(false);
      else if (confirming()) setConfirming(false);
      else requestClose();
      return;
    }
    if (typing) return;
    const mod = e.ctrlKey || e.metaKey;
    const key = e.key.toLowerCase();
    if (mod) {
      if (key === 'z') (e.preventDefault(), e.shiftKey ? redo() : undo());
      else if (key === 'y') (e.preventDefault(), redo());
      else if (key === 's' || e.key === 'Enter') (e.preventDefault(), void save());
      return;
    }
    if (e.altKey) return;
    const onButton = e.target instanceof HTMLButtonElement;
    if (e.key === 'Enter' && !onButton && tool() === 'crop') {
      e.preventDefault();
      applyCrop();
      return;
    }
    const found = TOOLS.find((x) => x.key.toLowerCase() === key);
    if (found) {
      e.preventDefault();
      setTool(found.id);
    } else if (key === 'q') {
      e.preventDefault();
      rotate(-1);
    } else if (key === 'e') {
      e.preventDefault();
      rotate(1);
    } else if (/^[1-9]$/.test(e.key) && colors[Number(e.key) - 1]) {
      e.preventDefault();
      setColor(colors[Number(e.key) - 1]);
    }
  }

  onMount(() => {
    const ro = new ResizeObserver((entries) => {
      const r = entries[0]?.contentRect;
      if (r) setBox({ w: r.width, h: r.height });
    });
    ro.observe(stage);
    onCleanup(() => ro.disconnect());
    void (async () => {
      try {
        const img = new Image();
        img.src = props.src;
        await img.decode();
        if (!img.naturalWidth || !img.naturalHeight) throw new Error('empty');
        const s = fitSize(img.naturalWidth, img.naturalHeight);
        base = newCanvas(s.w, s.h);
        const g = base.getContext('2d');
        if (!g) throw new Error('canvas');
        g.imageSmoothingQuality = 'high';
        g.drawImage(img, 0, 0, s.w, s.h);
        blit(base);
        setReady(true);
        paint();
      } catch {
        setLoadError(true);
      }
    })();
  });
  // The handles are drawn in screen-sized units: draw them again when the picture is shown larger or smaller.
  createEffect(() => {
    fit();
    tool();
    if (ready()) paint();
  });
  onCleanup(() => {
    base = undefined;
    ops = [];
    redoOps = [];
  });

  const withKey = (label: string, key: string) => label + ' (' + key + ')';
  const showColors = () => ['pen', 'arrow', 'rect', 'hl', 'text'].includes(tool());

  return (
    <Modal label={t('images.editor.title')} class="image-editor" onClose={requestClose}>
      <div class="ie" ref={root} tabIndex={-1} onKeyDown={onKeyDown}>
        <header class="ie-head">
          <h2 class="ie-title" title={props.name}>
            {t('images.editor.title')}
          </h2>
          <div class="ie-actions">
            <button type="button" class="icon-btn" disabled={!counts().undo || saving()} onClick={undo} aria-label={t('images.undo')} title={withKey(t('images.undo'), 'Ctrl+Z')}>
              <ImgIcon name="undo" />
            </button>
            <button type="button" class="icon-btn" disabled={!counts().redo || saving()} onClick={redo} aria-label={t('images.redo')} title={withKey(t('images.redo'), 'Ctrl+Y')}>
              <ImgIcon name="redo" />
            </button>
            <button type="button" class="btn" onClick={requestClose} disabled={saving()} title={withKey(t('images.cancel'), 'Esc')}>
              {t('images.cancel')}
            </button>
            <button type="button" class="btn primary" onClick={() => void save()} disabled={!ready() || saving()} title={withKey(t('images.save'), 'Ctrl+Enter')}>
              <Show when={saving()} fallback={<Icon name="check" size={15} />}>
                <span class="spinner" aria-hidden="true" />
              </Show>
              {saving() ? t('images.saving') : t('images.save')}
            </button>
          </div>
        </header>

        <Show when={confirming()}>
          <div class="ie-confirm banner" role="alertdialog" aria-label={t('images.discard.title')}>
            <Icon name="alert" size={16} />
            <span class="banner-text">{t('images.discard.title')}</span>
            <button type="button" class="btn sm" onClick={() => setConfirming(false)} ref={(el) => queueMicrotask(() => el.focus())}>
              {t('images.discard.keep')}
            </button>
            <button type="button" class="btn sm danger" onClick={props.onClose}>
              {t('images.discard.yes')}
            </button>
          </div>
        </Show>
        <Show when={failure()}>
          <div class="banner error" role="alert">
            <Icon name="alert" size={16} />
            <span class="banner-text">{failure()}</span>
          </div>
        </Show>

        <div class="ie-stage" ref={stage}>
          <Show when={loadError()}>
            <p class="ie-state" role="alert">
              {t('images.loadFailed')}
            </p>
          </Show>
          <Show when={!ready() && !loadError()}>
            <p class="ie-state" role="status">
              <span class="spinner" aria-hidden="true" /> {t('images.loading')}
            </p>
          </Show>
          <div class="ie-canvas" classList={{ hidden: !ready() }} style={{ width: dims().w * fit() + 'px', height: dims().h * fit() + 'px' }}>
            <canvas ref={view} class="ie-view" />
            <canvas
              ref={ov}
              class="ie-over"
              classList={{ crop: tool() === 'crop', text: tool() === 'text' }}
              role="img"
              aria-label={t('images.canvas')}
              onMouseDown={(e) => e.preventDefault()}
              onPointerDown={onDown}
              onPointerMove={onMove}
              onPointerUp={onUp}
              onPointerCancel={onCancel}
            />
            <Show when={textAt()}>
              {(at) => (
                <input
                  ref={textInput}
                  class="ie-text"
                  type="text"
                  aria-label={t('images.textInput')}
                  style={{ left: at().x * fit() + 'px', top: at().y * fit() + 'px', 'font-size': textSize() * fit() + 'px', color: color() }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      e.stopPropagation();
                      finishText(true);
                    }
                  }}
                  onBlur={() => finishText(true)}
                />
              )}
            </Show>
          </div>
        </div>

        <div class="ie-bar">
          <div class="ie-tools" role="toolbar" aria-label={t('images.tools')}>
            <For each={TOOLS}>
              {(x) => (
                <button type="button" class="icon-btn ie-tool" classList={{ on: tool() === x.id }} aria-pressed={tool() === x.id} disabled={!ready()} aria-label={t(x.label)} aria-keyshortcuts={x.key} title={withKey(t(x.label), x.key)} onClick={() => setTool(x.id)}>
                  <ImgIcon name={x.icon} />
                </button>
              )}
            </For>
            <span class="ie-sep" aria-hidden="true" />
            <button type="button" class="icon-btn ie-tool" disabled={!ready()} onClick={() => rotate(-1)} aria-label={t('images.rotateLeft')} aria-keyshortcuts="Q" title={withKey(t('images.rotateLeft'), 'Q')}>
              <ImgIcon name="rotateLeft" />
            </button>
            <button type="button" class="icon-btn ie-tool" disabled={!ready()} onClick={() => rotate(1)} aria-label={t('images.rotateRight')} aria-keyshortcuts="E" title={withKey(t('images.rotateRight'), 'E')}>
              <ImgIcon name="rotateRight" />
            </button>
          </div>

          <div class="ie-options">
            <Show when={tool() === 'crop'}>
              <div class="ie-group" role="group" aria-label={t('images.aspect')}>
                <For each={ASPECTS}>
                  {(a) => (
                    <button type="button" class="btn sm" classList={{ on: ratio() === a.ratio }} aria-pressed={ratio() === a.ratio} onClick={() => chooseRatio(a.ratio)}>
                      {a.text ?? t(a.label as Key)}
                    </button>
                  )}
                </For>
              </div>
              <button type="button" class="btn sm primary" onClick={applyCrop} title={withKey(t('images.crop.apply'), 'Enter')}>
                <Icon name="check" size={14} />
                {t('images.crop.apply')}
              </button>
            </Show>
            <Show when={showColors()}>
              <div class="ie-group" role="group" aria-label={t('images.palette')}>
                <For each={colors}>
                  {(c, i) => (
                    <button type="button" class="ie-swatch" classList={{ on: color() === c }} style={{ background: c }} aria-pressed={color() === c} aria-label={t('images.color', { color: c })} title={withKey(c, String(i() + 1))} onClick={() => setColor(c)} />
                  )}
                </For>
                <label class="ie-swatch custom" title={t('images.colorCustom')}>
                  <input type="color" value={color()} aria-label={t('images.colorCustom')} onInput={(e) => setColor(e.currentTarget.value)} />
                </label>
              </div>
            </Show>
            <Show when={showColors()}>
              <label class="ie-size">
                <span>{tool() === 'text' ? t('images.textSize') : t('images.size')}</span>
                <input type="range" min="1" max="10" step="1" value={level()} aria-label={tool() === 'text' ? t('images.textSize') : t('images.size')} onInput={(e) => setLevel(Number(e.currentTarget.value))} />
              </label>
            </Show>
          </div>
        </div>
      </div>
    </Modal>
  );
}
