import { createEffect, createSignal, For, lazy, Match, on, onMount, Show, Switch, type Accessor } from 'solid-js';

import { effortLabel } from '@/agents';
import { api } from '@/api';
import {
  agentCfg,
  APPROVAL_POLICIES,
  DEFAULT_MODES,
  lines,
  parsePairs,
  SANDBOX_MODES,
  type Account,
  type ClaudeRules,
  type McpInput,
  type McpServer,
  type McpTransport,
  type Skill,
} from '@/agentcfg';
import { loadProjects, projects } from '@/catalog';
import { installGitForCodeMode } from '@/CodeModeSwitch';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon, type IconName } from '@/icons';
import { providerLabel, type AgentInfo, type Provider } from '@/types';

const TerminalView = lazy(() => import('@/TerminalView').then((m) => ({ default: m.TerminalView })));

type Tab = 'accounts' | 'permissions' | 'mcp' | 'skills' | 'codeMode' | 'mods' | 'hooks' | 'models';

const TABS: { id: Tab; key: Key; icon: IconName; claudeOnly?: boolean }[] = [
  { id: 'accounts', key: 'agentcfg.tab.accounts', icon: 'bot' },
  { id: 'permissions', key: 'agentcfg.tab.permissions', icon: 'check' },
  { id: 'mcp', key: 'agentcfg.tab.mcp', icon: 'link' },
  { id: 'skills', key: 'agentcfg.tab.skills', icon: 'sparkle' },
  { id: 'codeMode', key: 'agentcfg.tab.codeMode', icon: 'tool', claudeOnly: true },
  { id: 'mods', key: 'agentcfg.tab.mods', icon: 'panel', claudeOnly: true },
  { id: 'hooks', key: 'agentcfg.tab.hooks', icon: 'command', claudeOnly: true },
  { id: 'models', key: 'agentcfg.tab.models', icon: 'list' },
];

/** A value loaded from the server, with its error and a way to load it again. */
function loader<T>(fn: () => Promise<T>) {
  const [data, setData] = createSignal<T>();
  const [error, setError] = createSignal('');
  const [loading, setLoading] = createSignal(false);
  let seq = 0;
  const reload = async () => {
    const n = ++seq;
    setLoading(true);
    setError('');
    try {
      const v = await fn();
      if (n === seq) setData(() => v);
    } catch (e) {
      if (n === seq) setError(errorText(e));
    } finally {
      if (n === seq) setLoading(false);
    }
  };
  return { data, setData, error, setError, loading, reload };
}

function ErrorBanner(props: { text: string }) {
  return (
    <Show when={props.text}>
      <div class="banner error" role="alert">
        <Icon name="alert" size={18} />
        <span class="banner-text">{props.text}</span>
      </div>
    </Show>
  );
}

function Note(props: { text: string }) {
  return (
    <Show when={props.text}>
      <div class="banner success" role="status">
        <Icon name="check" size={18} />
        <span class="banner-text">{props.text}</span>
      </div>
    </Show>
  );
}

function Loading(props: { when: boolean; text?: string }) {
  return (
    <Show when={props.when}>
      <p class="muted">
        <span class="spinner" aria-hidden="true" /> {props.text ?? t('common.loading')}
      </p>
    </Show>
  );
}

/** An on/off switch with an accessible name. */
function Toggle(props: { checked: boolean; label: string; disabled?: boolean; onChange: (v: boolean) => void }) {
  return (
    <button type="button" role="switch" class="switch" aria-checked={props.checked} aria-label={props.label} disabled={props.disabled} onClick={() => props.onChange(!props.checked)}>
      <span class="switch-knob" />
    </button>
  );
}

/** A remove button that asks once, in place. */
function ConfirmButton(props: { label: string; question: string; disabled?: boolean; onConfirm: () => void }) {
  const [asking, setAsking] = createSignal(false);
  return (
    <Show
      when={asking()}
      fallback={
        <button type="button" class="btn sm ghost danger" disabled={props.disabled} onClick={() => setAsking(true)}>
          <Icon name="trash" size={14} />
          {props.label}
        </button>
      }
    >
      <span class="acfg-confirm" role="group">
        <span class="acfg-confirm-q">{props.question}</span>
        <button type="button" class="btn sm" onClick={() => setAsking(false)}>
          {t('common.cancel')}
        </button>
        <button
          type="button"
          class="btn sm danger"
          ref={(el) => queueMicrotask(() => el.focus())}
          onClick={() => {
            setAsking(false);
            props.onConfirm();
          }}
        >
          {props.label}
        </button>
      </span>
    </Show>
  );
}

/** A terminal shown under a section, e.g. a CLI asking how to sign in. */
function InlineTerminal(props: { id: string; title: string; hint: string; onClosed: () => void; onHide: () => void }) {
  const [done, setDone] = createSignal('');
  return (
    <section class="update-term" aria-label={props.title}>
      <header class="update-head">
        <Show when={!done()} fallback={<Icon name="check" size={15} />}>
          <span class="spinner" aria-hidden="true" />
        </Show>
        <span class="grow">
          <strong>{props.title}</strong>
          <span class="field-hint"> · {done() || props.hint}</span>
        </span>
        <button type="button" class="btn ghost sm" onClick={() => props.onHide()}>
          {t('common.hide')}
        </button>
      </header>
      <div class="update-screen">
        <TerminalView
          id={props.id}
          visible
          onClosed={(r) => {
            setDone(r || t('agentcfg.acc.loginDone'));
            props.onClosed();
          }}
        />
      </div>
    </section>
  );
}

// Accounts.

function accountLabel(a: Account) {
  return a.default ? t('agentcfg.acc.default') : a.name;
}

function accountLine(a: Account): string {
  if (!a.signedIn) return t('agentcfg.acc.signedOut');
  const parts = [a.email, a.plan ? t('agentcfg.acc.plan', { plan: a.plan }) : '', a.organization, a.method === 'apiKey' ? t('agentcfg.acc.apiKey') : ''];
  return parts.filter(Boolean).join(' · ') || t('agentcfg.acc.signedIn');
}

function AccountsTab(props: { provider: Provider }) {
  const p = props.provider;
  const l = loader(() => agentCfg.accounts(p));
  const [term, setTerm] = createSignal<{ id: string; title: string }>();
  const reloadedFor = new Set<string>();
  const [name, setName] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  onMount(() => void l.reload());
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    l.setError('');
    try {
      await f();
    } catch (e) {
      l.setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const openLogin = (id: string, account: string) => setTerm({ id, title: t('agentcfg.acc.loginTerm', { agent: providerLabel[p], account }) });
  const add = (e: Event) => {
    e.preventDefault();
    const n = name().trim();
    if (!n) return;
    void act(async () => {
      const res = await agentCfg.addAccount(p, n);
      setName('');
      if (res.terminalId) openLogin(res.terminalId, n);
      await l.reload();
    });
  };
  return (
    <div class="acfg-pane">
      <p class="field-hint">{t('agentcfg.acc.intro')}</p>
      <ErrorBanner text={l.error()} />
      <Loading when={!l.data() && l.loading()} />
      <ul class="acfg-list">
        <For each={l.data()?.accounts}>
          {(a) => (
            <li class="acfg-row">
              <span class="acfg-dot" classList={{ on: a.signedIn }} aria-hidden="true" />
              <div class="grow acfg-main">
                <div class="acfg-name">
                  {accountLabel(a)}
                  <Show when={a.active}>
                    <span class="chip">{t('agentcfg.acc.active')}</span>
                  </Show>
                </div>
                <div class="field-hint">{accountLine(a)}</div>
                <code class="acfg-path" title={a.dir}>
                  {a.dir}
                </code>
              </div>
              <div class="acfg-actions">
                <Show when={!a.active}>
                  <button type="button" class="btn sm" disabled={busy()} onClick={() => void act(async () => l.setData(await agentCfg.setActive(p, a.name)))}>
                    {t('agentcfg.acc.useForNew')}
                  </button>
                </Show>
                <button type="button" class="btn sm" disabled={busy()} onClick={() => void act(async () => openLogin((await agentCfg.login(p, a.name)).terminalId, accountLabel(a)))}>
                  <Icon name="terminal" size={14} />
                  {t('agentcfg.acc.login')}
                </button>
                <Show when={!a.default}>
                  <ConfirmButton
                    label={t('agentcfg.remove')}
                    question={t('agentcfg.acc.removeConfirm', { name: a.name })}
                    disabled={busy()}
                    onConfirm={() =>
                      void act(async () => {
                        await agentCfg.removeAccount(p, a.name);
                        await l.reload();
                      })
                    }
                  />
                </Show>
              </div>
            </li>
          )}
        </For>
      </ul>
      <form class="acfg-form acfg-inline" onSubmit={add}>
        <label class="field grow">
          {t('agentcfg.acc.add')}
          <input class="input" value={name()} maxLength={32} placeholder={t('agentcfg.acc.namePlaceholder')} onInput={(e) => setName(e.currentTarget.value.toLowerCase())} />
          <span class="field-hint">{t('agentcfg.acc.nameHint')}</span>
        </label>
        <button type="submit" class="btn primary" disabled={busy() || !name().trim()}>
          <Icon name="plus" size={15} />
          {t('agentcfg.acc.addAndLogin')}
        </button>
      </form>
      <Show when={term()} keyed>
        {(tm) => (
          <InlineTerminal
            id={tm.id}
            title={tm.title}
            hint={t('agentcfg.acc.loginHint')}
            onClosed={() => {
              // Once per login: if reloading draws the terminal again, it is told again that it closed.
              if (reloadedFor.has(tm.id)) return;
              reloadedFor.add(tm.id);
              void l.reload();
            }}
            onHide={() => setTerm(undefined)}
          />
        )}
      </Show>
    </div>
  );
}

// Permissions.

function RulesCard(props: { rules: ClaudeRules; project: string; onSaved: (r: ClaudeRules) => void }) {
  const r = () => props.rules;
  const [allow, setAllow] = createSignal(r().allow.join('\n'));
  const [ask, setAsk] = createSignal(r().ask.join('\n'));
  const [deny, setDeny] = createSignal(r().deny.join('\n'));
  const [mode, setMode] = createSignal(r().defaultMode);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [saved, setSaved] = createSignal('');
  const save = async () => {
    setBusy(true);
    setError('');
    setSaved('');
    try {
      const next = await agentCfg.setClaudeRules({ scope: r().scope, project: props.project || undefined, allow: lines(allow()), ask: lines(ask()), deny: lines(deny()), defaultMode: mode() });
      props.onSaved(next);
      setSaved(t('agentcfg.saved'));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const area = (label: string, value: Accessor<string>, set: (v: string) => void) => (
    <label class="field">
      {label}
      <textarea class="input mono acfg-rules" rows={4} value={value()} onInput={(e) => set(e.currentTarget.value)} spellcheck={false} />
    </label>
  );
  return (
    <section class="acfg-card" aria-label={t(('agentcfg.perm.scope.' + r().scope) as Key)}>
      <header class="acfg-card-head">
        <h4>{t(('agentcfg.perm.scope.' + r().scope) as Key)}</h4>
        <code class="acfg-path grow" title={r().path}>
          {r().path}
        </code>
      </header>
      <div class="acfg-grid3">
        {area(t('agentcfg.perm.allow'), allow, setAllow)}
        {area(t('agentcfg.perm.ask'), ask, setAsk)}
        {area(t('agentcfg.perm.deny'), deny, setDeny)}
      </div>
      <p class="field-hint">{t('agentcfg.perm.rulesHint')}</p>
      <div class="acfg-inline">
        <label class="field">
          {t('agentcfg.perm.defaultMode')}
          <select class="input" value={mode()} onChange={(e) => setMode(e.currentTarget.value)}>
            <For each={DEFAULT_MODES}>{(m) => <option value={m}>{t(('agentcfg.perm.mode.' + (m || 'unset')) as Key)}</option>}</For>
          </select>
        </label>
        <span class="grow" />
        <button type="button" class="btn primary" disabled={busy()} onClick={() => void save()}>
          <Show when={busy()} fallback={<Icon name="check" size={15} />}>
            <span class="spinner" aria-hidden="true" />
          </Show>
          {t('agentcfg.save')}
        </button>
      </div>
      <ErrorBanner text={error()} />
      <Note text={saved()} />
    </section>
  );
}

function CodexPolicyCard(props: { approval: string; sandbox: string; path: string }) {
  const [approval, setApproval] = createSignal(props.approval);
  const [sandbox, setSandbox] = createSignal(props.sandbox);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [saved, setSaved] = createSignal('');
  const save = async () => {
    setBusy(true);
    setError('');
    setSaved('');
    try {
      const p = await agentCfg.setCodexPolicy(approval(), sandbox());
      setApproval(p.approvalPolicy);
      setSandbox(p.sandboxMode);
      setSaved(t('agentcfg.saved'));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section class="acfg-card">
      <header class="acfg-card-head">
        <h4>config.toml</h4>
        <code class="acfg-path grow" title={props.path}>
          {props.path}
        </code>
      </header>
      <div class="set-grid">
        <label class="field">
          {t('agentcfg.perm.approval')}
          <select class="input" value={approval()} onChange={(e) => setApproval(e.currentTarget.value)}>
            <For each={APPROVAL_POLICIES}>{(v) => <option value={v}>{v ? t(('agentcfg.perm.approval.' + v) as Key) : t('agentcfg.perm.unset')}</option>}</For>
          </select>
        </label>
        <label class="field">
          {t('agentcfg.perm.sandbox')}
          <select class="input" value={sandbox()} onChange={(e) => setSandbox(e.currentTarget.value)}>
            <For each={SANDBOX_MODES}>{(v) => <option value={v}>{v ? t(('agentcfg.perm.sandbox.' + v) as Key) : t('agentcfg.perm.unset')}</option>}</For>
          </select>
        </label>
      </div>
      <div class="acfg-inline">
        <span class="grow" />
        <button type="button" class="btn primary" disabled={busy()} onClick={() => void save()}>
          <Icon name="check" size={15} />
          {t('agentcfg.save')}
        </button>
      </div>
      <ErrorBanner text={error()} />
      <Note text={saved()} />
    </section>
  );
}

/** Whether a session goes on by itself when nobody answers what it asks (internal/chat/absent.go). */
function UnattendedCard() {
  const l = loader(() => api<{ enabled: boolean }>('/agents/unattended'));
  onMount(() => void l.reload());
  const [on, setOn] = createSignal<boolean>();
  const [error, setError] = createSignal('');
  const value = () => on() ?? l.data()?.enabled ?? true;
  const set = async (v: boolean) => {
    setError('');
    try {
      setOn((await api<{ enabled: boolean }>('/agents/unattended', { method: 'PUT', json: { enabled: v } })).enabled);
    } catch (e) {
      setError(errorText(e));
    }
  };
  return (
    <section class="acfg-card">
      <div class="acfg-row">
        <div class="grow acfg-main">
          <div class="acfg-name">{t('agentcfg.perm.alone')}</div>
          <p class="field-hint">{t('agentcfg.perm.aloneHint')}</p>
        </div>
        <Toggle checked={value()} label={t('agentcfg.perm.alone')} disabled={!l.data()} onChange={(v) => void set(v)} />
      </div>
      <ErrorBanner text={error() || l.error()} />
    </section>
  );
}

function PermissionsTab(props: { provider: Provider; project: string }) {
  const l = loader(() => agentCfg.permissions(props.provider, props.project || undefined));
  createEffect(on(() => props.project, () => void l.reload()));
  return (
    <div class="acfg-pane">
      <Show when={props.provider === 'claude'}>
        <UnattendedCard />
      </Show>
      <p class="field-hint">{t('agentcfg.backupHint')}</p>
      <ErrorBanner text={l.error()} />
      <Loading when={!l.data() && l.loading()} />
      <Show when={l.data()} keyed>
        {(d) => (
          <Show
            when={props.provider === 'claude'}
            fallback={<Show when={d.codex}>{(c) => <CodexPolicyCard approval={c().approvalPolicy} sandbox={c().sandboxMode} path={c().path} />}</Show>}
          >
            <For each={d.claude}>{(r) => <RulesCard rules={r} project={props.project} onSaved={() => {}} />}</For>
            <Show when={!props.project}>
              <p class="field-hint">{t('agentcfg.perm.projectHint')}</p>
            </Show>
          </Show>
        )}
      </Show>
    </div>
  );
}

// MCP servers.

function McpRow(props: { server: McpServer; busy: boolean; onToggle: (v: boolean) => void; onRemove: () => void }) {
  const s = () => props.server;
  const detail = () => (s().transport === 'stdio' ? [s().command, ...(s().args ?? [])].join(' ') : s().url ?? '');
  const kvs = () => [...(s().env ?? []), ...(s().headers ?? [])];
  return (
    <li class="acfg-row">
      <span class="acfg-dot" classList={{ on: s().enabled }} aria-hidden="true" />
      <div class="grow acfg-main">
        <div class="acfg-name">
          {s().name}
          <span class="chip">{t(('agentcfg.mcp.scope.' + s().scope) as Key)}</span>
          <span class="acfg-tag">{s().transport}</span>
        </div>
        <code class="acfg-path" title={detail()}>
          {detail()}
        </code>
        <Show when={kvs().length || s().bearerTokenEnv}>
          <div class="acfg-kvs">
            <For each={kvs()}>
              {(kv) => (
                <span class="acfg-kv mono">
                  {kv.key}
                  <Show when={kv.value}>={kv.value}</Show>
                </span>
              )}
            </For>
            <Show when={s().bearerTokenEnv}>
              <span class="acfg-kv mono">{t('agentcfg.mcp.bearer', { name: s().bearerTokenEnv ?? '' })}</span>
            </Show>
          </div>
        </Show>
      </div>
      <div class="acfg-actions">
        <Show when={s().canToggle}>
          <Toggle checked={s().enabled} label={t('agentcfg.mcp.toggleAria', { name: s().name })} disabled={props.busy} onChange={(v) => props.onToggle(v)} />
        </Show>
        <ConfirmButton label={t('agentcfg.remove')} question={t('agentcfg.mcp.removeConfirm', { name: s().name })} disabled={props.busy} onConfirm={() => props.onRemove()} />
      </div>
    </li>
  );
}

function McpForm(props: { provider: Provider; project: string; onAdded: () => void }) {
  const [scope, setScope] = createSignal<'user' | 'project'>('user');
  const [name, setName] = createSignal('');
  const [transport, setTransport] = createSignal<McpTransport>('stdio');
  const [command, setCommand] = createSignal('');
  const [args, setArgs] = createSignal('');
  const [env, setEnv] = createSignal('');
  const [url, setUrl] = createSignal('');
  const [headers, setHeaders] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const transports = (): McpTransport[] => (props.provider === 'claude' ? ['stdio', 'http', 'sse'] : ['stdio', 'http']);
  const submit = async (e: Event) => {
    e.preventDefault();
    setError('');
    const input: McpInput = { scope: scope(), project: scope() === 'project' ? props.project : undefined, name: name().trim(), transport: transport() };
    if (transport() === 'stdio') {
      const pe = parsePairs(env(), '=');
      if (pe.bad) return setError(t('agentcfg.mcp.badLine', { line: pe.bad }));
      Object.assign(input, { command: command().trim(), args: lines(args()), env: pe.pairs });
    } else {
      const ph = parsePairs(headers(), ':');
      if (ph.bad) return setError(t('agentcfg.mcp.badLine', { line: ph.bad }));
      Object.assign(input, { url: url().trim(), headers: ph.pairs });
    }
    setBusy(true);
    try {
      await agentCfg.addMcp(props.provider, input);
      setName('');
      setCommand('');
      setArgs('');
      setEnv('');
      setUrl('');
      setHeaders('');
      props.onAdded();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form class="acfg-card acfg-form" onSubmit={(e) => void submit(e)}>
      <h4>{t('agentcfg.mcp.add')}</h4>
      <div class="set-grid">
        <label class="field">
          {t('agentcfg.mcp.name')}
          <input class="input" value={name()} maxLength={64} onInput={(e) => setName(e.currentTarget.value)} required />
        </label>
        <label class="field">
          {t('agentcfg.mcp.transport')}
          <select class="input" value={transport()} onChange={(e) => setTransport(e.currentTarget.value as McpTransport)}>
            <For each={transports()}>{(v) => <option value={v}>{v}</option>}</For>
          </select>
        </label>
        <Show when={props.provider === 'claude'}>
          <label class="field">
            {t('agentcfg.where')}
            <select class="input" value={scope()} onChange={(e) => setScope(e.currentTarget.value as 'user' | 'project')}>
              <option value="user">{t('agentcfg.mcp.scope.user')}</option>
              <option value="project" disabled={!props.project}>
                {t('agentcfg.mcp.scope.project')}
              </option>
            </select>
          </label>
        </Show>
      </div>
      <Show
        when={transport() === 'stdio'}
        fallback={
          <>
            <label class="field">
              {t('agentcfg.mcp.url')}
              <input class="input mono" type="url" value={url()} placeholder="https://" onInput={(e) => setUrl(e.currentTarget.value)} required />
            </label>
            <label class="field">
              {t('agentcfg.mcp.headers')}
              <textarea class="input mono" rows={2} value={headers()} onInput={(e) => setHeaders(e.currentTarget.value)} spellcheck={false} />
            </label>
          </>
        }
      >
        <label class="field">
          {t('agentcfg.mcp.command')}
          <input class="input mono" value={command()} placeholder="npx" onInput={(e) => setCommand(e.currentTarget.value)} required />
        </label>
        <div class="set-grid">
          <label class="field">
            {t('agentcfg.mcp.args')}
            <textarea class="input mono" rows={3} value={args()} onInput={(e) => setArgs(e.currentTarget.value)} spellcheck={false} />
          </label>
          <label class="field">
            {t('agentcfg.mcp.env')}
            <textarea class="input mono" rows={3} value={env()} onInput={(e) => setEnv(e.currentTarget.value)} spellcheck={false} />
          </label>
        </div>
      </Show>
      <p class="field-hint">{t('agentcfg.mcp.secretsHint')}</p>
      <ErrorBanner text={error()} />
      <div class="acfg-inline">
        <span class="grow" />
        <button type="submit" class="btn primary" disabled={busy() || !name().trim()}>
          <Icon name="plus" size={15} />
          {t('agentcfg.mcp.add')}
        </button>
      </div>
    </form>
  );
}

function McpTab(props: { provider: Provider; project: string }) {
  const l = loader(() => agentCfg.mcp(props.provider, props.project || undefined));
  const [busy, setBusy] = createSignal(false);
  const [adding, setAdding] = createSignal(false);
  createEffect(on(() => props.project, () => void l.reload()));
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    l.setError('');
    try {
      await f();
      await l.reload();
    } catch (e) {
      l.setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="acfg-pane">
      <p class="field-hint">{t('agentcfg.backupHint')}</p>
      <ErrorBanner text={l.error()} />
      <Loading when={!l.data() && l.loading()} />
      <Show when={l.data()}>
        {(d) => (
          <Show when={d().servers.length} fallback={<p class="muted">{t('agentcfg.mcp.empty')}</p>}>
            <ul class="acfg-list">
              <For each={d().servers}>
                {(s) => (
                  <McpRow
                    server={s}
                    busy={busy()}
                    onToggle={(v) => void act(() => agentCfg.toggleMcp(props.provider, s.name, v))}
                    onRemove={() => void act(() => agentCfg.removeMcp(props.provider, s.scope, s.name, props.project || undefined))}
                  />
                )}
              </For>
            </ul>
          </Show>
        )}
      </Show>
      <Show
        when={adding()}
        fallback={
          <div>
            <button type="button" class="btn" onClick={() => setAdding(true)}>
              <Icon name="plus" size={15} />
              {t('agentcfg.mcp.add')}
            </button>
          </div>
        }
      >
        <McpForm
          provider={props.provider}
          project={props.project}
          onAdded={() => {
            setAdding(false);
            void l.reload();
          }}
        />
      </Show>
    </div>
  );
}

// Skills.

const SKILL_ORDER = ['project', 'user', 'plugin', 'system'] as const;

function SkillsTab(props: { provider: Provider; project: string }) {
  const l = loader(() => agentCfg.skills(props.provider, props.project || undefined));
  const [open, setOpen] = createSignal<{ key: string; content: string }>();
  const [busy, setBusy] = createSignal(false);
  const [note, setNote] = createSignal('');
  const [scope, setScope] = createSignal<'user' | 'project'>('user');
  const [folder, setFolder] = createSignal('');
  let zipInput!: HTMLInputElement;
  createEffect(on(() => props.project, () => void l.reload()));
  const keyOf = (s: Skill) => s.scope + '|' + (s.plugin ?? '') + '|' + s.name;
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    l.setError('');
    setNote('');
    try {
      await f();
      await l.reload();
    } catch (e) {
      l.setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const view = async (s: Skill) => {
    if (open()?.key === keyOf(s)) return setOpen(undefined);
    try {
      const r = await agentCfg.skill(props.provider, s, props.project || undefined);
      setOpen({ key: keyOf(s), content: r.content });
    } catch (e) {
      l.setError(errorText(e));
    }
  };
  const installed = (s: Skill) => setNote(t('agentcfg.skills.installed', { name: s.name }));
  const target = () => (scope() === 'project' && props.project ? 'project' : 'user');
  const sorted = () => [...(l.data()?.skills ?? [])].sort((a, b) => SKILL_ORDER.indexOf(a.scope) - SKILL_ORDER.indexOf(b.scope) || a.name.localeCompare(b.name));
  return (
    <div class="acfg-pane">
      <ErrorBanner text={l.error()} />
      <Note text={note()} />
      <Loading when={!l.data() && l.loading()} />
      <Show when={l.data()}>
        <Show when={sorted().length} fallback={<p class="muted">{t('agentcfg.skills.empty')}</p>}>
          <ul class="acfg-list">
            <For each={sorted()}>
              {(s) => (
                <li class="acfg-row acfg-skill">
                  <div class="grow acfg-main">
                    <div class="acfg-name">
                      {s.name}
                      <span class="chip">{t(('agentcfg.skills.scope.' + s.scope) as Key)}</span>
                      <Show when={s.plugin}>
                        <span class="acfg-tag">{s.plugin}</span>
                      </Show>
                    </div>
                    <Show when={s.description}>
                      <div class="field-hint">{s.description}</div>
                    </Show>
                  </div>
                  <div class="acfg-actions">
                    <button type="button" class="btn sm" aria-expanded={open()?.key === keyOf(s)} onClick={() => void view(s)}>
                      <Icon name="file" size={14} />
                      {open()?.key === keyOf(s) ? t('common.hide') : t('agentcfg.skills.view')}
                    </button>
                    <Show when={s.deletable}>
                      <ConfirmButton
                        label={t('agentcfg.skills.delete')}
                        question={t(l.data()?.trash === 'recycle' ? 'agentcfg.skills.deleteConfirmTrash' : 'agentcfg.skills.deleteConfirm', { name: s.name })}
                        disabled={busy()}
                        onConfirm={() => void act(() => agentCfg.deleteSkill(props.provider, s, props.project || undefined))}
                      />
                    </Show>
                  </div>
                  <Show when={open()?.key === keyOf(s) && open()}>
                    {(o) => <pre class="acfg-skill-md">{o().content}</pre>}
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </Show>
      <section class="acfg-card acfg-form">
        <h4>{t('agentcfg.skills.install')}</h4>
        <label class="field">
          {t('agentcfg.where')}
          <select class="input" value={target()} onChange={(e) => setScope(e.currentTarget.value as 'user' | 'project')}>
            <option value="user">{t('agentcfg.skills.scope.user')}</option>
            <option value="project" disabled={!props.project}>
              {t('agentcfg.skills.scope.project')}
            </option>
          </select>
        </label>
        <div class="acfg-inline">
          <label class="field grow">
            {t('agentcfg.skills.folder')}
            <input class="input mono" value={folder()} placeholder={t('agentcfg.skills.folderPlaceholder')} onInput={(e) => setFolder(e.currentTarget.value)} />
          </label>
          <button
            type="button"
            class="btn"
            disabled={busy() || !folder().trim()}
            onClick={() =>
              void act(async () => {
                installed(await agentCfg.installFolder(props.provider, target(), folder().trim(), props.project || undefined));
                setFolder('');
              })
            }
          >
            <Icon name="folder" size={15} />
            {t('agentcfg.skills.installFolder')}
          </button>
        </div>
        <p class="field-hint">{t('agentcfg.skills.installHint')}</p>
        <div class="acfg-inline">
          <input
            ref={zipInput}
            type="file"
            accept=".zip,application/zip"
            class="visually-hidden"
            tabIndex={-1}
            aria-hidden="true"
            onChange={(e) => {
              const f = e.currentTarget.files?.[0];
              e.currentTarget.value = '';
              if (f) void act(async () => installed(await agentCfg.installZip(props.provider, target(), f, props.project || undefined)));
            }}
          />
          <button type="button" class="btn" disabled={busy()} onClick={() => zipInput.click()}>
            <Icon name="download" size={15} />
            {t('agentcfg.skills.installZip')}
          </button>
        </div>
      </section>
    </div>
  );
}

// Code Mode, mods and hooks (Claude).

function CodeModeTab() {
  const l = loader(() => agentCfg.codeMode());
  const [busy, setBusy] = createSignal(false);
  onMount(() => void l.reload());
  const set = async (v: boolean) => {
    setBusy(true);
    try {
      l.setData((await agentCfg.setCodeMode(v)).codeMode);
    } catch (e) {
      l.setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="acfg-pane">
      <ErrorBanner text={l.error()} />
      <Loading when={!l.data() && l.loading()} />
      <Show when={l.data()}>
        {(cm) => (
          <>
            <Show when={cm().needsGit}>
              <div class="banner attention" role="alert">
                <Icon name="alert" size={18} />
                <span class="banner-text">{t('agentcfg.cm.needsGit')}</span>
                <button type="button" class="btn primary" onClick={() => void installGitForCodeMode().catch((e) => l.setError(errorText(e)))}>
                  {t('agentcfg.cm.installGit')}
                </button>
              </div>
            </Show>
            <div class="set-row">
              <div class="grow">
                <div class="set-label">{t('agentcfg.cm.general')}</div>
                <p class="field-hint">{t('agentcfg.cm.generalHint')}</p>
              </div>
              <Toggle checked={cm().general} label={t('agentcfg.cm.general')} disabled={busy()} onChange={(v) => void set(v)} />
            </div>
            <Show when={!cm().generalSet}>
              <p class="field-hint">{t('agentcfg.cm.followsClaude', { state: cm().general ? t('agentcfg.cm.on') : t('agentcfg.cm.off') })}</p>
            </Show>
            <p class="field-hint">{t('agentcfg.cm.sessionHint')}</p>
          </>
        )}
      </Show>
    </div>
  );
}

/** The plugins of the active Claude account. Also shown in Settings → Plugins. */
export function ModsTab(props: { onError?: (e: unknown) => void }) {
  const l = loader(() =>
    agentCfg.mods().catch((e) => {
      props.onError?.(e);
      throw e;
    }),
  );
  const [busy, setBusy] = createSignal('');
  const [note, setNote] = createSignal('');
  onMount(() => void l.reload());
  const set = async (id: string, v: boolean) => {
    setBusy(id);
    setNote('');
    l.setError('');
    try {
      const r = await agentCfg.setMod(id, v);
      l.setData({ mods: r.mods });
      setNote(r.waiting ? t('agentcfg.mods.waiting', { count: r.waiting }) : t('agentcfg.mods.restartHint'));
    } catch (e) {
      l.setError(errorText(e));
    } finally {
      setBusy('');
    }
  };
  return (
    <div class="acfg-pane">
      <p class="field-hint">{t('agentcfg.mods.restartHint')}</p>
      <ErrorBanner text={l.error()} />
      <Note text={note()} />
      <Loading when={!l.data() && l.loading()} text={t('agentcfg.mods.loading')} />
      <Show when={l.data()}>
        {(d) => (
          <Show when={d().mods.length} fallback={<p class="muted">{t('agentcfg.mods.empty')}</p>}>
            <ul class="acfg-list">
              <For each={d().mods}>
                {(m) => (
                  <li class="acfg-row">
                    <div class="grow acfg-main">
                      <div class="acfg-name">
                        {m.name}
                        <Show when={m.version}>
                          <span class="acfg-tag">{m.version}</span>
                        </Show>
                        <Show when={m.interface}>
                          <span class="acfg-tag">{t('agentcfg.mods.interface')}</span>
                        </Show>
                      </div>
                      <Show when={m.description}>
                        <div class="field-hint">{m.description}</div>
                      </Show>
                      <code class="acfg-path">
                        {m.id}
                        {m.scope ? ' · ' + t('agentcfg.mods.scope', { scope: m.scope }) : ''}
                      </code>
                    </div>
                    <Show when={busy() === m.id}>
                      <span class="spinner" aria-hidden="true" />
                    </Show>
                    <Toggle checked={m.enabled} label={m.name} disabled={!!busy()} onChange={(v) => void set(m.id, v)} />
                  </li>
                )}
              </For>
            </ul>
          </Show>
        )}
      </Show>
    </div>
  );
}

function HooksTab() {
  const l = loader(() => agentCfg.hooks());
  onMount(() => void l.reload());
  return (
    <div class="acfg-pane">
      <p class="field-hint">{t('agentcfg.hooks.intro')}</p>
      <ErrorBanner text={l.error()} />
      <Show when={l.data()}>
        {(h) => (
          <>
            <div class="set-row">
              <Icon name={h().present && h().valid ? 'check' : 'alert'} size={16} />
              <span class="grow">
                {t('agentcfg.hooks.file')} <code class="mono">{h().file}</code>
              </span>
            </div>
            <Show when={!h().present || !h().valid}>
              <div class="banner attention" role="note">
                <Icon name="alert" size={18} />
                <span class="banner-text">{t('agentcfg.hooks.missing')}</span>
              </div>
            </Show>
            <Show when={h().program}>
              <div class="set-row">
                <Icon name={h().programFound ? 'check' : 'alert'} size={16} />
                <span class="grow">
                  {t('agentcfg.hooks.program')} <code class="mono">{h().program}</code>
                </span>
              </div>
              <Show when={!h().programFound}>
                <div class="banner attention" role="note">
                  <Icon name="alert" size={18} />
                  <span class="banner-text">{t('agentcfg.hooks.programMissing')}</span>
                </div>
              </Show>
            </Show>
            <Show when={h().events.length}>
              <h4 class="acfg-sub">{t('agentcfg.hooks.events')}</h4>
              <ul class="acfg-events">
                <For each={h().events}>
                  {(e) => (
                    <li>
                      <span class="mono">{e.name}</span>
                      <span class="muted">
                        {t('agentcfg.hooks.timeout', { seconds: e.timeout })}
                        {e.async ? ' · ' + t('agentcfg.hooks.async') : ''}
                      </span>
                    </li>
                  )}
                </For>
              </ul>
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}

function ModelsTab(props: { agent: AgentInfo }) {
  const a = () => props.agent;
  return (
    <Show when={a().models.length} fallback={<p class="muted">{t('agentcfg.models.none')}</p>}>
      <ul class="model-list">
        <For each={a().models}>
          {(m) => (
            <li>
              <span class="model-name">{m.label || m.id}</span>
              <span class="mono muted">{m.id}</span>
              <Show when={m.id === a().defaultModel}>
                <span class="chip">{t('common.default')}</span>
              </Show>
              <span class="model-efforts">{m.efforts.map((e) => (e === m.defaultEffort ? effortLabel(e) + '*' : effortLabel(e))).join(' · ')}</span>
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}

/** The configuration of one agent, by section: accounts, permissions, MCP, skills, and for Claude Code Mode, mods and hooks. */
export function AgentConfig(props: { agent: AgentInfo }) {
  const p = () => props.agent.provider;
  const tabs = () => TABS.filter((x) => !x.claudeOnly || p() === 'claude');
  const [tab, setTab] = createSignal<Tab>('accounts');
  const [project, setProject] = createSignal('');
  onMount(() => void loadProjects());
  const withProject = () => tab() === 'permissions' || tab() === 'mcp' || tab() === 'skills';
  const id = (x: Tab) => 'acfg-' + p() + '-' + x;
  let list!: HTMLDivElement;
  const onKeyDown = (e: KeyboardEvent) => {
    const ids = tabs().map((x) => x.id);
    const i = ids.indexOf(tab());
    let next: number | undefined;
    if (e.key === 'ArrowRight') next = (i + 1) % ids.length;
    else if (e.key === 'ArrowLeft') next = (i - 1 + ids.length) % ids.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = ids.length - 1;
    if (next === undefined) return;
    e.preventDefault();
    setTab(ids[next]);
    list.querySelector<HTMLElement>('#' + id(ids[next]))?.focus();
  };
  return (
    <div class="acfg">
      <div class="acfg-tabs" role="tablist" aria-label={t('agentcfg.sectionsAria', { agent: providerLabel[p()] })} ref={list} onKeyDown={onKeyDown}>
        <For each={tabs()}>
          {(x) => (
            <button
              type="button"
              role="tab"
              id={id(x.id)}
              class="acfg-tab"
              aria-selected={tab() === x.id}
              aria-controls={id(x.id) + '-panel'}
              tabIndex={tab() === x.id ? 0 : -1}
              onClick={() => setTab(x.id)}
            >
              <Icon name={x.icon} size={14} />
              {t(x.key)}
            </button>
          )}
        </For>
      </div>
      <div class="acfg-panel" role="tabpanel" id={id(tab()) + '-panel'} aria-labelledby={id(tab())}>
        <Show when={withProject()}>
          <label class="field acfg-project">
            {t('agentcfg.project')}
            <select class="input" value={project()} onChange={(e) => setProject(e.currentTarget.value)}>
              <option value="">{t('agentcfg.noProject')}</option>
              <For each={projects() ?? []}>{(pr) => <option value={pr.path}>{pr.name + ' — ' + pr.path}</option>}</For>
            </select>
          </label>
        </Show>
        <Switch>
          <Match when={tab() === 'accounts'}>
            <AccountsTab provider={p()} />
          </Match>
          <Match when={tab() === 'permissions'}>
            <PermissionsTab provider={p()} project={project()} />
          </Match>
          <Match when={tab() === 'mcp'}>
            <McpTab provider={p()} project={project()} />
          </Match>
          <Match when={tab() === 'skills'}>
            <SkillsTab provider={p()} project={project()} />
          </Match>
          <Match when={tab() === 'codeMode'}>
            <CodeModeTab />
          </Match>
          <Match when={tab() === 'mods'}>
            <ModsTab />
          </Match>
          <Match when={tab() === 'hooks'}>
            <HooksTab />
          </Match>
          <Match when={tab() === 'models'}>
            <ModelsTab agent={props.agent} />
          </Match>
        </Switch>
      </div>
    </div>
  );
}
