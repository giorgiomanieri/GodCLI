import { createSignal, For, lazy, onMount, Show } from 'solid-js';

import { agents, agentsError, agentsLoading, effortLabel, loadAgents } from '@/agents';
import { api } from '@/api';
import { closeDialog } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { providerLabel, type AgentInfo, type Provider } from '@/types';
import { PanelFrame, ProviderBadge } from '@/ui';

const TerminalView = lazy(() => import('@/TerminalView').then((m) => ({ default: m.TerminalView })));

function AgentCard(props: { agent: AgentInfo; updating: boolean; onUpdate: () => void }) {
  const a = () => props.agent;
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
        <button type="button" class="btn sm" classList={{ primary: a().updateAvailable }} disabled={props.updating} onClick={() => props.onUpdate()}>
          <Icon name="download" size={14} /> {a().installed ? t('agents.update') : t('agents.install')}
        </button>
      </header>
      <Show when={a().models.length}>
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
    </section>
  );
}

/** "Agenti": versions, updates and models of Claude and Codex. */
export function AgentsPanel(props: { embedded?: boolean }) {
  const [terminal, setTerminal] = createSignal<{ id: string; provider: Provider; done: string }>();
  const [error, setError] = createSignal('');
  const [starting, setStarting] = createSignal(false);
  onMount(() => void loadAgents(true));

  const update = async (p: Provider) => {
    setError('');
    setStarting(true);
    try {
      const res = await api<{ terminalId: string }>('/agents/' + p + '/update', { method: 'POST' });
      setTerminal({ id: res.terminalId, provider: p, done: '' });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setStarting(false);
    }
  };
  const onClosed = (reason: string) => {
    const current = terminal();
    if (current) setTerminal({ ...current, done: reason || t('agents.updateDone') });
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
          <For each={agents()}>{(a) => <AgentCard agent={a} updating={starting() || (!!terminal() && !terminal()!.done)} onUpdate={() => void update(a.provider)} />}</For>
        </Show>
        <Show when={terminal()} keyed>
          {(tm) => (
            <section class="update-term" aria-label={t('agents.updateOf', { agent: providerLabel[tm.provider] })}>
              <header class="update-head">
                <Show when={!tm.done} fallback={<Icon name="check" size={15} />}>
                  <span class="spinner" aria-hidden="true" />
                </Show>
                <span class="grow">{tm.done || t('agents.updating', { agent: providerLabel[tm.provider] })}</span>
                <button type="button" class="btn ghost sm" onClick={() => setTerminal(undefined)}>
                  {t('common.hide')}
                </button>
              </header>
              <div class="update-screen">
                <TerminalView id={tm.id} visible onClosed={onClosed} />
              </div>
            </section>
          )}
        </Show>
      </div>
    </PanelFrame>
  );
}
