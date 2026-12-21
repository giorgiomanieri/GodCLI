import { createEffect, createMemo, createSignal, For, on, onCleanup, onMount, Show } from 'solid-js';

import { agents } from '@/agents';
import { api } from '@/api';
import { errorText } from '@/format';
import { formatDate, formatNumber, lang, t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { ProviderDot } from '@/ui';

/** The Utilizzo block: plan limits and the tokens of the last days of Claude Code and Codex. */

type UsageProvider = 'claude' | 'codex';
const USAGE_PROVIDERS: UsageProvider[] = ['claude', 'codex'];
const NAMES: Record<UsageProvider, string> = { claude: 'Claude Code', codex: 'Codex' };
const DAYS = 30;

type Tokens = { input: number; output: number; cacheWrite: number; cacheRead: number };
type Day = Tokens & { date: string };
type ModelShare = Tokens & { model: string; messages: number };
type Window = { id: string; kind: 'session' | 'weekly' | 'other'; model?: string; usedPercent: number; windowMinutes?: number; resetsAt?: string; passed?: boolean };
type Limits = {
  status: 'ok' | 'signedOut' | 'expired' | 'refused' | 'setupToken' | 'noData' | 'rateLimited' | 'error';
  plan?: string;
  windows: Window[];
  observedAt?: string;
  stale?: boolean;
  staleReason?: string;
  httpStatus?: number;
  retryAt?: string;
  callsLastHour?: number;
  lastCallAt?: string;
  lastCallStatus?: number;
};
type History = { days: number; timeZone: string; daily: Day[]; models: ModelShare[]; totals: Tokens; messages: number; sessions: number };
type Report = { provider: UsageProvider; signedIn: boolean; limits: Limits; history: History };

/** The series of the chart, bottom to top; each has its colour slot in usage.css. */
const SERIES: { key: keyof Tokens; label: Key; cache: boolean }[] = [
  { key: 'input', label: 'usage.series.input', cache: false },
  { key: 'output', label: 'usage.series.output', cache: false },
  { key: 'cacheWrite', label: 'usage.series.cacheWrite', cache: true },
  { key: 'cacheRead', label: 'usage.series.cacheRead', cache: true },
];

const totalOf = (x: Tokens, cache = true) => x.input + x.output + (cache ? x.cacheWrite + x.cacheRead : 0);

/** 1234 → "1.2k", 3_400_000 → "3.4M", 1_200_000_000 → "1.2B" (in the current language): one decimal
 *  while the figure before the unit is below 10. */
function compact(n: number): string {
  const unit = n >= 1000 ? 1000 ** Math.min(4, Math.floor(Math.log10(n) / 3)) : 1;
  return formatNumber(n, { notation: 'compact', maximumFractionDigits: unit > 1 && n / unit < 10 ? 1 : 0 });
}

/** The top of a chart's axis with a middle line: the smallest round value (1, 1.5, 2, 2.5, 3, 4,
 *  5, 6, 8 × a power of ten, doubled) at or above the peak, so both labels read round. */
function axisTop(peak: number): number {
  if (!(peak > 0)) return 1;
  const half = peak / 2;
  const pow = 10 ** Math.floor(Math.log10(half));
  const step = [1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10].find((m) => m * pow >= half * (1 - 1e-9))! * pow;
  return step * 2;
}

/** "tra 2 ore", "10 minuti fa": an ISO time from now, in the current language. */
function fromNow(iso: string, now = Date.now()): string {
  const ms = Date.parse(iso) - now;
  if (!Number.isFinite(ms)) return '';
  const rtf = new Intl.RelativeTimeFormat(lang(), { numeric: 'auto' });
  const abs = Math.abs(ms);
  const sign = ms < 0 ? -1 : 1;
  if (abs < 60_000) return rtf.format(0, 'second');
  if (abs < 3_600_000) return rtf.format(sign * Math.round(abs / 60_000), 'minute');
  if (abs < 48 * 3_600_000) return rtf.format(sign * Math.round(abs / 3_600_000), 'hour');
  return rtf.format(sign * Math.round(abs / 86_400_000), 'day');
}

/** The zone of the browser, so the server cuts the days where the user does. */
function zoneQuery(): string {
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone ?? '';
  return 'days=' + DAYS + '&tz=' + encodeURIComponent(tz) + '&tzOffset=' + -new Date().getTimezoneOffset();
}

function windowLabel(w: Window): string {
  if (w.kind === 'session') return t('usage.window.session');
  if (w.kind === 'weekly') return w.model ? t('usage.window.weeklyModel', { model: w.model }) : t('usage.window.weekly');
  return t('usage.window.other', { hours: Math.round((w.windowMinutes ?? 0) / 60) });
}

/** A plan code ("max", "pro", "plus") as a name. */
const planName = (p: string) => p.charAt(0).toUpperCase() + p.slice(1);

/** One plan limit: a bar with the share used and when it starts again. */
function LimitRow(props: { w: Window }) {
  const pct = () => Math.round(props.w.usedPercent);
  const level = () => (pct() >= 100 ? 'full' : pct() >= 90 ? 'critical' : pct() >= 75 ? 'warning' : 'normal');
  const reset = () => {
    const w = props.w;
    if (w.passed) return t('usage.passed');
    if (!w.resetsAt) return t('usage.resetUnknown');
    return t('usage.resetsAt', { when: fromNow(w.resetsAt), at: formatDate(w.resetsAt, { weekday: 'short', hour: '2-digit', minute: '2-digit' }) });
  };
  return (
    <div class="usage-limit" data-level={level()}>
      <div class="usage-limit-head">
        <span class="usage-limit-name">{windowLabel(props.w)}</span>
        <Show when={level() === 'critical' || level() === 'full'}>
          <span class="usage-flag">
            <Icon name="alert" size={13} />
            {level() === 'full' ? t('usage.full') : t('usage.near')}
          </span>
        </Show>
        <span class="usage-limit-pct mono">{t('usage.used', { percent: formatNumber(pct()) })}</span>
      </div>
      <div class="usage-bar" role="meter" aria-label={windowLabel(props.w)} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct()} aria-valuetext={t('usage.used', { percent: pct() })}>
        <span class="usage-bar-fill" style={{ width: Math.max(0, Math.min(100, props.w.usedPercent)) + '%' }} />
      </div>
      <p class="usage-limit-reset">{reset()}</p>
    </div>
  );
}

/** Why the limits cannot be shown, or that the ones shown are old. */
function LimitsNotice(props: { provider: UsageProvider; l: Limits }) {
  const time = (iso?: string) => (iso ? formatDate(iso, { hour: '2-digit', minute: '2-digit' }) : '—');
  const text = () => {
    const l = props.l;
    if (l.status === 'ok' && l.stale) {
      if (l.staleReason === 'rateLimited') return t('usage.stale.rateLimited', { time: time(l.retryAt) });
      if (l.staleReason === 'expired') return t('usage.stale.expired');
      if (l.staleReason === 'refused') return t('usage.stale.refused');
      return t('usage.stale.error');
    }
    switch (l.status) {
      case 'signedOut':
        // Not installed at all: signing in is not the first step.
        if (agents()?.find((a) => a.provider === props.provider)?.installed === false)
          return t(props.provider === 'codex' ? 'errors.codexMissing' : 'errors.claudeMissing');
        return t(('usage.status.signedOut.' + props.provider) as Key);
      case 'expired':
        return t('usage.status.expired');
      case 'refused':
        return t('usage.status.refused', { code: l.httpStatus ? ' (HTTP ' + l.httpStatus + ')' : '' });
      case 'setupToken':
        return t('usage.status.setupToken');
      case 'noData':
        return t('usage.status.noData');
      case 'rateLimited':
        return t('usage.status.rateLimited', { time: time(l.retryAt) });
      case 'error':
        return t('usage.status.error', { code: l.httpStatus ? ' (HTTP ' + l.httpStatus + ')' : '' });
    }
    return '';
  };
  // An expired token is the normal state after a few hours without claude: a notice, not an error.
  const error = () => props.l.status === 'error' || props.l.status === 'refused';
  return (
    <Show when={text()}>
      <div class={'banner ' + (error() ? 'error' : 'attention')} role="status">
        <Icon name={error() ? 'alert' : 'info'} size={18} />
        <span class="banner-text">
          {text()}
          <Show when={(props.l.status === 'rateLimited' || props.l.staleReason === 'rateLimited') && props.l.callsLastHour}>
            <small class="muted" style={{ display: 'block', 'margin-top': '4px' }}>
              {t('usage.calls', { n: String(props.l.callsLastHour) })}
            </small>
          </Show>
        </span>
      </div>
    </Show>
  );
}

/** Tokens per day, stacked bars, with a tooltip per day and the same data as a table. */
function DailyChart(props: { h: History }) {
  const [cache, setCache] = createSignal(true);
  const [hover, setHover] = createSignal<number>();
  const series = createMemo(() => SERIES.filter((s) => (cache() || !s.cache) && props.h.totals[s.key] > 0));
  const peak = createMemo(() => axisTop(Math.max(1, ...props.h.daily.map((d) => totalOf(d, cache())))));
  const dayLabel = (date: string, long = false) => formatDate(date + 'T12:00:00', long ? { weekday: 'short', day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short' });
  const shown = () => (hover() === undefined ? undefined : props.h.daily[hover()!]);
  return (
    <div class="usage-chart-wrap">
      <div class="usage-chart-tools">
        <div class="seg" role="group" aria-label={t('usage.cacheHint')}>
          <button type="button" aria-pressed={cache()} onClick={() => setCache(true)}>
            {t('usage.withCache')}
          </button>
          <button type="button" aria-pressed={!cache()} onClick={() => setCache(false)}>
            {t('usage.withoutCache')}
          </button>
        </div>
        <ul class="usage-legend">
          <For each={series()}>
            {(s) => (
              <li>
                <span class="usage-swatch" data-series={s.key} aria-hidden="true" />
                {t(s.label)}
              </li>
            )}
          </For>
        </ul>
      </div>
      <div class="usage-chart" role="img" aria-label={t('usage.chartAria', { days: props.h.days })} onMouseLeave={() => setHover(undefined)}>
        <div class="usage-axis" aria-hidden="true">
          <span>{compact(peak())}</span>
          <span>{compact(peak() / 2)}</span>
          <span>0</span>
        </div>
        <div class="usage-plot">
          <div class="usage-grid" aria-hidden="true">
            <span />
            <span />
            <span />
          </div>
          <div class="usage-cols">
            <For each={props.h.daily}>
              {(d, i) => (
                <div
                  class="usage-col"
                  classList={{ on: hover() === i() }}
                  tabIndex={-1}
                  onMouseEnter={() => setHover(i())}
                  onClick={() => setHover(i())}
                >
                  <div class="usage-stack" style={{ height: (totalOf(d, cache()) / peak()) * 100 + '%' }}>
                    <For each={series()}>{(s) => <Show when={d[s.key] > 0}><span class="usage-seg" data-series={s.key} style={{ 'flex-grow': d[s.key] }} /></Show>}</For>
                  </div>
                </div>
              )}
            </For>
          </div>
          <Show when={shown()}>
            {(d) => (
              <div class="usage-tip" style={{ left: ((hover()! + 0.5) / props.h.daily.length) * 100 + '%' }} classList={{ right: hover()! > props.h.daily.length / 2 }}>
                <strong>{dayLabel(d().date, true)}</strong>
                <For each={series()}>
                  {(s) => (
                    <span class="usage-tip-row">
                      <span class="usage-swatch" data-series={s.key} aria-hidden="true" />
                      <span class="grow">{t(s.label)}</span>
                      <span class="mono">{formatNumber(d()[s.key])}</span>
                    </span>
                  )}
                </For>
                <span class="usage-tip-row total">
                  <span class="grow">{t('usage.dayTotal')}</span>
                  <span class="mono">{formatNumber(totalOf(d(), cache()))}</span>
                </span>
              </div>
            )}
          </Show>
        </div>
      </div>
      <div class="usage-xaxis" aria-hidden="true">
        <span>{dayLabel(props.h.daily[0]?.date ?? '')}</span>
        <span>{dayLabel(props.h.daily[Math.floor(props.h.daily.length / 2)]?.date ?? '')}</span>
        <span>{dayLabel(props.h.daily[props.h.daily.length - 1]?.date ?? '')}</span>
      </div>
      <details class="usage-table">
        <summary>{t('usage.table')}</summary>
        <div class="usage-table-scroll">
          <table>
            <thead>
              <tr>
                <th scope="col">{t('usage.date')}</th>
                <For each={SERIES}>{(s) => <th scope="col">{t(s.label)}</th>}</For>
                <th scope="col">{t('usage.dayTotal')}</th>
              </tr>
            </thead>
            <tbody>
              <For each={[...props.h.daily].reverse().filter((d) => totalOf(d) > 0)}>
                {(d) => (
                  <tr>
                    <th scope="row">{dayLabel(d.date, true)}</th>
                    <For each={SERIES}>{(s) => <td class="mono">{formatNumber(d[s.key])}</td>}</For>
                    <td class="mono">{formatNumber(totalOf(d))}</td>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </div>
      </details>
    </div>
  );
}

/** Whether "the last days" is unfolded: the same for both agents, kept in this browser. */
const HISTORY_KEY = 'godcli-usage-history-open';
const [historyOpen, setHistoryOpenSignal] = createSignal(readHistoryOpen());
function readHistoryOpen(): boolean {
  try {
    return localStorage.getItem(HISTORY_KEY) !== '0';
  } catch {
    return true;
  }
}
function setHistoryOpen(open: boolean) {
  if (open === historyOpen()) return;
  setHistoryOpenSignal(open);
  try {
    localStorage.setItem(HISTORY_KEY, open ? '1' : '0');
  } catch {
    // storage blocked: it stays as chosen until the page reloads
  }
}

/** One agent: plan, limits, the last days and the models. */
function ProviderUsage(props: { r: Report }) {
  const p = () => props.r.provider;
  const h = () => props.r.history;
  const l = () => props.r.limits;
  const total = () => totalOf(h().totals);
  const observed = () => {
    const at = l().observedAt;
    if (!at || l().status !== 'ok') return '';
    return p() === 'codex' ? t('usage.observedCodex', { ago: fromNow(at) }) : t('usage.observedClaude', { ago: fromNow(at) });
  };
  return (
    <section class="usage-card" aria-labelledby={'usage-h-' + p()}>
      <header class="usage-card-head">
        <ProviderDot provider={p()} />
        <h3 id={'usage-h-' + p()}>{NAMES[p()]}</h3>
        <Show when={l().plan}>{(plan) => <span class={'badge ' + p()}>{t('usage.plan', { plan: planName(plan()) })}</span>}</Show>
        <Show when={!props.r.signedIn}>
          <span class="usage-signed-out">{t('usage.notSigned')}</span>
        </Show>
      </header>
      {/* Limits and history at the left, the models beside them when the card is wide enough. */}
      <div class="usage-card-body">
      <div class="usage-card-main">
      <div class="usage-block">
        <h4>{t('usage.limits')}</h4>
        <LimitsNotice provider={p()} l={l()} />
        <Show when={l().windows.length}>
          <div class="usage-limits">
            <For each={l().windows}>{(w) => <LimitRow w={w} />}</For>
          </div>
        </Show>
        <Show when={observed()}>
          <p class="field-hint">{observed()}</p>
        </Show>
      </div>
      <details class="usage-block usage-fold" open={historyOpen()} onToggle={(e) => setHistoryOpen(e.currentTarget.open)}>
        <summary>
          <h4>{t('usage.history', { days: h().days })}</h4>
        </summary>
        <Show when={total() > 0} fallback={<p class="muted">{t('usage.noHistory', { days: h().days })}</p>}>
          <dl class="usage-stats">
            <div>
              <dt>{t('usage.total')}</dt>
              <dd>{compact(total())}</dd>
            </div>
            <div>
              <dt>{t('usage.series.input')}</dt>
              <dd>{compact(h().totals.input)}</dd>
            </div>
            <div>
              <dt>{t('usage.series.output')}</dt>
              <dd>{compact(h().totals.output)}</dd>
            </div>
            <div>
              <dt>{t('usage.messages')}</dt>
              <dd>{formatNumber(h().messages)}</dd>
            </div>
            <div>
              <dt>{t('usage.sessions')}</dt>
              <dd>{formatNumber(h().sessions)}</dd>
            </div>
          </dl>
          <DailyChart h={h()} />
        </Show>
      </details>
      </div>
      <Show when={h().models.length}>
        <div class="usage-block usage-card-models">
          <h4>{t('usage.models')}</h4>
          <ul class="usage-models">
            <For each={h().models}>
              {(m) => {
                const share = () => (total() ? (totalOf(m) / total()) * 100 : 0);
                return (
                  <li>
                    <div class="usage-model-head">
                      <span class="usage-model-name mono">{m.model}</span>
                      <span class="usage-model-tokens mono">{compact(totalOf(m))}</span>
                    </div>
                    <div class="usage-bar thin" aria-hidden="true">
                      <span class="usage-bar-fill" style={{ width: share() + '%' }} />
                    </div>
                    <span class="field-hint">{t('usage.modelShare', { percent: formatNumber(share(), { maximumFractionDigits: share() < 10 ? 1 : 0 }), count: m.messages })}</span>
                  </li>
                );
              }}
            </For>
          </ul>
        </div>
      </Show>
      </div>
    </section>
  );
}

/** "Utilizzo" in Impostazioni: both agents, read again with the refresh button. */
export function UsagePanel(props: { active?: boolean }) {
  const [reports, setReports] = createSignal<Partial<Record<UsageProvider, Report>>>({});
  const [errors, setErrors] = createSignal<Partial<Record<UsageProvider, string>>>({});
  const [busy, setBusy] = createSignal(false);
  const [loadedAt, setLoadedAt] = createSignal('');
  const [, setTick] = createSignal(0);
  let alive = true;
  onCleanup(() => (alive = false));
  // The "tra 2 ore" texts move on by themselves.
  const tick = setInterval(() => setTick((n) => n + 1), 30_000);
  onCleanup(() => clearInterval(tick));
  const load = async () => {
    if (busy()) return;
    setBusy(true);
    await Promise.all(
      USAGE_PROVIDERS.map(async (p) => {
        try {
          const r = await api<Report>('/usage/' + p + '?' + zoneQuery());
          if (alive) {
            setReports((x) => ({ ...x, [p]: r }));
            setErrors((x) => ({ ...x, [p]: '' }));
          }
        } catch (e) {
          if (alive) setErrors((x) => ({ ...x, [p]: errorText(e) }));
        }
      }),
    );
    if (alive) {
      setBusy(false);
      setLoadedAt(new Date().toISOString());
    }
  };
  onMount(() => void load());
  // A pane kept mounted while hidden reads again each time it is shown.
  createEffect(on(() => props.active, (on, was) => { if (on && was === false) void load(); }, { defer: true }));
  // While Claude's token is expired or refused, the limits are read again (without the history)
  // every 20 seconds, so they come back as soon as claude renews the token.
  const waitingForToken = () => {
    const l = reports().claude?.limits;
    return !!l && (l.status === 'expired' || l.status === 'refused' || (l.stale === true && (l.staleReason === 'expired' || l.staleReason === 'refused')));
  };
  const recheck = setInterval(async () => {
    if (!waitingForToken() || busy() || document.hidden) return;
    try {
      const r = await api<Report>('/usage/claude?only=limits');
      if (alive) setReports((x) => (x.claude ? { ...x, claude: { ...x.claude, limits: r.limits, signedIn: r.signedIn } } : x));
    } catch {
      // the next tick tries again; the refresh button shows a real failure
    }
  }, 20_000);
  onCleanup(() => clearInterval(recheck));
  return (
    <div class="set-pane usage">
      <div class="usage-top">
        <p class="field-hint grow">{t('usage.intro')}</p>
        <button type="button" class="btn sm" disabled={busy()} onClick={() => void load()}>
          <Show when={busy()} fallback={<Icon name="refresh" size={14} />}>
            <span class="spinner" aria-hidden="true" />
          </Show>
          {t('usage.refresh')}
        </button>
      </div>
      <Show when={loadedAt()}>
        <p class="usage-updated muted" role="status">
          {t('usage.updated', { ago: fromNow(loadedAt()) })}
        </p>
      </Show>
      <For each={USAGE_PROVIDERS}>
        {(p) => (
          <>
            <Show when={errors()[p]}>
              <div class="banner error" role="alert">
                <Icon name="alert" size={18} />
                <span class="banner-text">{t('usage.loadFailed', { error: errors()[p]! })}</span>
              </div>
            </Show>
            <Show
              when={reports()[p]}
              fallback={
                <Show when={!errors()[p]}>
                  <p class="muted">
                    <span class="spinner" aria-hidden="true" /> {t('common.loading')}
                  </p>
                </Show>
              }
            >
              {(r) => <ProviderUsage r={r()} />}
            </Show>
          </>
        )}
      </For>
    </div>
  );
}
