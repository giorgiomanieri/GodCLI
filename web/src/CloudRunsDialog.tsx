import { createResource, createSignal, For, onCleanup, Show } from 'solid-js';
import { Portal } from 'solid-js/web';

import { ApiError } from '@/api';
import { closeCloudRuns, cloudAction, cloudRunsShown, loadCloudInfo, loadCloudProjects, loadCloudRun, type CloudProject, type CloudRun } from '@/cloudRuns';
import { openTerminalDialog } from '@/dialogs';
import { useEvent } from '@/events';
import { ago, errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { openExternal } from '@/remote';
import { ScreenQuestion } from '@/ScreenQuestion';
import { showNotice } from '@/sessionActions';
import { Modal } from '@/ui';

/** Mounted once: the cloud runs of the project chosen with openCloudRuns. */
export function CloudRunsHost() {
  void loadCloudProjects();
  useEvent('cloud_runs', () => void loadCloudProjects());
  return (
    <Show when={cloudRunsShown()} keyed>
      {(p) => (
        <Portal>
          <CloudRunsDialog path={p.path} name={p.name} />
        </Portal>
      )}
    </Show>
  );
}

const failure = (e: unknown) => (e instanceof ApiError && e.status === 404 ? t('cr.localOnly') : errorText(e));

const stateText = (r: CloudRun) => (r.state === 'done' ? (r.exitCode === 0 ? t('cr.passed') : t('cr.exit', { code: r.exitCode })) : t(('cr.' + r.state) as Key));
const stateClass = (r: CloudRun) => (r.state === 'done' ? (r.exitCode === 0 ? 'ok' : 'bad') : r.state === 'failed' ? 'bad' : r.state === 'cancelled' ? '' : 'live');

function CloudRunsDialog(props: { path: string; name: string }) {
  const [info, { refetch }] = createResource(() => props.path, loadCloudInfo);
  const data = () => (info.error ? undefined : info.latest);
  const [editing, setEditing] = createSignal(false);
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [command, setCommand] = createSignal('');
  useEvent('cloud_runs', () => void refetch());
  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try {
      await fn();
      void refetch();
      void loadCloudProjects();
      return true;
    } catch (e) {
      setError(failure(e));
      return false;
    } finally {
      setBusy(false);
    }
  };
  const start = () => void act(() => cloudAction('start', { project: props.path, command: command() })).then((ok) => ok && setCommand(''));
  return (
    <Modal label={t('cr.title', { name: props.name })} class="dialog cr-dialog" onClose={closeCloudRuns}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="cloud" size={18} />
        </span>
        <div class="grow">
          <h2>{t('cr.title', { name: props.name })}</h2>
          <p class="muted">{t('cr.sub')}</p>
        </div>
      </header>
      <Show when={error() || info.error}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error() || failure(info.error)}</span>
        </div>
      </Show>
      <Show when={data()}>
        {(d) => (
          <Show
            when={d().configured && !editing()}
            fallback={
              <Setup
                path={props.path}
                name={props.name}
                value={d().config ?? d().proposal}
                proposed={!d().configured && !!d().proposal}
                configured={d().configured}
                busy={busy()}
                act={act}
                onDone={() => setEditing(false)}
              />
            }
          >
            <Show when={d().terminalId}>
              {(id) => (
                <Show
                  when={d().question}
                  keyed
                  fallback={
                    <div class="banner" role="status">
                      <span class="banner-text">{t('cr.opening')}</span>
                    </div>
                  }
                >
                  {(q) => (
                    <div class="cr-ask">
                      <p class="cr-info">{t('cr.askHint')}</p>
                      <ScreenQuestion
                        id={q.id}
                        agent="Claude"
                        prompt={q.prompt}
                        onDone={() => void refetch()}
                        onError={setError}
                        onOpenTerminal={() => (closeCloudRuns(), openTerminalDialog(id(), t('cr.terminal')))}
                      />
                    </div>
                  )}
                </Show>
              )}
            </Show>
            <Show when={!d().terminalId && d().trouble}>
              <p class="cr-error">{d().trouble}</p>
            </Show>
            <form
              class="cr-start"
              onSubmit={(e) => {
                e.preventDefault();
                start();
              }}
            >
              <input value={command()} onInput={(e) => setCommand(e.currentTarget.value)} placeholder={t('cr.command')} aria-label={t('cr.command')} spellcheck={false} autocomplete="off" />
              <button type="submit" class="btn primary" disabled={busy() || !command().trim()}>
                {t('cr.run')}
              </button>
            </form>
            <ul class="cr-list">
              <For each={d().runs.map((r) => r.id)} fallback={<li class="cr-empty">{t('cr.empty')}</li>}>
                {(id) => <RunRow run={d().runs.find((r) => r.id === id)} onCancel={() => void act(() => cloudAction('cancel', { id }))} />}
              </For>
            </ul>
            <footer class="dialog-foot">
              <Show when={d().config?.sessionId}>
                {(id) => (
                  <>
                    <button type="button" class="btn ghost" onClick={() => openExternal('https://claude.ai/code/' + id())}>
                      {t('cr.web')}
                    </button>
                    <button type="button" class="btn ghost" disabled={busy()} onClick={() => void act(() => cloudAction('renew', { project: props.path })).then((ok) => ok && showNotice(t('cr.renewed')))}>
                      {t('cr.renew')}
                    </button>
                  </>
                )}
              </Show>
              <button type="button" class="btn" onClick={() => setEditing(true)}>
                {t('cr.settings')}
              </button>
              <button type="button" class="btn" onClick={closeCloudRuns}>
                {t('common.close')}
              </button>
            </footer>
          </Show>
        )}
      </Show>
    </Modal>
  );
}

function RunRow(props: { run?: CloudRun; onCancel: () => void }) {
  const [open, setOpen] = createSignal(false);
  // The output is read when asked for, and again when the run ends.
  const [full] = createResource(
    () => open() && props.run && props.run.id + '|' + props.run.state,
    (k) => loadCloudRun(k.split('|')[0]!),
  );
  const [now, setNow] = createSignal(Date.now());
  const timer = setInterval(() => setNow(Date.now()), 1000);
  onCleanup(() => clearInterval(timer));
  const span = (r: CloudRun) => {
    const s = r.state === 'running' && r.started ? Math.max(0, Math.round((now() - r.started) / 1000)) : r.state === 'done' ? r.seconds : -1;
    return s < 0 ? '' : s < 60 ? s + ' s' : Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');
  };
  return (
    <Show when={props.run}>
      {(r) => (
        <li class="cr-run">
          <div class="cr-line">
            <button type="button" class="cr-main" aria-expanded={open()} onClick={() => setOpen(!open())}>
              <span class={'cr-dot ' + stateClass(r())} aria-hidden="true" />
              <code class="cr-cmd">{r().command}</code>
              <span class="cr-meta">{[stateText(r()), span(r())].filter(Boolean).join(' · ')}</span>
              <Icon name="chevron" size={14} class="chev" />
            </button>
            <Show when={['queued', 'sending', 'running'].includes(r().state)}>
              <button type="button" class="icon-btn sm" aria-label={t('cr.cancel')} title={t('cr.cancel')} onClick={() => props.onCancel()}>
                <Icon name="close" size={14} />
              </button>
            </Show>
          </div>
          <Show when={open()}>
            <div class="cr-body">
              <p class="cr-info">
                {[ago(new Date(r().created).toISOString()), r().commit.slice(0, 8), ...(r().changed ?? []), r().session ? t('cr.bySession') : ''].filter(Boolean).join(' · ')}
              </p>
              <Show when={r().error}>
                <p class="cr-error">{r().error}</p>
              </Show>
              <Show when={!full.error && full.latest?.output}>{(o) => <pre class="cr-out">{o()}</pre>}</Show>
            </div>
          </Show>
        </li>
      )}
    </Show>
  );
}

function Setup(props: {
  path: string;
  name: string;
  value?: Partial<CloudProject>;
  proposed: boolean;
  configured: boolean;
  busy: boolean;
  act: (fn: () => Promise<unknown>) => Promise<boolean>;
  onDone: () => void;
}) {
  const v = props.value;
  const [repo, setRepo] = createSignal(v?.repo ?? '');
  const [files, setFiles] = createSignal((v?.files ?? []).join('\n'));
  const [setup, setSetup] = createSignal(v?.setup ?? '');
  const [model, setModel] = createSignal(v?.model ?? 'sonnet');
  const [sure, setSure] = createSignal(false);
  const save = () =>
    void props
      .act(() => cloudAction('config', { path: props.path, repo: repo().trim(), files: files().split('\n').map((f) => f.trim()).filter(Boolean), setup: setup(), model: model() }))
      .then((ok) => ok && props.onDone());
  const create = () =>
    void props.act(async () => {
      const name = props.name.normalize('NFD').replace(/[^A-Za-z0-9._-]+/g, '-').replace(/^[-.]+|[-.]+$/g, '').toLowerCase() || 'project';
      const r = await cloudAction<string>('repo', { name: name + '-cloud' });
      setRepo(r.result ?? '');
    });
  return (
    <div class="cloud-section">
      <Show when={props.proposed}>
        <div class="banner" role="status">
          <span class="banner-text">{t('cr.proposal')}</span>
        </div>
      </Show>
      <label class="field">
        <span>{t('cr.repo')}</span>
        <div class="cr-start">
          <input value={repo()} onInput={(e) => setRepo(e.currentTarget.value)} placeholder="https://github.com/…" spellcheck={false} autocomplete="off" />
          <Show when={!repo()}>
            <button type="button" class="btn" disabled={props.busy} onClick={create}>
              {t('cr.createRepo')}
            </button>
          </Show>
        </div>
      </label>
      <label class="field">
        <span>{t('cr.files')}</span>
        <textarea class="cr-mono" rows={7} value={files()} onInput={(e) => setFiles(e.currentTarget.value)} placeholder={'src/**\ntests/**'} spellcheck={false} />
        <small class="field-hint">{t('cr.filesHint')}</small>
      </label>
      <label class="field">
        <span>{t('cr.setup')}</span>
        <textarea class="cr-mono" rows={2} value={setup()} onInput={(e) => setSetup(e.currentTarget.value)} spellcheck={false} />
        <small class="field-hint">{t('cr.setupHint')}</small>
      </label>
      <label class="field">
        <span>{t('cr.model')}</span>
        <select value={model()} onChange={(e) => setModel(e.currentTarget.value)}>
          <For each={['haiku', 'sonnet', 'opus', ...(['', 'haiku', 'sonnet', 'opus'].includes(model()) ? [] : [model()])]}>{(m) => <option value={m}>{m[0]!.toUpperCase() + m.slice(1)}</option>}</For>
          <option value="">{t('cr.modelDefault')}</option>
        </select>
      </label>
      <Show when={sure()}>
        <p class="cr-error">{t('cr.offText')}</p>
      </Show>
      <footer class="dialog-foot">
        <Show when={props.configured}>
          <button
            type="button"
            class="btn danger"
            disabled={props.busy}
            onClick={() => (sure() ? void props.act(() => cloudAction('remove', { project: props.path })).then((ok) => ok && closeCloudRuns()) : setSure(true))}
          >
            {t('cr.off')}
          </button>
          <button type="button" class="btn" onClick={() => props.onDone()}>
            {t('cr.back')}
          </button>
        </Show>
        <Show when={!props.configured}>
          <button type="button" class="btn" onClick={closeCloudRuns}>
            {t('common.close')}
          </button>
        </Show>
        <button type="button" class="btn primary" disabled={props.busy || !repo().trim() || !files().trim()} onClick={save}>
          {t(props.configured ? 'cr.save' : 'cr.on')}
        </button>
      </footer>
    </div>
  );
}
