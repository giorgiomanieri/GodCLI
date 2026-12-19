import { createResource, createSignal, Match, onCleanup, Show, Switch } from 'solid-js';

import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { listPlugins, pluginFrameUrl, pluginRpc, RPC_METHODS, rpcPathOk, type Plugin, type RpcMethod } from '@/plugins';

/** How often the tab looks again while the plugin's server starts. */
const POLL_MS = 2000;
/** The frame's address lives 12 hours: it is renewed a little before. */
const RENEW_MS = 11 * 60 * 60 * 1000;

type RpcRequest = { type: 'godcli-rpc'; id: string | number; method: RpcMethod; path: string; body?: unknown };

function isRpcRequest(d: unknown): d is RpcRequest {
  if (!d || typeof d !== 'object') return false;
  const r = d as Record<string, unknown>;
  return (
    r.type === 'godcli-rpc' &&
    (typeof r.id === 'string' || typeof r.id === 'number') &&
    typeof r.method === 'string' &&
    (RPC_METHODS as readonly string[]).includes(r.method) &&
    typeof r.path === 'string' &&
    rpcPathOk(r.path)
  );
}

/** Whether the plugin can show its page now. */
const usable = (p: Plugin) => p.status === 'ready' || p.status === 'running';

function Notice(props: { text: string; error?: string; busy?: boolean; onRetry?: () => void }) {
  return (
    <div class="plg-tab-state" role="status">
      <Icon name={props.busy ? 'refresh' : 'info'} size={20} class={props.busy ? 'plg-spin' : undefined} />
      <p>{props.text}</p>
      <Show when={props.error}>
        <p class="plg-tab-error mono">{props.error}</p>
      </Show>
      <Show when={props.onRetry}>
        <button type="button" class="btn sm" onClick={() => props.onRetry?.()}>
          {t('more.plugins.retry')}
        </button>
      </Show>
    </div>
  );
}

/**
 * A plugin's tab: its page in a sandboxed frame (scripts only, no access to
 * GodCLI's origin) and the bridge that carries the frame's requests to the
 * plugin's server.
 */
export function PluginTab(props: { name: string }) {
  const [plugin, { refetch }] = createResource(
    () => props.name,
    async (name) => (await listPlugins()).find((p) => p.name === name) ?? null,
  );
  const [renew, setRenew] = createSignal(0);
  const [frameUrl] = createResource(
    () => {
      const p = plugin();
      return p && usable(p) ? { name: p.name, n: renew() } : false;
    },
    (k) => pluginFrameUrl(k.name),
  );
  let frame: HTMLIFrameElement | undefined;

  const poll = setInterval(() => {
    const p = plugin();
    if (p && p.status === 'starting' && !plugin.loading) void refetch();
  }, POLL_MS);
  const renewTimer = setInterval(() => setRenew((n) => n + 1), RENEW_MS);

  const onMessage = (e: MessageEvent) => {
    // Only the frame of this tab: its origin is opaque ("null"), so the window is what identifies it.
    if (!frame || e.source !== frame.contentWindow || !isRpcRequest(e.data)) return;
    const req = e.data;
    const target = frame.contentWindow;
    void pluginRpc(props.name, req.method, req.path, req.body).then((res) => {
      if (frame?.contentWindow === target) target?.postMessage({ type: 'godcli-rpc-result', id: req.id, status: res.status, body: res.body }, '*');
    });
  };
  window.addEventListener('message', onMessage);
  onCleanup(() => {
    clearInterval(poll);
    clearInterval(renewTimer);
    window.removeEventListener('message', onMessage);
  });

  return (
    <div class="plg-tab">
      <Switch fallback={<Notice text={t('more.plugins.tab.loading')} busy />}>
        <Match when={plugin.error}>
          <Notice text={errorText(plugin.error)} onRetry={() => void refetch()} />
        </Match>
        <Match when={plugin() === null}>
          <Notice text={t('more.plugins.tab.notFound')} />
        </Match>
        <Match when={plugin()?.status === 'broken'}>
          <Notice text={t('more.plugins.tab.broken')} error={plugin()?.error} />
        </Match>
        <Match when={plugin()?.status === 'disabled'}>
          <Notice text={t('more.plugins.tab.disabled')} onRetry={() => void refetch()} />
        </Match>
        <Match when={plugin()?.status === 'build_needed'}>
          <Notice text={t('more.plugins.tab.build')} onRetry={() => void refetch()} />
        </Match>
        <Match when={plugin()?.status === 'starting'}>
          <Notice text={t('more.plugins.tab.starting')} error={plugin()?.error} busy />
        </Match>
        <Match when={plugin()?.status === 'failed' || plugin()?.status === 'stopped'}>
          <Notice text={t('more.plugins.tab.failed')} error={plugin()?.error} onRetry={() => void refetch()} />
        </Match>
        <Match when={frameUrl.error}>
          <Notice text={errorText(frameUrl.error)} onRetry={() => void refetch()} />
        </Match>
        <Match when={frameUrl()}>
          {(url) => (
            <iframe
              ref={frame}
              class="plg-frame"
              src={url()}
              sandbox="allow-scripts"
              referrerpolicy="no-referrer"
              title={t('more.plugins.frameTitle', { name: plugin()?.displayName ?? props.name })}
            />
          )}
        </Match>
      </Switch>
    </div>
  );
}
