import { createMemo, createResource, createSignal, For, onCleanup, Show } from 'solid-js';

import { AgentBadge } from '@/AgentBadge';
import { loadAgents } from '@/agents';
import { api } from '@/api';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { MessageMarkdown } from '@/MessageMarkdown';
import { openExternal } from '@/remote';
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

type OllamaOp = { busy: boolean; step?: string; completed?: number; total?: number; error?: string };
type OllamaState = {
  installed: boolean;
  running: boolean;
  version?: string;
  models: { name: string; size: number; parameters?: string; quantization?: string }[];
  modelsDir: string;
  install: OllamaOp;
  pulls: Record<string, OllamaOp>;
  canInstall: boolean;
};

const gb = (n?: number) => (n ? (n / 1e9).toFixed(n > 1e10 ? 0 : 1) + ' GB' : '');
const pct = (o: OllamaOp) => (o.total ? Math.floor(((o.completed ?? 0) * 100) / o.total) + '%' : '');

/** Settings, Agents, Ollama: install it, start it, download and delete models, and where they are kept. */
export function OllamaPanel() {
  const [state, { refetch, mutate }] = createResource(() => api<OllamaState>('/ollama'));
  const [model, setModel] = createSignal('');
  const [dir, setDir] = createSignal<string>();
  const [err, setErr] = createSignal('');
  const busy = () => !!state()?.install.busy || Object.values(state()?.pulls ?? {}).some((p) => p.busy);
  let wasBusy = false;
  const timer = setInterval(() => {
    if (busy()) {
      wasBusy = true;
      void refetch();
    } else if (wasBusy) {
      wasBusy = false;
      void loadAgents(true);
    }
  }, 1500);
  onCleanup(() => clearInterval(timer));
  const call = async (path: string, init: Parameters<typeof api>[1]) => {
    setErr('');
    try {
      mutate(await api<OllamaState>(path, init));
      void loadAgents(true);
      return true;
    } catch (e) {
      setErr(errorText(e));
      return false;
    }
  };
  const pull = async () => {
    const m = model().trim();
    if (m && (await call('/ollama/pull', { method: 'POST', json: { model: m } }))) setModel('');
  };
  const installText = (o: OllamaOp) =>
    o.step === 'download' ? t('ol.downloading', { pct: pct(o), size: gb(o.total) }) : o.step === 'verify' ? t('ol.verifying') : o.step === 'start' ? t('ol.starting') : t('ol.installing');
  return (
    <section class="sv-panel">
      <header class="sv-head">
        <strong>{t('ol.title')}</strong>
        <span class="sv-state" classList={{ on: !!state()?.running }}>
          <span class="dot" classList={{ ollama: !!state()?.running }} />
          {state()?.running ? t('ol.running', { version: state()?.version ?? '' }) : state()?.installed ? t('ol.stopped') : t('ol.notInstalled')}
        </span>
      </header>
      <p class="field-hint">{t('ol.sub')}</p>
      <Show when={state()}>
        {(s) => (
          <>
            <Show when={!s().installed}>
              <div class="sv-row">
                <Show when={s().install.busy} fallback={
                  <Show when={s().canInstall} fallback={<button type="button" class="btn sm" onClick={() => openExternal('https://ollama.com/download')}>{t('ol.download')}</button>}>
                    <button type="button" class="btn primary sm" onClick={() => void call('/ollama/install', { method: 'POST' })}>
                      <Icon name="download" size={14} /> {t('ol.install')}
                    </button>
                    <span class="field-hint grow">{t('ol.installHint')}</span>
                  </Show>
                }>
                  <span class="spinner" aria-hidden="true" />
                  <span class="grow">{installText(s().install)}</span>
                </Show>
              </div>
            </Show>
            <Show when={s().installed && !s().running && !s().install.busy}>
              <div class="sv-row">
                <button type="button" class="btn primary sm" onClick={() => void call('/ollama/start', { method: 'POST' })}>
                  <Icon name="send" size={14} /> {t('ol.start')}
                </button>
              </div>
            </Show>
            <Show when={s().running}>
              <div class="ol-models">
                <For each={s().models} fallback={<p class="muted">{t('ol.noModels')}</p>}>
                  {(m) => (
                    <div class="sv-row">
                      <span class="mono grow">{m.name}</span>
                      <span class="muted">{[m.parameters, m.quantization, gb(m.size)].filter(Boolean).join(' · ')}</span>
                      <button type="button" class="btn sm ghost" aria-label={t('ol.delete', { model: m.name })} title={t('ol.delete', { model: m.name })}
                        onClick={() => void call('/ollama/delete', { method: 'POST', json: { model: m.name } })}>
                        <Icon name="trash" size={14} />
                      </button>
                    </div>
                  )}
                </For>
                <For each={Object.entries(s().pulls)}>
                  {([name, p]) => (
                    <div class="sv-row">
                      <Show when={p.busy} fallback={<Icon name="alert" size={14} />}>
                        <span class="spinner" aria-hidden="true" />
                      </Show>
                      <span class="mono">{name}</span>
                      <span class="grow muted">{p.error ? p.error : [p.step, pct(p), gb(p.total)].filter(Boolean).join(' · ')}</span>
                    </div>
                  )}
                </For>
              </div>
              <form class="sv-row" onSubmit={(e) => (e.preventDefault(), void pull())}>
                <label class="field grow">
                  <span class="visually-hidden">{t('ol.pullLabel')}</span>
                  <input class="input mono" value={model()} onInput={(e) => setModel(e.currentTarget.value)} placeholder="qwen3:8b" />
                </label>
                <button type="submit" class="btn sm" disabled={!model().trim()}>
                  <Icon name="download" size={14} /> {t('ol.pull')}
                </button>
              </form>
              <p class="field-hint">{t('ol.pullHint')}</p>
            </Show>
            <Show when={s().installed}>
              <form class="sv-row" onSubmit={(e) => (e.preventDefault(), void call('/ollama/models-dir', { method: 'PUT', json: { dir: dir() ?? s().modelsDir } }))}>
                <label class="field grow">
                  <span class="field-hint">{t('ol.dir')}</span>
                  <input class="input mono" value={dir() ?? s().modelsDir} onInput={(e) => setDir(e.currentTarget.value)} />
                </label>
                <button type="submit" class="btn sm" disabled={dir() === undefined || dir() === s().modelsDir}>
                  {t('ol.saveDir')}
                </button>
              </form>
              <p class="field-hint">{t('ol.dirHint')}</p>
            </Show>
          </>
        )}
      </Show>
      <Show when={err() || state()?.install.error}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={16} />
          <span class="banner-text">{err() || state()?.install.error}</span>
        </div>
      </Show>
    </section>
  );
}

type ApiEndpoint = { id: string; name: string; baseUrl: string; hasKey: boolean; keyEnv?: string; models: string[] };
type ApiState = { endpoints: ApiEndpoint[]; presets: { id: string; name: string; baseUrl: string }[] };

/** One saved API: address, key (written, never shown), the models it offers. */
function ApiEndpointForm(props: { ep: ApiEndpoint; onState: (s: ApiState) => void }) {
  const [base, setBase] = createSignal(props.ep.baseUrl);
  const [key, setKey] = createSignal('');
  const [models, setModels] = createSignal(props.ep.models.join('\n'));
  const [busy, setBusy] = createSignal(false);
  const [err, setErr] = createSignal('');
  const run = async (f: () => Promise<ApiState>) => {
    setErr('');
    setBusy(true);
    try {
      const s = await f();
      props.onState(s);
      const ep = s.endpoints.find((e) => e.id === props.ep.id);
      if (ep) setModels(ep.models.join('\n'));
      setKey('');
      void loadAgents(true);
    } catch (e) {
      setErr(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const path = '/llmapi/endpoints/' + encodeURIComponent(props.ep.id);
  const saveIt = () =>
    run(() =>
      api<ApiState>(path, {
        method: 'PUT',
        json: { baseUrl: base(), key: key() ? key() : undefined, models: models().split(/[\n,]/) },
      }),
    );
  return (
    <div class="api-ep">
      <div class="sv-row">
        <strong class="grow">{props.ep.name}</strong>
        <span class="muted">{props.ep.hasKey ? t('api.hasKey') : props.ep.keyEnv ? props.ep.keyEnv : t('api.noKey')}</span>
        <button type="button" class="btn sm ghost" aria-label={t('api.remove', { name: props.ep.name })} title={t('api.remove', { name: props.ep.name })}
          disabled={busy()} onClick={() => void run(() => api<ApiState>(path, { method: 'DELETE' }))}>
          <Icon name="trash" size={14} />
        </button>
      </div>
      <label class="field">
        <span class="field-hint">{t('api.url')}</span>
        <input class="input mono" value={base()} onInput={(e) => setBase(e.currentTarget.value)} />
      </label>
      <label class="field">
        <span class="field-hint">{t('api.key')}</span>
        <input class="input mono" type="password" autocomplete="off" value={key()} placeholder={props.ep.hasKey ? '••••••••' : 'sk-…'} onInput={(e) => setKey(e.currentTarget.value)} />
      </label>
      <label class="field">
        <span class="field-hint">{t('api.models')}</span>
        <textarea class="input mono" rows={3} value={models()} onInput={(e) => setModels(e.currentTarget.value)} />
      </label>
      <div class="sv-row">
        <button type="button" class="btn primary sm" disabled={busy()} onClick={() => void saveIt()}>{t('api.save')}</button>
        <button type="button" class="btn sm" disabled={busy()} onClick={() => void run(async () => { await saveIt(); return api<ApiState>(path + '/models', { method: 'POST' }); })}>
          {t('api.fetch')}
        </button>
        <Show when={busy()}><span class="spinner" aria-hidden="true" /></Show>
      </div>
      <Show when={err()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={16} />
          <span class="banner-text">{err()}</span>
        </div>
      </Show>
    </div>
  );
}

/** Settings, Agents, API: the OpenAI-compatible APIs (DeepSeek, OpenAI…) GodCLI's agent can run on. */
export function ApiPanel() {
  const [state, { mutate }] = createResource(() => api<ApiState>('/llmapi'));
  const [preset, setPreset] = createSignal('deepseek');
  const [err, setErr] = createSignal('');
  const add = async () => {
    setErr('');
    const p = state()?.presets.find((x) => x.id === preset());
    if (!p) return;
    let id = p.id;
    for (let n = 2; state()?.endpoints.some((e) => e.id === id); n++) id = p.id + '-' + n;
    try {
      mutate(await api<ApiState>('/llmapi/endpoints/' + id, { method: 'PUT', json: { name: p.name, baseUrl: p.baseUrl } }));
    } catch (e) {
      setErr(errorText(e));
    }
  };
  return (
    <section class="sv-panel">
      <header class="sv-head">
        <strong>{t('api.title')}</strong>
      </header>
      <p class="field-hint">{t('api.sub')}</p>
      <For each={state()?.endpoints ?? []}>{(ep) => <ApiEndpointForm ep={ep} onState={mutate} />}</For>
      <div class="sv-row">
        <label class="field grow">
          <span class="visually-hidden">{t('api.preset')}</span>
          <select class="input" value={preset()} onChange={(e) => setPreset(e.currentTarget.value)}>
            <For each={state()?.presets ?? []}>{(p) => <option value={p.id}>{p.name}</option>}</For>
          </select>
        </label>
        <button type="button" class="btn sm" onClick={() => void add()}>
          {t('api.add')}
        </button>
      </div>
      <p class="field-hint">{t('api.keyHint')}</p>
      <Show when={err()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={16} />
          <span class="banner-text">{err()}</span>
        </div>
      </Show>
    </section>
  );
}
