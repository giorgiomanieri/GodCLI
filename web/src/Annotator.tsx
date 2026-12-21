import { createEffect, createMemo, createSignal, For, Index, on, onCleanup, onMount, Show } from 'solid-js';

import { attachTarget } from '@/attachments';
import { quoteInto } from '@/chatTools';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { activeTab } from '@/tabs';
import { setPane } from '@/workspaceState';

import '@/annotator.css';

/**
 * PDFs and pictures with notes for the agent: select text or draw a box on a page,
 * write what to change, then send every note to the session's chat at once. The
 * agent gets the exact text and its context (to find it in the sources with a
 * search) and, for a box, the cut-out part of the page as an image.
 */

/** A box on a page, in fractions of the page (0..1). */
type Rect = { x: number; y: number; w: number; h: number };
export type Note = { id: string; page: number; kind: 'text' | 'box' | 'general'; quote?: string; before?: string; after?: string; rect?: Rect; text: string };

type Mode = 'text' | 'box';
const CONTEXT = 60;
const MIN_BOX = 6;

const MIN_ZOOM = 0.4;
const MAX_ZOOM = 4;
function loadNotes(key: string): Note[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(key) ?? '[]');
    return Array.isArray(v) ? (v as Note[]) : [];
  } catch {
    return [];
  }
}
function saveNotes(key: string, notes: Note[]) {
  try {
    if (notes.length) localStorage.setItem(key, JSON.stringify(notes));
    else localStorage.removeItem(key);
  } catch {
    // storage full or blocked: the notes live until the file is closed
  }
}

const norm = (s: string) => s.replace(/\s+/g, ' ').trim();
const pct = (v: number) => Math.round(v * 100);

/** The text an agent reads: each note with where it is and what it says. */
export function notesText(path: string, notes: Note[], crops: Map<string, number>): string {
  const out = [t('ann.msgHead', { path, count: notes.length }), ''];
  notes.forEach((n, i) => {
    const where = n.kind === 'general' ? t('ann.msgGeneral') : n.page ? t('ann.msgPage', { page: n.page }) : t('ann.msgImage');
    if (n.kind === 'text') {
      out.push(i + 1 + '. ' + where + ' — ' + t('ann.msgText'));
      out.push('   > ' + n.quote);
      if (n.before || n.after) out.push('   ' + t('ann.msgContext') + ' «…' + (n.before ?? '') + '[' + n.quote + ']' + (n.after ?? '') + '…»');
    } else if (n.kind === 'box' && n.rect) {
      const r = n.rect;
      let line = i + 1 + '. ' + where + ' — ' + t('ann.msgBox', { x1: pct(r.x), x2: pct(r.x + r.w), y1: pct(r.y), y2: pct(r.y + r.h) });
      const c = crops.get(n.id);
      if (c) line += ' ' + t('ann.msgCrop', { n: c });
      out.push(line);
    } else out.push(i + 1 + '. ' + where);
    out.push('   ' + t('ann.msgNote') + ' ' + (n.text.trim() || '—'));
  });
  return out.join('\n');
}

type PdfDoc = import('pdfjs-dist').PDFDocumentProxy;
type PdfPage = import('pdfjs-dist').PDFPageProxy;
type PdfLib = typeof import('pdfjs-dist');

let pdfLib: Promise<PdfLib> | undefined;
/** pdf.js and its worker, loaded the first time a PDF opens. */
function loadPdf(): Promise<PdfLib> {
  pdfLib ??= Promise.all([import('pdfjs-dist'), import('pdfjs-dist/build/pdf.worker.min.mjs?url')]).then(([lib, worker]) => {
    lib.GlobalWorkerOptions.workerSrc = worker.default;
    return lib;
  });
  return pdfLib;
}

/** A cut-out of a page or picture as a PNG file. */
function cropFile(src: CanvasImageSource, sw: number, sh: number, r: Rect, name: string): Promise<File | undefined> {
  const x = Math.max(0, Math.floor(r.x * sw));
  const y = Math.max(0, Math.floor(r.y * sh));
  const w = Math.min(sw - x, Math.ceil(r.w * sw));
  const h = Math.min(sh - y, Math.ceil(r.h * sh));
  if (w < 2 || h < 2) return Promise.resolve(undefined);
  const c = document.createElement('canvas');
  c.width = w;
  c.height = h;
  c.getContext('2d')?.drawImage(src, x, y, w, h, 0, 0, w, h);
  return new Promise((resolve) => c.toBlob((b) => resolve(b ? new File([b], name, { type: 'image/png' }) : undefined), 'image/png'));
}

/** One page (or the picture): what is drawn, the text to select, the boxes over it. */
function PageView(props: {
  index: number;
  width: number;
  height: number;
  scale: number;
  mode: Mode;
  notes: Note[];
  focused: string;
  draw: (host: HTMLDivElement, canvas: HTMLCanvasElement, text: HTMLDivElement) => Promise<void> | void;
  image?: string;
  onBox: (r: Rect) => void;
  onPick: (id: string) => void;
}) {
  let host!: HTMLDivElement;
  let canvas!: HTMLCanvasElement;
  let text!: HTMLDivElement;
  const [drawn, setDrawn] = createSignal(false);
  const [drag, setDrag] = createSignal<{ x0: number; y0: number; x1: number; y1: number }>();
  let io: IntersectionObserver | undefined;
  onMount(() => {
    if (props.image) return;
    io = new IntersectionObserver(
      (es) => {
        if (es.some((e) => e.isIntersecting) && !drawn()) {
          setDrawn(true);
          void props.draw(host, canvas, text);
        }
      },
      { rootMargin: '600px 0px' },
    );
    io.observe(host);
  });
  onCleanup(() => io?.disconnect());

  const at = (e: PointerEvent) => {
    const r = host.getBoundingClientRect();
    return { x: Math.min(Math.max(e.clientX - r.left, 0), r.width), y: Math.min(Math.max(e.clientY - r.top, 0), r.height) };
  };
  const down = (e: PointerEvent) => {
    if (props.mode !== 'box' || e.button !== 0) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    const p = at(e);
    setDrag({ x0: p.x, y0: p.y, x1: p.x, y1: p.y });
  };
  const move = (e: PointerEvent) => {
    const d = drag();
    if (!d) return;
    const p = at(e);
    setDrag({ ...d, x1: p.x, y1: p.y });
  };
  const up = () => {
    const d = drag();
    setDrag(undefined);
    if (!d) return;
    const r = host.getBoundingClientRect();
    const w = Math.abs(d.x1 - d.x0);
    const h = Math.abs(d.y1 - d.y0);
    if (w < MIN_BOX || h < MIN_BOX) return;
    props.onBox({ x: Math.min(d.x0, d.x1) / r.width, y: Math.min(d.y0, d.y1) / r.height, w: w / r.width, h: h / r.height });
  };
  const dragBox = () => {
    const d = drag();
    if (!d) return undefined;
    return { left: Math.min(d.x0, d.x1) + 'px', top: Math.min(d.y0, d.y1) + 'px', width: Math.abs(d.x1 - d.x0) + 'px', height: Math.abs(d.y1 - d.y0) + 'px' };
  };
  const boxStyle = (r: Rect) => ({ left: r.x * 100 + '%', top: r.y * 100 + '%', width: r.w * 100 + '%', height: r.h * 100 + '%' });

  return (
    <div
      ref={host}
      class="ann-page"
      data-page={props.index}
      style={{ width: props.width + 'px', height: props.height + 'px', '--scale-factor': String(props.scale), '--total-scale-factor': String(props.scale) }}
    >
      <Show when={props.image} fallback={<canvas ref={canvas} class="ann-canvas" />}>
        {(src) => <img class="ann-img" src={src()} alt="" draggable={false} />}
      </Show>
      <div ref={text} class="textLayer" classList={{ off: props.mode !== 'text' }} />
      <div class="ann-overlay" classList={{ drawing: props.mode === 'box' }} onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={() => setDrag(undefined)}>
        <For each={props.notes.filter((n) => n.rect)}>
          {(n) => (
            <button
              type="button"
              class="ann-mark"
              classList={{ box: n.kind === 'box', on: props.focused === n.id }}
              style={boxStyle(n.rect!)}
              title={n.text || n.quote || ''}
              onPointerDown={(e) => e.stopPropagation()}
              onClick={() => props.onPick(n.id)}
            />
          )}
        </For>
        <Show when={dragBox()}>{(s) => <span class="ann-drag" style={s()} />}</Show>
      </div>
    </div>
  );
}

/**
 * The annotator of one file: the PDF's pages or the picture, and the notes beside them.
 * label is the file as the agent is told of it (its path); noteKey keeps the notes
 * written so far. The notes go to the composer of tabKey, else of the tab shown
 * (an attachment annotated in a dialog), and onSent follows.
 */
export function Annotator(props: { kind: 'pdf' | 'image'; src: string; label: string; noteKey: string; tabKey?: string; onSent?: () => void }) {
  const key = () => props.noteKey;
  const [notes, setNotes] = createSignal<Note[]>(loadNotes(key()));
  createEffect(on(notes, (n) => saveNotes(key(), n), { defer: true }));
  const [mode, setMode] = createSignal<Mode>(props.kind === 'pdf' ? 'text' : 'box');
  const [zoom, setZoom] = createSignal(1);
  /** What is being typed in the zoom field (in percent), until Enter or leaving it. */
  const [zoomDraft, setZoomDraft] = createSignal<string>();
  const clampZoom = (z: number) => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, +z.toFixed(2)));
  const applyZoom = (text: string) => {
    const n = parseFloat(text.replace(',', '.').replace('%', ''));
    if (Number.isFinite(n) && n > 0) setZoom(clampZoom(n / 100));
    setZoomDraft(undefined);
  };
  const target = () => props.tabKey ?? activeTab()?.key;
  const [fit, setFit] = createSignal(0);
  const [sizes, setSizes] = createSignal<{ w: number; h: number }[]>([]);
  const [error, setError] = createSignal('');
  const [focused, setFocused] = createSignal('');
  const [selection, setSelection] = createSignal<{ x: number; y: number; page: number; quote: string; rect: Rect }>();
  const [crops, setCrops] = createSignal(true);
  const [sending, setSending] = createSignal(false);
  let doc: PdfDoc | undefined;
  let task: { destroy: () => Promise<void> } | undefined;
  let img: HTMLImageElement | undefined;
  let scroller!: HTMLDivElement;
  const pageText = new Map<number, string>();
  const scale = () => fit() * zoom();

  const measureFit = (w: number) => {
    // The page's padding and room for the vertical scrollbar that the pages bring.
    const avail = Math.max(200, (scroller?.clientWidth || 800) - 48);
    setFit(avail / w);
  };

  onMount(async () => {
    try {
      if (props.kind === 'image') {
        const el = new Image();
        el.src = props.src;
        await el.decode();
        img = el;
        setSizes([{ w: el.naturalWidth, h: el.naturalHeight }]);
        measureFit(el.naturalWidth);
        return;
      }
      const lib = await loadPdf();
      const loading = lib.getDocument({ url: props.src });
      task = loading;
      doc = await loading.promise;
      const list: { w: number; h: number }[] = [];
      for (let i = 1; i <= doc.numPages; i++) {
        const vp = (await doc.getPage(i)).getViewport({ scale: 1 });
        list.push({ w: vp.width, h: vp.height });
      }
      setSizes(list);
      measureFit(Math.max(...list.map((s) => s.w)));
    } catch (e) {
      setError(errorText(e));
    }
  });
  onCleanup(() => void task?.destroy());

  const page = (n: number): Promise<PdfPage> => doc!.getPage(n);

  const drawPage = (n: number) => async (_host: HTMLDivElement, canvas: HTMLCanvasElement, text: HTMLDivElement) => {
    if (!doc) return;
    try {
      const p = await page(n);
      const vp = p.getViewport({ scale: scale() });
      const dpr = window.devicePixelRatio || 1;
      canvas.width = Math.floor(vp.width * dpr);
      canvas.height = Math.floor(vp.height * dpr);
      canvas.style.width = vp.width + 'px';
      canvas.style.height = vp.height + 'px';
      await p.render({ canvas, viewport: vp, transform: dpr !== 1 ? [dpr, 0, 0, dpr, 0, 0] : undefined }).promise;
      const lib = await loadPdf();
      const content = await p.getTextContent();
      if (!pageText.has(n)) pageText.set(n, norm(content.items.map((it) => ('str' in it ? it.str + (it.hasEOL ? ' ' : '') : '')).join('')));
      text.replaceChildren();
      await new lib.TextLayer({ textContentSource: content, container: text, viewport: vp }).render();
    } catch (e) {
      if (!/cancel/i.test(String(e))) setError(errorText(e));
    }
  };

  const add = (n: Omit<Note, 'id' | 'text'>) => {
    const id = Math.random().toString(36).slice(2, 10);
    setNotes([...notes(), { ...n, id, text: '' }].sort((a, b) => a.page - b.page || (a.rect?.y ?? 0) - (b.rect?.y ?? 0)));
    setFocused(id);
    queueMicrotask(() => document.getElementById('ann-note-' + id)?.focus());
  };

  /** A text selection inside a page offers "Add a note". */
  const onSelect = () => {
    if (mode() !== 'text') return setSelection(undefined);
    const sel = window.getSelection();
    const quote = sel ? norm(sel.toString()) : '';
    if (!sel || !quote || sel.rangeCount === 0) return setSelection(undefined);
    const range = sel.getRangeAt(0);
    const start = range.startContainer instanceof Element ? range.startContainer : range.startContainer.parentElement;
    const pageEl = start?.closest<HTMLElement>('.ann-page');
    if (!pageEl || !scroller.contains(pageEl)) return setSelection(undefined);
    const pr = pageEl.getBoundingClientRect();
    const rr = range.getBoundingClientRect();
    const sr = scroller.getBoundingClientRect();
    setSelection({
      page: Number(pageEl.dataset.page),
      quote,
      x: rr.right - sr.left + scroller.scrollLeft,
      y: rr.bottom - sr.top + scroller.scrollTop + 4,
      rect: { x: (rr.left - pr.left) / pr.width, y: (rr.top - pr.top) / pr.height, w: rr.width / pr.width, h: rr.height / pr.height },
    });
  };
  const addSelection = () => {
    const s = selection();
    if (!s) return;
    const all = pageText.get(s.page) ?? '';
    const at = all.indexOf(s.quote);
    const before = at >= 0 ? all.slice(Math.max(0, at - CONTEXT), at) : undefined;
    const after = at >= 0 ? all.slice(at + s.quote.length, at + s.quote.length + CONTEXT) : undefined;
    add({ page: s.page, kind: 'text', quote: s.quote, before, after, rect: s.rect });
    window.getSelection()?.removeAllRanges();
    setSelection(undefined);
  };

  const update = (id: string, text: string) => setNotes(notes().map((n) => (n.id === id ? { ...n, text } : n)));
  const remove = (id: string) => setNotes(notes().filter((n) => n.id !== id));
  const reveal = (n: Note) => {
    setFocused(n.id);
    const el = scroller.querySelector<HTMLElement>('.ann-page[data-page="' + n.page + '"]');
    if (!el) return;
    const top = el.offsetTop + (n.rect ? n.rect.y * el.offsetHeight - 60 : 0);
    scroller.scrollTo({ top, behavior: 'smooth' });
  };

  /** The cut-out pictures of the boxes, numbered as the composer will show them. */
  const makeCrops = async (list: Note[]): Promise<{ files: File[]; index: Map<string, number> }> => {
    const files: File[] = [];
    const index = new Map<string, number>();
    for (const n of list) {
      if (n.kind !== 'box' || !n.rect) continue;
      let f: File | undefined;
      const name = 'annotation-' + (files.length + 1) + '.png';
      if (img) f = await cropFile(img, img.naturalWidth, img.naturalHeight, n.rect, name);
      else if (doc) {
        const p = await page(n.page);
        const vp = p.getViewport({ scale: 2 });
        const c = document.createElement('canvas');
        c.width = Math.floor(vp.width);
        c.height = Math.floor(vp.height);
        await p.render({ canvas: c, viewport: vp }).promise;
        f = await cropFile(c, c.width, c.height, n.rect, name);
      }
      if (f) {
        files.push(f);
        index.set(n.id, files.length);
      }
    }
    return { files, index };
  };

  const send = async () => {
    const list = notes();
    const tab = target();
    if (!list.length || sending() || !tab) return;
    setSending(true);
    try {
      const { files, index } = crops() ? await makeCrops(list) : { files: [], index: new Map<string, number>() };
      setPane(tab, 'chat');
      await new Promise((r) => setTimeout(r, 60));
      if (files.length) attachTarget()?.add(files);
      quoteInto('composer-' + tab, notesText(props.label, list, files.length && attachTarget() ? index : new Map()));
      setNotes([]);
      props.onSent?.();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setSending(false);
    }
  };

  const hasBoxes = createMemo(() => notes().some((n) => n.kind === 'box'));
  const pagesOf = (i: number) => notes().filter((n) => n.page === (props.kind === 'pdf' ? i + 1 : 0));

  return (
    <div class="ann">
      <div class="ann-bar">
        <Show when={props.kind === 'pdf'}>
          <div class="seg small" role="group" aria-label={t('ann.mode')}>
            <button type="button" aria-pressed={mode() === 'text'} onClick={() => setMode('text')}>
              {t('ann.modeText')}
            </button>
            <button type="button" aria-pressed={mode() === 'box'} onClick={() => setMode('box')}>
              {t('ann.modeBox')}
            </button>
          </div>
        </Show>
        <span class="field-hint ann-hint" title={mode() === 'text' ? t('ann.hintText') : t('ann.hintBox')}>
          {mode() === 'text' ? t('ann.hintText') : t('ann.hintBox')}
        </span>
        {/* The zoom stays on this row, at its right end: the hint gives way when there is no room. */}
        <div class="ann-zoombox" role="group" aria-label={t('ann.zoom')}>
          <button type="button" class="icon-btn sm" aria-label={t('ann.zoomOut')} title={t('ann.zoomOut')} onClick={() => setZoom(clampZoom(zoom() - 0.2))}>
            −
          </button>
          <input
            class="input ann-zoom"
            type="text"
            inputmode="decimal"
            aria-label={t('ann.zoom')}
            title={t('ann.zoomHint')}
            value={zoomDraft() ?? Math.round(zoom() * 100) + '%'}
            onFocus={(e) => {
              const el = e.currentTarget;
              setZoomDraft(String(Math.round(zoom() * 100)));
              queueMicrotask(() => el.select());
            }}
            onInput={(e) => setZoomDraft(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                applyZoom(e.currentTarget.value);
                e.currentTarget.blur();
              } else if (e.key === 'Escape') {
                e.preventDefault();
                setZoomDraft(undefined);
                e.currentTarget.blur();
              } else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
                e.preventDefault();
                const z = clampZoom(zoom() + (e.key === 'ArrowUp' ? 0.1 : -0.1));
                setZoom(z);
                setZoomDraft(String(Math.round(z * 100)));
              }
            }}
            onBlur={(e) => zoomDraft() !== undefined && applyZoom(e.currentTarget.value)}
          />
          <button type="button" class="icon-btn sm" aria-label={t('ann.zoomIn')} title={t('ann.zoomIn')} onClick={() => setZoom(clampZoom(zoom() + 0.2))}>
            +
          </button>
        </div>
      </div>
      <Show when={error()}>
        <div class="banner error ws-banner" role="alert">
          <Icon name="alert" size={16} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <div class="ann-main">
        <div ref={scroller} class="ann-doc" onMouseUp={() => setTimeout(onSelect, 0)} onKeyUp={() => onSelect()}>
          <Show when={fit() > 0} fallback={<span class="spinner" aria-hidden="true" />}>
            <For each={sizes()}>
              {(s, i) => (
                <Show when={scale()} keyed>
                  {(sc) => (
                    <PageView
                      index={props.kind === 'pdf' ? i() + 1 : 0}
                      width={s.w * sc}
                      height={s.h * sc}
                      scale={sc}
                      mode={mode()}
                      notes={pagesOf(i())}
                      focused={focused()}
                      image={props.kind === 'image' ? props.src : undefined}
                      draw={drawPage(i() + 1)}
                      onBox={(r) => add({ page: props.kind === 'pdf' ? i() + 1 : 0, kind: 'box', rect: r })}
                      onPick={(id) => {
                        setFocused(id);
                        document.getElementById('ann-note-' + id)?.focus();
                      }}
                    />
                  )}
                </Show>
              )}
            </For>
          </Show>
          <Show when={selection()}>
            {(s) => (
              <button type="button" class="btn sm primary ann-add" style={{ left: s().x + 'px', top: s().y + 'px' }} onMouseDown={(e) => e.preventDefault()} onClick={addSelection}>
                <Icon name="plus" size={14} />
                {t('ann.addNote')}
              </button>
            )}
          </Show>
        </div>
        <aside class="ann-notes" aria-label={t('ann.notes')}>
          <header class="ann-notes-head">
            <strong>{t('ann.notesCount', { count: notes().length })}</strong>
            <span class="grow" />
            <button type="button" class="btn sm ghost" onClick={() => add({ page: 0, kind: 'general' })} title={t('ann.generalHint')}>
              <Icon name="plus" size={13} />
              {t('ann.general')}
            </button>
          </header>
          <Show when={notes().length} fallback={<p class="muted ann-empty">{props.kind === 'pdf' ? t('ann.emptyPdf') : t('ann.emptyImage')}</p>}>
            <ol class="ann-list">
              <Index each={notes()}>
                {(n) => (
                  <li classList={{ on: focused() === n().id }}>
                    <div class="ann-item-head">
                      <button type="button" class="ann-where" onClick={() => reveal(n())}>
                        {n().kind === 'general' ? t('ann.msgGeneral') : n().page ? t('ann.msgPage', { page: n().page }) : t('ann.msgImage')} ·{' '}
                        {n().kind === 'text' ? t('ann.kindText') : n().kind === 'box' ? t('ann.kindBox') : t('ann.kindGeneral')}
                      </button>
                      <span class="grow" />
                      <button type="button" class="icon-btn sm" aria-label={t('ann.remove')} title={t('ann.remove')} onClick={() => remove(n().id)}>
                        <Icon name="trash" size={13} />
                      </button>
                    </div>
                    <Show when={n().quote}>
                      <blockquote class="ann-quote">{n().quote}</blockquote>
                    </Show>
                    <textarea
                      id={'ann-note-' + n().id}
                      class="input ann-text"
                      rows={2}
                      placeholder={t('ann.placeholder')}
                      value={n().text}
                      onFocus={() => setFocused(n().id)}
                      onInput={(e) => update(n().id, e.currentTarget.value)}
                    />
                  </li>
                )}
              </Index>
            </ol>
          </Show>
          <footer class="ann-foot">
            <Show when={hasBoxes()}>
              <label class="ann-crops">
                <input type="checkbox" checked={crops()} onChange={(e) => setCrops(e.currentTarget.checked)} /> {t('ann.crops')}
              </label>
            </Show>
            <div class="ann-foot-row">
              <button type="button" class="btn sm ghost" disabled={!notes().length} onClick={() => setNotes([])}>
                {t('ann.clear')}
              </button>
              <button type="button" class="btn sm primary" disabled={!notes().length || sending() || !target()} onClick={() => void send()}>
                <Show when={sending()} fallback={<Icon name="send" size={14} />}>
                  <span class="spinner" aria-hidden="true" />
                </Show>
                {t('ann.send')}
              </button>
            </div>
          </footer>
        </aside>
      </div>
    </div>
  );
}
