import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { onCleanup, onMount } from 'solid-js';

/**
 * One terminal of the server, shown with xterm.js. Every device that opens the
 * same id sees the same screen: the server replays the recent output first.
 */
export function TerminalView(props: { id: string; onClosed?: (reason: string) => void }) {
  let host!: HTMLDivElement;

  onMount(() => {
    const term = new Terminal({ cursorBlink: true, fontFamily: 'Cascadia Mono, Consolas, monospace', fontSize: 13, scrollback: 5000 });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);

    const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
    const ws = new WebSocket(`${scheme}://${location.host}/api/terminals/${props.id}/ws`);
    ws.binaryType = 'arraybuffer';
    const send = (msg: object) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify(msg));
    const resize = () => {
      fit.fit();
      send({ type: 'resize', cols: term.cols, rows: term.rows });
    };
    ws.onopen = resize;
    ws.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) {
        term.write(new Uint8Array(event.data));
        return;
      }
      const msg = JSON.parse(event.data);
      if (msg.type === 'closed') props.onClosed?.(msg.reason);
    };
    const input = term.onData((data) => send({ type: 'input', data }));
    const observer = new ResizeObserver(() => resize());
    observer.observe(host);

    onCleanup(() => {
      observer.disconnect();
      input.dispose();
      ws.close();
      term.dispose();
    });
  });

  return <div class="terminal" ref={host} />;
}
