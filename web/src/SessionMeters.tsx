import { createEffect, createMemo, createSignal, onCleanup, Show } from 'solid-js';

import { isRecord, tokens } from '@/format';
import { formatNumber, t } from '@/i18n';
import { appearance } from '@/settings';
import type { CacheInfo, ContextInfo, Message } from '@/types';

/** A small ring that fills to a fraction. */
function Ring(props: { fraction: number }) {
  const C = 2 * Math.PI * 6;
  const f = () => Math.max(0, Math.min(1, props.fraction));
  return (
    <svg class="ring" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
      <circle class="ring-track" cx="8" cy="8" r="6" fill="none" stroke-width="2.4" />
      <circle
        class="ring-fill"
        cx="8"
        cy="8"
        r="6"
        fill="none"
        stroke-width="2.4"
        stroke-linecap="round"
        stroke-dasharray={String(C)}
        stroke-dashoffset={String(C * (1 - f()))}
        transform="rotate(-90 8 8)"
      />
    </svg>
  );
}

/** A short bar that fills to a fraction. */
function FillBar(props: { fraction: number }) {
  const f = () => Math.max(0, Math.min(1, props.fraction));
  return (
    <span class="fill-bar" aria-hidden="true">
      <span class="fill-bar-in" style={{ width: (f() * 100).toFixed(1) + '%' }} />
    </span>
  );
}

/** How full the context window is: a bar and the percentage, the token counts in the tooltip. */
export function ContextMeter(props: { context: ContextInfo }) {
  const fraction = () => (props.context.total > 0 ? props.context.used / props.context.total : 0);
  const percent = () => formatNumber(Math.min(1, fraction()), { style: 'percent', maximumFractionDigits: 0 });
  const tone = () => (fraction() >= 0.9 ? 'danger' : fraction() >= 0.75 ? 'warn' : 'ok');
  const counts = () => t('meters.contextTitle', { used: tokens(props.context.used), total: tokens(props.context.total) });
  return (
    <span class={'meter ' + tone()} role="img" title={counts()} aria-label={t('meters.contextAria', { percent: percent(), used: tokens(props.context.used), total: tokens(props.context.total) })}>
      <FillBar fraction={fraction()} />
      <span aria-hidden="true">{percent()}</span>
    </span>
  );
}

const clock = (ms: number) => {
  const s = Math.max(0, Math.ceil(ms / 1000));
  return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');
};

/** Time left on the prompt cache: a ring that empties and mm:ss, grey once it has expired. serverNow corrects this computer's clock. */
export function CacheTimer(props: { cache: CacheInfo; serverNow?: number; receivedAt: number; active: boolean }) {
  const [tick, setTick] = createSignal(Date.now());
  createEffect(() => {
    if (!props.active) return;
    setTick(Date.now());
    const id = setInterval(() => setTick(Date.now()), 1000);
    onCleanup(() => clearInterval(id));
  });
  const left = createMemo(() => {
    const skew = props.serverNow ? props.serverNow - props.receivedAt : 0;
    return props.cache.lastRequestAt + props.cache.ttlMs - (tick() + skew);
  });
  const expired = () => left() <= 0;
  return (
    <Show
      when={!expired()}
      fallback={
        <span class="meter off" role="img" title={t('meters.cacheExpiredTitle')} aria-label={t('meters.cacheExpiredTitle')}>
          <Ring fraction={0} />
          <span aria-hidden="true">{t('meters.cacheExpired')}</span>
        </span>
      }
    >
      <span class="meter" role="img" title={t('meters.cacheTitle', { time: clock(left()) })} aria-label={t('meters.cacheTitle', { time: clock(left()) })}>
        <Ring fraction={left() / props.cache.ttlMs} />
        <span aria-hidden="true">{clock(left())}</span>
      </span>
    </Show>
  );
}

const num = (r: Record<string, unknown>, keys: string[]): number => {
  for (const k of keys) {
    const v = r[k];
    if (typeof v === 'number' && Number.isFinite(v)) return v;
  }
  return 0;
};

/** The four token counts of a response, whatever spelling the server used; undefined when there are none. */
export function readUsage(raw: Message['responseUsage']) {
  if (!isRecord(raw)) return undefined;
  const usage = {
    input: num(raw, ['input', 'inputTokens', 'input_tokens']),
    output: num(raw, ['output', 'outputTokens', 'output_tokens']),
    cacheRead: num(raw, ['cacheRead', 'cacheReadTokens', 'cacheReadInputTokens', 'cache_read', 'cache_read_input_tokens']),
    cacheCreation: num(raw, ['cacheCreation', 'cacheCreationTokens', 'cacheCreationInputTokens', 'cache_creation', 'cache_creation_input_tokens']),
  };
  return usage.input || usage.output || usage.cacheRead || usage.cacheCreation ? usage : undefined;
}

/** "↑1.2k ↓340 · cache 18k": what a response cost, small under the answer. */
export function UsageLine(props: { usage: Message['responseUsage'] }) {
  const usage = () => (appearance().showUsage ? readUsage(props.usage) : undefined);
  return (
    <Show when={usage()}>
      {(u) => (
        <div
          class="usage-line"
          title={t('usage.title', { input: tokens(u().input), output: tokens(u().output), read: tokens(u().cacheRead), write: tokens(u().cacheCreation) })}
        >
          {'↑' + tokens(u().input) + ' ↓' + tokens(u().output)}
          <Show when={u().cacheRead > 0}>{' · ' + t('usage.cache', { tokens: tokens(u().cacheRead) })}</Show>
        </div>
      )}
    </Show>
  );
}
