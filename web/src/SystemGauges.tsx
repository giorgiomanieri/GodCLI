import { createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { formatNumber, t } from '@/i18n';

/** The computer's load as the server measures it (internal/sysload). */
type Load = { cpu: number; ram: number; gpu: number | null; gpuName?: string; ramUsed: number; ramTotal: number; ok: boolean };

const STORE_KEY = 'godcli.sysGauges';
const [shown, setShownSignal] = createSignal(localStorage.getItem(STORE_KEY) !== 'off');

/** Whether the bar shows the gauges (kept on this computer). */
export const gaugesShown = shown;
export function toggleGauges() {
  const next = !shown();
  setShownSignal(next);
  localStorage.setItem(STORE_KEY, next ? 'on' : 'off');
}

/* One poll for every bar on the page, only while a gauge is drawn and the page is visible. */
const EVERY_MS = 2000;
const [load, setLoad] = createSignal<Load>();
let users = 0;
let timer: ReturnType<typeof setInterval> | undefined;
const poll = () => {
  if (document.visibilityState !== 'visible') return;
  api<Load>('/system/load')
    .then(setLoad)
    .catch(() => undefined);
};
function use() {
  if (users++ === 0) {
    poll();
    timer = setInterval(poll, EVERY_MS);
  }
  return () => {
    if (--users === 0) {
      clearInterval(timer);
      timer = undefined;
    }
  };
}

/** Green at 0 %, through yellow, to red at 100 %. */
export const loadColor = (percent: number) => `hsl(${Math.round(120 * (1 - Math.max(0, Math.min(100, percent)) / 100))} 75% 45%)`;

/** One measure: its name and value on a line, a bar under them coloured by the load. */
function Gauge(props: { name: string; value: number | null; title: string }) {
  const v = () => (props.value === null ? 0 : Math.max(0, Math.min(100, props.value)));
  const text = () => (props.value === null ? '—' : formatNumber(Math.round(props.value)) + '%');
  return (
    <span class="sys-gauge" classList={{ off: props.value === null }} role="img" title={props.title} aria-label={props.title}>
      <span class="sys-gauge-line" aria-hidden="true">
        <span class="sys-gauge-name">{props.name}</span>
        <span class="sys-gauge-pct">{text()}</span>
      </span>
      <span class="sys-gauge-bar" aria-hidden="true">
        <span class="sys-gauge-fill" style={{ width: v() + '%', background: loadColor(v()) }} />
      </span>
    </span>
  );
}

const gb = (bytes: number) => formatNumber(bytes / 2 ** 30, { maximumFractionDigits: 1 }) + ' GB';
const pct = (v: number) => formatNumber(Math.round(v)) + '%';

/** CPU, GPU and memory of this computer, for the session bar. */
export function SystemGauges() {
  onMount(() => onCleanup(use()));
  const items = () => {
    const l = load();
    if (!l?.ok) return [];
    return [
      { name: t('gauges.cpu'), value: l.cpu, title: t('gauges.title', { name: t('gauges.cpu'), percent: pct(l.cpu) }) },
      {
        name: t('gauges.gpu'),
        value: l.gpu,
        title: l.gpu === null ? t('gauges.gpuMissing') : t('gauges.title', { name: l.gpuName || t('gauges.gpu'), percent: pct(l.gpu) }),
      },
      { name: t('gauges.ram'), value: l.ram, title: t('gauges.ramTitle', { used: gb(l.ramUsed), total: gb(l.ramTotal), percent: pct(l.ram) }) },
    ];
  };
  return (
    <Show when={items().length}>
      <div class="sys-gauges" role="group" aria-label={t('gauges.aria')}>
        <For each={items()}>{(g) => <Gauge name={g.name} value={g.value} title={g.title} />}</For>
      </div>
    </Show>
  );
}
