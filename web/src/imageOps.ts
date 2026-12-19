/** Pure parts of the image editor and viewer: sizes, crop geometry, drawing operations, zoom maths. No DOM except canvases. */

export type Rect = { x: number; y: number; w: number; h: number };
export type Handle = 'nw' | 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w';

/** One step of an edit. Coordinates are pixels of the canvas as it was when the step was made. */
export type Op =
  | { k: 'rotate'; dir: 1 | -1 }
  | ({ k: 'crop' } & Rect)
  | { k: 'pen' | 'hl'; pts: number[]; color: string; size: number }
  | { k: 'arrow'; x1: number; y1: number; x2: number; y2: number; color: string; size: number }
  | ({ k: 'rect'; color: string; size: number } & Rect)
  | { k: 'text'; x: number; y: number; text: string; color: string; size: number }
  | ({ k: 'blur' | 'pixel'; block: number } & Rect);

/** The longest side and the largest area (pixels) the editor works on. */
export const MAX_SIDE = 4096;
export const MAX_AREA = 16_000_000;

export const clamp = (v: number, lo: number, hi: number): number => Math.min(hi, Math.max(lo, v));

/** The size an image is brought to for editing: the same shape, within the side and area limits. */
export function fitSize(w: number, h: number, maxSide = MAX_SIDE, maxArea = MAX_AREA): { w: number; h: number } {
  const s = Math.min(1, maxSide / Math.max(w, h), Math.sqrt(maxArea / (w * h)));
  return { w: Math.max(1, Math.round(w * s)), h: Math.max(1, Math.round(h * s)) };
}

export function newCanvas(w: number, h: number): HTMLCanvasElement {
  const c = document.createElement('canvas');
  c.width = Math.max(1, Math.round(w));
  c.height = Math.max(1, Math.round(h));
  return c;
}

export function cloneCanvas(src: HTMLCanvasElement): HTMLCanvasElement {
  const c = newCanvas(src.width, src.height);
  c.getContext('2d')?.drawImage(src, 0, 0);
  return c;
}

export function normRect(x1: number, y1: number, x2: number, y2: number): Rect {
  return { x: Math.min(x1, x2), y: Math.min(y1, y2), w: Math.abs(x2 - x1), h: Math.abs(y2 - y1) };
}

/** The largest rectangle of a given width/height ratio inside r, with the same centre. */
export function aspectFit(r: Rect, ratio: number): Rect {
  if (!ratio) return r;
  const w = r.w / r.h > ratio ? r.h * ratio : r.w;
  const h = w / ratio;
  return { x: r.x + (r.w - w) / 2, y: r.y + (r.h - h) / 2, w, h };
}

/** Which crop handle (or the inside, to move it) lies under a point; tol is the grab distance in image pixels. */
export function hitHandle(r: Rect, px: number, py: number, tol: number): Handle | 'move' | null {
  const xs = [r.x, r.x + r.w / 2, r.x + r.w];
  const ys = [r.y, r.y + r.h / 2, r.y + r.h];
  const names: Handle[][] = [
    ['nw', 'n', 'ne'],
    ['w', 'n', 'e'],
    ['sw', 's', 'se'],
  ];
  let best: Handle | null = null;
  let bestD = tol;
  for (let j = 0; j < 3; j++) {
    for (let i = 0; i < 3; i++) {
      if (i === 1 && j === 1) continue;
      const d = Math.max(Math.abs(px - xs[i]), Math.abs(py - ys[j]));
      if (d <= bestD) {
        bestD = d;
        best = names[j][i];
      }
    }
  }
  if (best) return best;
  if (px >= r.x && px <= r.x + r.w && py >= r.y && py <= r.y + r.h) return 'move';
  return null;
}

/** The crop rectangle after a handle is dragged to (px, py); ratio 0 is free, else width/height. */
export function dragCrop(start: Rect, handle: Handle, px: number, py: number, bw: number, bh: number, ratio: number, min = 16): Rect {
  const mn = Math.min(min, bw, bh);
  px = clamp(px, 0, bw);
  py = clamp(py, 0, bh);
  const l0 = start.x;
  const t0 = start.y;
  const r0 = start.x + start.w;
  const b0 = start.y + start.h;
  if (!ratio) {
    let l = l0;
    let t = t0;
    let r = r0;
    let b = b0;
    if (handle.includes('w')) l = clamp(px, 0, r0 - mn);
    if (handle.includes('e')) r = clamp(px, l0 + mn, bw);
    if (handle.includes('n')) t = clamp(py, 0, b0 - mn);
    if (handle.includes('s')) b = clamp(py, t0 + mn, bh);
    return { x: l, y: t, w: r - l, h: b - t };
  }
  const minW = mn * Math.max(ratio, 1);
  if (handle.length === 2) {
    const sx = handle.includes('e') ? 1 : -1;
    const sy = handle.includes('s') ? 1 : -1;
    const ax = sx > 0 ? l0 : r0;
    const ay = sy > 0 ? t0 : b0;
    const maxW = Math.min(sx > 0 ? bw - ax : ax, (sy > 0 ? bh - ay : ay) * ratio);
    const w = clamp(Math.max(Math.abs(px - ax), Math.abs(py - ay) * ratio), Math.min(minW, maxW), maxW);
    const h = w / ratio;
    return { x: sx > 0 ? ax : ax - w, y: sy > 0 ? ay : ay - h, w, h };
  }
  if (handle === 'e' || handle === 'w') {
    const ax = handle === 'e' ? l0 : r0;
    const cy = t0 + (b0 - t0) / 2;
    const maxW = Math.min(handle === 'e' ? bw - ax : ax, 2 * Math.min(cy, bh - cy) * ratio);
    const w = clamp(Math.abs(px - ax), Math.min(minW, maxW), maxW);
    const h = w / ratio;
    return { x: handle === 'e' ? ax : ax - w, y: cy - h / 2, w, h };
  }
  const ay = handle === 's' ? t0 : b0;
  const cx = l0 + (r0 - l0) / 2;
  const maxH = Math.min(handle === 's' ? bh - ay : ay, (2 * Math.min(cx, bw - cx)) / ratio);
  const h = clamp(Math.abs(py - ay), Math.min(minW / ratio, maxH), maxH);
  const w = h * ratio;
  return { x: cx - w / 2, y: handle === 's' ? ay : ay - h, w, h };
}

/** The crop rectangle moved by (dx, dy), kept inside the image. */
export function moveCrop(start: Rect, dx: number, dy: number, bw: number, bh: number): Rect {
  return { x: clamp(start.x + dx, 0, bw - start.w), y: clamp(start.y + dy, 0, bh - start.h), w: start.w, h: start.h };
}

/** The three corners of an arrow's head, its tip at (x2, y2). */
export function arrowHead(x1: number, y1: number, x2: number, y2: number, size: number): [number, number][] {
  const len = Math.hypot(x2 - x1, y2 - y1);
  const head = Math.min(Math.max(size * 4, 12), len * 0.7);
  const a = Math.atan2(y2 - y1, x2 - x1);
  const spread = 0.5;
  return [
    [x2, y2],
    [x2 - head * Math.cos(a - spread), y2 - head * Math.sin(a - spread)],
    [x2 - head * Math.cos(a + spread), y2 - head * Math.sin(a + spread)],
  ];
}

/** True for a light colour written #rgb or #rrggbb; anything else counts as dark. */
export function isLight(color: string): boolean {
  const m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(color);
  if (!m) return false;
  let hex = m[1];
  if (hex.length === 3) hex = hex.replace(/./g, (c) => c + c);
  const n = parseInt(hex, 16);
  const lum = (0.299 * (n >> 16) + 0.587 * ((n >> 8) & 255) + 0.114 * (n & 255)) / 255;
  return lum > 0.6;
}

/** A colour as #rrggbb, or '' when it is not a hex colour. */
export function normHex(color: string): string {
  const m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(color.trim());
  if (!m) return '';
  const hex = m[1].length === 3 ? m[1].replace(/./g, (c) => c + c) : m[1];
  return '#' + hex.toLowerCase();
}

function strokePath(g: CanvasRenderingContext2D, pts: number[], size: number) {
  g.lineCap = 'round';
  g.lineJoin = 'round';
  g.lineWidth = size;
  if (pts.length <= 2) {
    g.beginPath();
    g.arc(pts[0], pts[1], size / 2, 0, Math.PI * 2);
    g.fill();
    return;
  }
  g.beginPath();
  g.moveTo(pts[0], pts[1]);
  for (let i = 2; i + 3 < pts.length; i += 2) g.quadraticCurveTo(pts[i], pts[i + 1], (pts[i] + pts[i + 2]) / 2, (pts[i + 1] + pts[i + 3]) / 2);
  g.lineTo(pts[pts.length - 2], pts[pts.length - 1]);
  g.stroke();
}

function bounds(pts: number[], pad: number, cw: number, ch: number): Rect {
  let x1 = Infinity;
  let y1 = Infinity;
  let x2 = -Infinity;
  let y2 = -Infinity;
  for (let i = 0; i + 1 < pts.length; i += 2) {
    x1 = Math.min(x1, pts[i]);
    x2 = Math.max(x2, pts[i]);
    y1 = Math.min(y1, pts[i + 1]);
    y2 = Math.max(y2, pts[i + 1]);
  }
  const x = clamp(Math.floor(x1 - pad), 0, cw);
  const y = clamp(Math.floor(y1 - pad), 0, ch);
  return { x, y, w: Math.max(1, clamp(Math.ceil(x2 + pad), 0, cw) - x), h: Math.max(1, clamp(Math.ceil(y2 + pad), 0, ch) - y) };
}

/**
 * Applies one step. Drawing steps change c and return it; rotating and cropping
 * return a new canvas (c is left as it was).
 */
export function applyOp(c: HTMLCanvasElement, op: Op): HTMLCanvasElement {
  switch (op.k) {
    case 'rotate': {
      const out = newCanvas(c.height, c.width);
      const g = out.getContext('2d');
      if (!g) return c;
      g.translate(out.width / 2, out.height / 2);
      g.rotate((op.dir * Math.PI) / 2);
      g.drawImage(c, -c.width / 2, -c.height / 2);
      return out;
    }
    case 'crop': {
      const x = clamp(Math.round(op.x), 0, c.width - 1);
      const y = clamp(Math.round(op.y), 0, c.height - 1);
      const w = clamp(Math.round(op.w), 1, c.width - x);
      const h = clamp(Math.round(op.h), 1, c.height - y);
      const out = newCanvas(w, h);
      out.getContext('2d')?.drawImage(c, x, y, w, h, 0, 0, w, h);
      return out;
    }
  }
  const g = c.getContext('2d');
  if (!g) return c;
  g.save();
  switch (op.k) {
    case 'pen': {
      g.strokeStyle = op.color;
      g.fillStyle = op.color;
      strokePath(g, op.pts, op.size);
      break;
    }
    case 'hl': {
      // Drawn opaque on its own layer, then laid on at once, so a stroke crossing itself does not darken.
      const b = bounds(op.pts, op.size, c.width, c.height);
      const layer = newCanvas(b.w, b.h);
      const lg = layer.getContext('2d');
      if (!lg) break;
      lg.translate(-b.x, -b.y);
      lg.strokeStyle = op.color;
      lg.fillStyle = op.color;
      strokePath(lg, op.pts, op.size);
      g.globalAlpha = 0.4;
      g.drawImage(layer, b.x, b.y);
      break;
    }
    case 'arrow': {
      const head = arrowHead(op.x1, op.y1, op.x2, op.y2, op.size);
      const len = Math.hypot(op.x2 - op.x1, op.y2 - op.y1);
      g.strokeStyle = op.color;
      g.fillStyle = op.color;
      g.lineCap = 'round';
      g.lineJoin = 'round';
      g.lineWidth = op.size;
      if (len > 0) {
        const mx = (head[1][0] + head[2][0]) / 2;
        const my = (head[1][1] + head[2][1]) / 2;
        g.beginPath();
        g.moveTo(op.x1, op.y1);
        g.lineTo(mx, my);
        g.stroke();
      }
      g.beginPath();
      g.moveTo(head[0][0], head[0][1]);
      g.lineTo(head[1][0], head[1][1]);
      g.lineTo(head[2][0], head[2][1]);
      g.closePath();
      g.fill();
      break;
    }
    case 'rect': {
      g.strokeStyle = op.color;
      g.lineWidth = op.size;
      g.lineJoin = 'round';
      g.strokeRect(op.x, op.y, op.w, op.h);
      break;
    }
    case 'text': {
      g.font = '600 ' + op.size + 'px system-ui, "Segoe UI", sans-serif';
      g.textBaseline = 'top';
      g.lineJoin = 'round';
      g.lineWidth = Math.max(2, op.size / 7);
      g.strokeStyle = isLight(op.color) ? '#000000' : '#ffffff';
      g.fillStyle = op.color;
      g.strokeText(op.text, op.x, op.y);
      g.fillText(op.text, op.x, op.y);
      break;
    }
    case 'blur':
    case 'pixel': {
      const x = clamp(Math.round(op.x), 0, c.width - 1);
      const y = clamp(Math.round(op.y), 0, c.height - 1);
      const w = clamp(Math.round(op.w), 1, c.width - x);
      const h = clamp(Math.round(op.h), 1, c.height - y);
      const tw = Math.max(1, Math.round(w / op.block));
      const th = Math.max(1, Math.round(h / op.block));
      const tmp = newCanvas(tw, th);
      const tg = tmp.getContext('2d');
      if (!tg) break;
      const smooth = op.k === 'blur';
      tg.imageSmoothingEnabled = smooth;
      tg.imageSmoothingQuality = 'high';
      tg.drawImage(c, x, y, w, h, 0, 0, tw, th);
      g.imageSmoothingEnabled = smooth;
      g.imageSmoothingQuality = 'high';
      g.drawImage(tmp, 0, 0, tw, th, x, y, w, h);
      break;
    }
  }
  g.restore();
  return c;
}

function toBlob(c: HTMLCanvasElement, type: string, quality?: number): Promise<Blob | null> {
  return new Promise((resolve) => c.toBlob(resolve, type, quality));
}

/** The canvas as a file body: PNG, or JPEG on white when the PNG is over maxBytes. Throws 'TOO_BIG' or 'ENCODE'. */
export async function exportImage(c: HTMLCanvasElement, maxBytes: number): Promise<{ blob: Blob; type: string }> {
  const png = await toBlob(c, 'image/png');
  if (!png) throw new Error('ENCODE');
  if (png.size <= maxBytes) return { blob: png, type: 'image/png' };
  const flat = newCanvas(c.width, c.height);
  const g = flat.getContext('2d');
  if (!g) throw new Error('ENCODE');
  g.fillStyle = '#ffffff';
  g.fillRect(0, 0, flat.width, flat.height);
  g.drawImage(c, 0, 0);
  for (const q of [0.92, 0.8, 0.65]) {
    const jpg = await toBlob(flat, 'image/jpeg', q);
    if (!jpg) throw new Error('ENCODE');
    if (jpg.size <= maxBytes) return { blob: jpg, type: 'image/jpeg' };
  }
  throw new Error('TOO_BIG');
}

/**
 * An image file made to fit in maxBytes: drawn smaller (at most 4096 px on its
 * longest side, then smaller again while it does not fit) and saved as JPEG on
 * white. Throws 'TOO_BIG' when even a small copy does not fit, 'ENCODE' when it
 * cannot be read.
 */
export async function compressImage(f: File, maxBytes: number): Promise<File> {
  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(f);
  } catch {
    throw new Error('ENCODE');
  }
  try {
    let scale = Math.min(1, 4096 / Math.max(bitmap.width, bitmap.height));
    for (let pass = 0; pass < 8; pass++) {
      const w = Math.max(1, Math.round(bitmap.width * scale));
      const h = Math.max(1, Math.round(bitmap.height * scale));
      const c = newCanvas(w, h);
      const g = c.getContext('2d');
      if (!g) throw new Error('ENCODE');
      g.fillStyle = '#ffffff';
      g.fillRect(0, 0, w, h);
      g.imageSmoothingQuality = 'high';
      g.drawImage(bitmap, 0, 0, w, h);
      for (const q of [0.9, 0.8, 0.7]) {
        const jpg = await toBlob(c, 'image/jpeg', q);
        if (!jpg) throw new Error('ENCODE');
        if (jpg.size <= maxBytes) {
          const name = (f.name || 'image').replace(/\.[^.]+$/, '') + '.jpg';
          return new File([jpg], name, { type: 'image/jpeg', lastModified: Date.now() });
        }
      }
      scale *= 0.75;
    }
    throw new Error('TOO_BIG');
  } finally {
    bitmap.close();
  }
}

/** A pan offset kept so the picture (content pixels wide) covers the view; a smaller one stays centred. */
export function clampPan(t: number, content: number, view: number): number {
  const m = Math.max(0, (content - view) / 2);
  return clamp(t, -m, m);
}

/** The pan after zooming from scale s0 to s1 around a point (px, py), measured from the view's centre. */
export function zoomAround(s0: number, s1: number, tx: number, ty: number, px: number, py: number): { tx: number; ty: number } {
  const k = s1 / s0;
  return { tx: px - (px - tx) * k, ty: py - (py - ty) * k };
}
