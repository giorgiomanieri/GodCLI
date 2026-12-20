import { createMemo, createResource, createSignal, For, onCleanup, Show } from 'solid-js';

import { AgentBadge } from '@/AgentBadge';
import { loadAgents } from '@/agents';
import { api } from '@/api';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { MessageMarkdown } from '@/MessageMarkdown';
import { parseInput } from '@/tools';
import type { Message } from '@/types';

/** A call of GodCLI's MCP tool local_agent, whatever agent made it. */
export const isLocalAgentTool = (m: Message) => m.kind === 'tool_use' && /(^|[_.])local_agent$/.test(m.toolName ?? '');

type RunInfo = { id: string; task: string; model?: string; started: number; ended?: number; steps: number; tool?: string; last?: string; error?: string };

const elapsed = (from: number, to = Date.now()) => {
  const s = Math.max(0, Math.round((to - from) / 1000));
  return s < 60 ? s + ' s' : Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');
};

/** The row of a local task: the model's mark, its state live, and when open the task and the answer. */
export function LocalAgentRow(props: { message: Message; sessionId?: string; open: boolean; onToggle: () => void }) {
  const input = createMemo(() => parseInput(props.message.toolInput));
  const task = () => (typeof input().task === 'string' ? (input().task as string) : '');
  const result = () => props.message.toolResult;
  const parsed = createMemo(() => {
    // In Code Mode the result comes back as the tool's structured output.
    const u = (result() as { toolUseResult?: unknown } | undefined)?.toolUseResult as { model?: string; answer?: string } | string | undefined;
    if (u && typeof u === 'object' && typeof u.answer === 'string') return { model: u.model, answer: u.answer };
    const c = result()?.content;
    const text = typeof c === 'string' ? c : '';
    try {
      const j = JSON.parse(text) as { model?: string; answer?: string };
      return { model: j.model, answer: j.answer ?? text };
    } catch {
      return { model: undefined, answer: text };
    }
  });
  const status = () => (!result() ? 'running' : result()?.isError || props.message.isError ? 'failed' : 'done');
  // While it runs, the server's record of it: steps, tool in use, last words.
  const [now, setNow] = createSignal(Date.now());
  const [run, setRun] = createSignal<RunInfo>();
  const poll = async () => {
    if (status() !== 'running' || !props.sessionId) return;
    try {
      const list = await api<RunInfo[]>(`/localagent/runs?provider=${encodeURIComponent(props.message.provider)}&sessionId=${encodeURIComponent(props.sessionId)}`);
      const head = task().replace(/\s+/g, ' ').trim().slice(0, 120);
      setRun([...list].reverse().find((r) => r.task.startsWith(head)) ?? list[list.length - 1]);
    } catch {
      /* the next tick */
    }
  };
  void poll();
  const timer = setInterval(() => {
    setNow(Date.now());
    void poll();
  }, 2000);
  onCleanup(() => clearInterval(timer));
  const model = () => parsed().model || run()?.model;
  const detail = () => {
    const r = run();
    if (status() !== 'running' || !r) return '';
    const parts = [elapsed(r.started, now()), t('la.steps', { count: r.steps })];
    if (r.tool) parts.push(t('la.now', { tool: r.tool }));
    return parts.join(' · ');
  };
  return (
    <div class="cv-wf la-row" classList={{ error: status() === 'failed' }}>
      <button type="button" class="work-line cv-wf-line" aria-expanded={props.open} onClick={() => props.onToggle()}>
        <Show when={model()} fallback={<Icon name="cpu" size={14} />}>
          <AgentBadge provider="strata" model={model()} />
        </Show>
        <span class="work-name">{t('la.title')}</span>
        <span class="work-target">{detail() || task()}</span>
        <span class={'cv-wf-status ' + (status() === 'running' ? 'running' : status())}>
          <Show when={status() === 'running'}>
            <span class="cv-wf-dot" aria-hidden="true" />
          </Show>
          <Show when={status() === 'failed'}>
            <Icon name="alert" size={12} />
          </Show>
          <Show when={status() === 'done'}>
            <Icon name="check" size={12} />
          </Show>
          {t(('la.' + status()) as 'la.done')}
        </span>
        <Icon name="chevron" size={14} class="chev" />
      </button>
      <Show when={props.open}>
        <div class="work-body la-body">
          <strong class="la-label">{t('la.task')}</strong>
          <p class="la-text">{task()}</p>
          <Show when={status() === 'running' && run()?.last}>
            <p class="la-text muted">{run()?.last}</p>
          </Show>
          <Show when={status() !== 'running'}>
            <strong class="la-label">{t('la.answer')}</strong>
            <MessageMarkdown class="markdown" text={parsed().answer} cwd="" />
          </Show>
        </div>
      </Show>
    </div>
  );
}

type ServerState = {
  installed: boolean;
  running: boolean;
  model?: string;
  profiles: { id: string; model: string; context?: number; active: boolean }[];
  busy?: string;
  error?: string;
};

/** Settings, Agents, Strata: the local server, on or off, and the model it loads. */
export function StrataServerPanel() {
  const [state, { refetch, mutate }] = createResource(() => api<ServerState>('/strata/server'));
  const [pick, setPick] = createSignal('');
  const [err, setErr] = createSignal('');
  const timer = setInterval(() => {
    if (state()?.busy) void refetch();
  }, 3000);
  onCleanup(() => clearInterval(timer));
  const chosen = () => pick() || state()?.profiles.find((p) => p.active)?.id || state()?.profiles[0]?.id || '';
  const act = async (action: 'start' | 'stop') => {
    setErr('');
    try {
      mutate(await api<ServerState>('/strata/server', { method: 'POST', json: { action, profile: chosen() } }));
      void loadAgents(true);
    } catch (e) {
      setErr(errorText(e));
    }
  };
  return (
    <section class="sv-panel">
      <header class="sv-head">
        <strong>{t('sv.title')}</strong>
        <span class="sv-state" classList={{ on: !!state()?.running }}>
          <span class="dot" classList={{ strata: !!state()?.running }} />
          {state()?.busy === 'start' ? t('sv.starting') : state()?.busy === 'stop' ? t('sv.stopping') : state()?.running ? t('sv.running', { model: state()?.model ?? '' }) : t('sv.stopped')}
        </span>
      </header>
      <p class="field-hint">{t('sv.sub')}</p>
      <Show when={state()?.installed !== false} fallback={<p class="muted">{t('sv.notInstalled')}</p>}>
        <div class="sv-row">
          <label class="field grow">
            <span class="visually-hidden">{t('sv.model')}</span>
            <select class="input" value={chosen()} onChange={(e) => setPick(e.currentTarget.value)} disabled={!!state()?.busy}>
              <For each={state()?.profiles ?? []}>
                {(p) => (
                  <option value={p.id}>
                    {p.id}
                    {p.context ? ' · ' + t('sv.context', { k: Math.round(p.context / 1024) }) : ''}
                    {p.active ? ' · ' + t('sv.active') : ''}
                  </option>
                )}
              </For>
            </select>
          </label>
          <button type="button" class="btn primary sm" disabled={!!state()?.busy || !chosen()} onClick={() => void act('start')}>
            <Icon name="send" size={14} /> {t('sv.start')}
          </button>
          <button type="button" class="btn sm" disabled={!!state()?.busy || !state()?.running} onClick={() => void act('stop')}>
            <Icon name="stop" size={14} /> {t('sv.stop')}
          </button>
        </div>
      </Show>
      <Show when={err() || state()?.error}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={16} />
          <span class="banner-text">{err() || state()?.error}</span>
        </div>
      </Show>
    </section>
  );
}
