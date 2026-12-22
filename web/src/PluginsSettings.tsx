import { createSignal, For, lazy, onMount, Show } from 'solid-js';

import { ApiError } from '@/api';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import {
  installPlugin,
  listPlugins,
  runPluginBuild,
  setPluginEnabled,
  uninstallPlugin,
  updatePlugin,
  type BuildResult,
  type Plugin,
  type PluginStatus,
} from '@/plugins';

const ClaudePluginList = lazy(() => import('@/AgentConfig').then((m) => ({ default: m.ModsTab })));

const STATUS: Record<PluginStatus, Key> = {
  disabled: 'more.plugins.status.disabled',
  build_needed: 'more.plugins.status.build_needed',
  ready: 'more.plugins.status.ready',
  broken: 'more.plugins.status.broken',
  starting: 'more.plugins.status.starting',
  running: 'more.plugins.status.running',
  failed: 'more.plugins.status.failed',
  stopped: 'more.plugins.status.stopped',
};

/** A 404 from a management route: the tunnel hides it from phones. */
const hiddenFromPhone = (e: unknown) => e instanceof ApiError && e.status === 404 && !e.code;

/** The exact command, one argument per chip, so nothing is hidden by quoting. */
function Argv(props: { argv: string[] }) {
  return (
    <ol class="plg-argv" aria-label={t('more.plugins.buildCommand')}>
      <For each={props.argv}>{(a) => <li class="mono">{a === '' ? '""' : a}</li>}</For>
    </ol>
  );
}

function PluginRow(props: { plugin: Plugin; local: boolean; onChange: (p?: Plugin) => void; onError: (text: string) => void }) {
  const [busy, setBusy] = createSignal('');
  const [asking, setAsking] = createSignal(false);
  const [build, setBuild] = createSignal<BuildResult>();
  const p = () => props.plugin;
  const run = async (what: string, action: () => Promise<Plugin | null | BuildResult>) => {
    setBusy(what);
    props.onError('');
    try {
      const out = await action();
      if (out && 'output' in out) {
        setBuild(out);
        props.onChange(out.plugin);
      } else props.onChange(out ?? undefined);
    } catch (e) {
      props.onError(hiddenFromPhone(e) ? t('more.plugins.localOnly') : `${p().displayName}: ${errorText(e)}`);
    } finally {
      setBusy('');
    }
  };
  const switchId = `plg-sw-${p().name}`;
  return (
    <li class="plg-item">
      <div class="plg-head">
        <div class="grow">
          <div class="set-label" id={switchId}>
            {p().displayName} <span class="muted">{t('more.plugins.version', { version: p().version || '?' })}</span>
            <span class={`chip plg-status ${p().status}`}>{t(STATUS[p().status] ?? 'more.plugins.status.broken')}</span>
          </div>
          <Show when={p().description}>
            <p class="field-hint">{p().description}</p>
          </Show>
          <p class="field-hint mono plg-source" title={p().source}>
            {p().source}
          </p>
          <Show when={p().error}>
            <p class="plg-error mono">{p().error}</p>
          </Show>
        </div>
        <button
          type="button"
          role="switch"
          class="switch"
          aria-checked={p().enabled}
          aria-labelledby={switchId}
          disabled={!props.local || !!busy()}
          onClick={() => void run('toggle', () => setPluginEnabled(p().name, !p().enabled))}
        >
          <span class="switch-knob" />
        </button>
      </div>

      <Show when={props.local && p().build && !p().build!.approved}>
        <div class="plg-build banner" role="group" aria-label={t('more.plugins.buildTitle')}>
          <Icon name="alert" size={16} />
          <div class="banner-text">
            <strong>{t('more.plugins.buildTitle')}</strong>
            <p class="field-hint">{t('more.plugins.buildHint')}</p>
            <Argv argv={p().build!.command} />
            <button type="button" class="btn sm primary" disabled={!!busy()} onClick={() => void run('build', () => runPluginBuild(p().name, p().build!.command))}>
              {busy() === 'build' ? t('more.plugins.building') : t('more.plugins.buildRun')}
            </button>
          </div>
        </div>
      </Show>
      <Show when={build()}>
        {(b) => (
          <details class="plg-output" open={!b().ok}>
            <summary role="status">{b().ok ? t('more.plugins.buildOk') : t('more.plugins.buildFailed', { code: b().exitCode })}</summary>
            <pre class="mono">{b().output || '—'}</pre>
          </details>
        )}
      </Show>

      <Show when={props.local}>
        <div class="plg-actions">
          <button type="button" class="btn sm" disabled={!!busy()} onClick={() => void run('update', () => updatePlugin(p().name))}>
            <Icon name="refresh" size={14} /> {busy() === 'update' ? t('more.plugins.updating') : t('more.plugins.update')}
          </button>
          <Show
            when={asking()}
            fallback={
              <button type="button" class="btn sm ghost danger" disabled={!!busy()} onClick={() => setAsking(true)}>
                <Icon name="trash" size={14} /> {t('more.plugins.uninstall')}
              </button>
            }
          >
            <span class="plg-confirm" role="alert">
              {t('more.plugins.uninstallConfirm', { name: p().displayName })}
              <button
                type="button"
                class="btn sm danger"
                disabled={!!busy()}
                onClick={() => {
                  setAsking(false);
                  void run('uninstall', async () => {
                    await uninstallPlugin(p().name);
                    return null;
                  });
                }}
              >
                {t('more.plugins.uninstall')}
              </button>
              <button type="button" class="btn sm" onClick={() => setAsking(false)}>
                {t('common.cancel')}
              </button>
            </span>
          </Show>
        </div>
      </Show>
    </li>
  );
}

/** The plugins of Claude Code itself, a separate thing from GodCLI's own. Hidden on a phone, which cannot read them. */
function ClaudePlugins() {
  const [shown, setShown] = createSignal(true);
  return (
    <Show when={shown()}>
      <section class="set-section plg-settings">
        <h3 class="plg-title">
          <Icon name="bot" size={16} /> {t('agentcfg.mods.title')}
        </h3>
        <p class="field-hint">{t('agentcfg.mods.intro')}</p>
        <ClaudePluginList onError={(e) => hiddenFromPhone(e) && setShown(false)} />
      </section>
    </Show>
  );
}

/** Settings → Plugins: install from a git URL, turn on and off, confirm builds, update, uninstall. */
export function PluginsSettings() {
  const [list, setList] = createSignal<Plugin[]>();
  const [url, setUrl] = createSignal('');
  const [installing, setInstalling] = createSignal(false);
  const [error, setError] = createSignal('');
  const [local, setLocal] = createSignal(true);
  const load = async () => {
    try {
      setList(await listPlugins());
    } catch (e) {
      setError(errorText(e));
    }
  };
  onMount(() => void load());
  const install = async () => {
    const u = url().trim();
    if (!u) return;
    setInstalling(true);
    setError('');
    try {
      await installPlugin(u);
      setUrl('');
      await load();
    } catch (e) {
      if (hiddenFromPhone(e)) setLocal(false);
      else setError(errorText(e));
    } finally {
      setInstalling(false);
    }
  };
  const changed = (p?: Plugin) => {
    if (p) setList((l) => l?.map((x) => (x.name === p.name ? p : x)));
    else void load();
  };
  return (
    <>
      <ClaudePlugins />
      <section class="set-section plg-settings">
        <h3 class="plg-title">
          <Icon name="panel" size={16} /> {t('more.plugins.title')}
        </h3>
        <p class="field-hint">{t('more.plugins.intro')}</p>
        <Show when={error()}>
          <div class="banner error" role="alert">
            <Icon name="alert" size={16} />
            <span class="banner-text">{error()}</span>
          </div>
        </Show>
        <Show when={local()} fallback={<p class="field-hint">{t('more.plugins.localOnly')}</p>}>
          <form
            class="plg-install"
            onSubmit={(e) => {
              e.preventDefault();
              void install();
            }}
          >
            <label class="field grow">
              {t('more.plugins.urlLabel')}
              <input
                class="input mono"
                type="url"
                inputmode="url"
                autocomplete="off"
                spellcheck={false}
                placeholder="https://github.com/…/….git"
                value={url()}
                onInput={(e) => setUrl(e.currentTarget.value)}
                disabled={installing()}
              />
            </label>
            <button type="submit" class="btn primary" disabled={installing() || !url().trim().startsWith('https://')}>
              {installing() ? t('more.plugins.installing') : t('more.plugins.install')}
            </button>
          </form>
          <p class="field-hint">{t('more.plugins.installHint')}</p>
        </Show>
        <Show when={list()} fallback={<p class="muted">{t('more.plugins.loading')}</p>}>
          {(items) => (
            <Show when={items().length} fallback={<p class="muted">{t('more.plugins.empty')}</p>}>
              <ul class="plg-list">
                <For each={items()}>{(p) => <PluginRow plugin={p} local={local()} onChange={changed} onError={setError} />}</For>
              </ul>
            </Show>
          )}
        </Show>
      </section>
    </>
  );
}
