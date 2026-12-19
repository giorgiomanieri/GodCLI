import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { createEffect, onCleanup, onMount } from 'solid-js';

import { isRecord } from '@/format';

/**
 * One terminal of the server, shown with xterm.js. Every device that opens the
 * same id sees the same screen: the server replays the recent output first.
 */
export function TerminalView(props: { id: string; visible: boolean; onClosed?: (reason: string) => void }) {
  let host!: HTMLDivElement;
  let term: Terminal | undefined;
  let resize = () => {};

  onMount(() => {
    const t = new Terminal({
      cursorBlink: true,
      fontFamily: getComputedStyle(document.documentElement).getPropertyValue('--mono').trim() || '"Cascadia Mono", "Cascadia Code", Consolas, monospace',
      fontSize: 13,
      lineHeight: 1.15,
      scrollback: 5000,
      theme: { background: '#131417', foreground: '#e6e6ea', cursor: '#9aa4ff', selectionBackground: '#3a4080' },
    });
    term = t;
    const fit = new FitAddon();
    t.loadAddon(fit);
    t.open(host);

    const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
    const ws = new WebSocket(scheme + '://' + location.host + '/api/terminals/' + props.id + '/ws');
    ws.binaryType = 'arraybuffer';
    const send = (msg: object) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify(msg));
    let sent = '';
    resize = () => {
      // A hidden terminal has no size: it is fitted when shown.
      if (!host.clientWidth || !host.clientHeight) return;
      // Only a real change of size resizes: fitting to the same size again could
      // change the page's layout (a scroll bar coming and going) and start over,
      // and the screen would flicker without end.
      const d = fit.proposeDimensions();
      if (!d || !Number.isFinite(d.cols) || !Number.isFinite(d.rows) || d.cols < 2 || d.rows < 1) return;
      if (d.cols !== t.cols || d.rows !== t.rows) t.resize(d.cols, d.rows);
      const size = t.cols + 'x' + t.rows;
      if (size === sent) return;
      sent = size;
      send({ type: 'resize', cols: t.cols, rows: t.rows });
    };
    ws.onopen = () => {
      sent = '';
      resize();
    };
    ws.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) {
        t.write(new Uint8Array(event.data));
        return;
      }
      if (typeof event.data !== 'string') return;
      try {
        const msg: unknown = JSON.parse(event.data);
        if (isRecord(msg) && msg.type === 'closed') props.onClosed?.(typeof msg.reason === 'string' ? msg.reason : '');
      } catch {
        // not JSON: ignored
      }
    };
    const input = t.onData((data) => send({ type: 'input', data }));
    // At most one fit per frame, however many size changes arrive.
    let frame = 0;
    const observer = new ResizeObserver(() => {
      if (frame) return;
      frame = requestAnimationFrame(() => {
        frame = 0;
        resize();
      });
    });
    observer.observe(host);

    onCleanup(() => {
      observer.disconnect();
      if (frame) cancelAnimationFrame(frame);
      input.dispose();
      ws.close();
      t.dispose();
    });
  });

  createEffect(() => {
    if (props.visible)
      queueMicrotask(() => {
        resize();
        term?.focus();
      });
  });

  return <div class="terminal" ref={host} />;
}
