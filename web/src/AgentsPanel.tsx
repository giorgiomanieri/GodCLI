import { createSignal, For, lazy, onMount, Show, type JSX } from 'solid-js';

import { agents, agentsError, agentsLoading, loadAgents } from '@/agents';
import { api } from '@/api';
import { closeDialog } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { providerLabel, type AgentInfo, type Provider } from '@/types';
import { openExternal } from '@/remote';
import { PanelFrame, ProviderBadge } from '@/ui';

const AgentConfig = lazy(() => import('@/AgentConfig').then((m) => ({ default: m.AgentConfig })));
const StrataServerPanel = lazy(() => import('@/LocalAgentUI').then((m) => ({ default: m.StrataServerPanel })));
const ApiPanel = lazy(() => import('@/LocalAgentUI').then((m) => ({ default: m.ApiPanel })));
const OllamaPanel = lazy(() => import('@/LocalAgentUI').then((m) => ({ default: m.OllamaPanel })));
const TerminalView = lazy(() => import('@/TerminalView').then((m) => ({ default: m.TerminalView })));

/** GodCLI installs, updates and configures Claude Code and Codex; the other CLIs only get their official page. */
const managed = (p: Provider) => p === 'claude' || p === 'codex';

function AgentCard(props: { agent: AgentInfo; updating: boolean; onUpdate: () => void; children?: JSX.Element }) {
  const a = () => props.agent;
  const install = () => {
    if (managed(a().provider)) props.onUpdate();
    else if (a().installUrl) openExternal(a().installUrl ?? '');
  };
  return (
    <section class="agent-card" aria-label={providerLabel[a().provider]}>
      <header class="agent-head">
        <ProviderBadge provider={a().provider} />
        <span class="agent-version grow">
          <Show when={a().installed} fallback={<span class="muted">{t('agents.notInstalled')}</span>}>
            <span class="mono">{a().version || '?'}</span>
            <Show when={a().latest}>
              <span class="muted"> · {t('agents.latest', { version: a().latest })}</span>
            </Show>
          </Show>
        </span>
        <Show when={a().updateAvailable}>
          <span class="chip">{t('agents.updateAvailable')}</span>
        </Show>
        <Show when={managed(a().provider) || (!a().installed && a().provider !== 'ollama' && a().provider !== 'api')}>
          <button type="button" class="btn sm" classList={{ primary: a().updateAvailable }} disabled={props.updating && managed(a().provider)} onClick={install}>
            <Icon name="download" size={14} /> {a().installed ? t('agents.update') : t('agents.install')}
          </button>
        </Show>
      </header>
      {props.children}
      <Show when={a().provider === 'strata' && a().installed}>
        <StrataServerPanel />
      </Show>
      <Show when={a().provider === 'ollama'}>
        <OllamaPanel />
      </Show>
      <Show when={a().provider === 'api'}>
        <ApiPanel />
      </Show>
      <Show when={managed(a().provider)}>
        <AgentConfig agent={a()} />
      </Show>
    </section>
  );
}

/** "Agenti": versions, updates and models of Claude and Codex. */
export function AgentsPanel(props: { embedded?: boolean }) {
  // The update's terminal, and apart from it how it ended: the terminal view is
  // keyed on the terminal alone, so ending does not draw a new view, which would
  // reconnect to the closed terminal, be told again that it closed, and so on.
  const [terminal, setTerminal] = createSignal<{ id: string; provider: Provider }>();
  const [done, setDone] = createSignal('');
  const [error, setError] = createSignal('');
  const [starting, setStarting] = createSignal(false);
  onMount(() => void loadAgents(true));

  const update = async (p: Provider) => {
    setError('');
    setStarting(true);
    try {
      const res = await api<{ terminalId: string }>('/agents/' + p + '/update', { method: 'POST' });
      setDone('');
      setTerminal({ id: res.terminalId, provider: p });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setStarting(false);
    }
  };
  const onClosed = (id: string, reason: string) => {
    // Once per update: a view that reconnects later is told again.
    if (terminal()?.id !== id || done()) return;
    setDone(reason === 'lagged' ? t('agents.updateDone') + ' (' + reason + ')' : t('agents.updateDone'));
    void loadAgents(true);
  };

  return (
    <PanelFrame embedded={props.embedded} label={t('agents.title')} class="agents" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="settings" size={18} />
        </span>
        <div class="grow">
          <h2>{t('agents.title')}</h2>
          <p class="muted">{t('agents.subtitle')}</p>
        </div>
        <button type="button" class="icon-btn" onClick={() => void loadAgents(true)} disabled={agentsLoading()} aria-label={t('agents.recheck')} title={t('agents.recheckTitle')}>
          <Icon name="refresh" size={16} />
        </button>
        <Show when={!props.embedded}>
          <button type="button" class="icon-btn" onClick={closeDialog} aria-label={t('common.close')}>
            <Icon name="close" />
          </button>
        </Show>
      </header>
      <div class="dialog-body">
        <Show when={agentsError() || error()}>
          <div class="banner error" role="alert">
            <Icon name="alert" size={18} />
            <span class="banner-text">{error() || agentsError()}</span>
          </div>
        </Show>
        <Show when={agents()} fallback={<p class="muted"><span class="spinner" aria-hidden="true" /> {t('agents.checking')}</p>}>
          <For each={agents()}>
            {(a) => (
              <AgentCard agent={a} updating={starting() || (!!terminal() && !done())} onUpdate={() => void update(a.provider)}>
                {/* The install or update runs right under its agent, where the button was pressed. */}
                <Show when={terminal()?.provider === a.provider && terminal()} keyed>
                  {(tm) => (
                    <section class="update-term" aria-label={t('agents.updateOf', { agent: providerLabel[tm.provider] })}>
                      <header class="update-head">
                        <Show when={!done()} fallback={<Icon name="check" size={15} />}>
                          <span class="spinner" aria-hidden="true" />
                        </Show>
                        <span class="grow">{done() || t('agents.updating', { agent: providerLabel[tm.provider] })}</span>
                        <button type="button" class="btn ghost sm" onClick={() => setTerminal(undefined)}>
                          {t('common.hide')}
                        </button>
                      </header>
                      <div class="update-screen">
                        <TerminalView id={tm.id} visible onClosed={(reason) => onClosed(tm.id, reason)} />
                      </div>
                    </section>
                  )}
                </Show>
              </AgentCard>
            )}
          </For>
        </Show>
      </div>
    </PanelFrame>
  );
}
