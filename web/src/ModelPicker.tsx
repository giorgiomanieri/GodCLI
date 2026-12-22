import { For, Show } from 'solid-js';

import { ModelMark } from '@/AgentBadge';
import { agentFor, agents, agentsError, agentsLoading, choiceFor, choiceText, effortLabel, loadAgents, modelChoice, setEffort, setModel } from '@/agents';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { usePopover } from '@/popover';
import { openExternal } from '@/remote';
import { otherProvider, providerLabel, switchTargets, type ModelChoice, type ModelInfo, type Provider } from '@/types';

/**
 * The model and effort for the CLI's start, and the way to another agent: its
 * models are listed under its name. Once the CLI runs, the own models are
 * read-only, except for an idle Claude session, which can move to another one.
 */
export function ModelPicker(props: {
  provider: Provider;
  /** The CLI already runs, or the conversation has a model of its own (own). */
  running: boolean;
  /** What it was started with, when known. */
  fixed?: string;
  /** The conversation exists: another agent means a switch, else it just changes the new conversation's agent. */
  exists: boolean;
  onOtherAgent: (to: Provider, choice: ModelChoice) => void;
  /** A running Claude session: its effort, which a pick changes from the next prompt on (/effort). */
  runningEffort?: string;
  runningModel?: string;
  onRunningEffort?: (effort: string) => void;
  onRunningModel?: (model: string) => void;
  own?: boolean;
}) {
  const pop = usePopover();
  const other = () => otherProvider(props.provider);
  const choice = () => modelChoice(props.provider);

  const toggle = () => {
    if (!pop.open()) void loadAgents();
    pop.toggle();
  };
  const label = () => (props.running ? props.fixed || t('picker.inUse') : choiceText(props.provider, choice()));
  const pick = (m: ModelInfo) => (props.running ? props.onRunningModel?.(m.id) : setModel(props.provider, m.id));
  const pickOther = (to: Provider, m: ModelInfo) => {
    pop.close(false);
    props.onOtherAgent(to, choiceFor(to, m.id));
  };
  const current = () => agentFor(props.provider)?.models.find((m) => m.id === choice().model);
  /** The efforts a running session can move to: its model's, else the chosen one's. */
  const liveEfforts = () => {
    if (!props.running || !props.onRunningEffort) return [];
    const models = agentFor(props.provider)?.models ?? [];
    const m = models.find((x) => x.id === props.runningModel) ?? current() ?? models.find((x) => x.efforts.length > 1);
    return m && m.efforts.length > 1 ? m.efforts : [];
  };

  return (
    <div class="picker" ref={pop.root}>
      <button
        type="button"
        class="picker-btn"
        ref={pop.trigger}
        aria-haspopup="menu"
        aria-expanded={pop.open()}
        aria-label={t('picker.menuAria') + ': ' + label()}
        onClick={toggle}
        title={props.running ? t('picker.titleRunning', { agent: providerLabel[other()] }) : t('picker.titleNew')}
      >
        <ModelMark provider={props.provider} model={props.running ? props.runningModel || props.fixed || choice().model : choice().model} />
        <span class="picker-label">{label()}</span>
        <Icon name="chevron" size={12} class="picker-chev" />
      </button>
      <Show when={pop.open()}>
        <div class="menu picker-menu" role="menu" aria-label={t('picker.menuAria')} onKeyDown={pop.onKeyDown}>
          <div class="menu-section">{providerLabel[props.provider]}</div>
          <Show when={props.running}>
            <p class="menu-note">
              {props.own
                ? t('picker.ownModel')
                : props.onRunningModel
                ? t('picker.runningSwitch')
                : props.provider === 'claude'
                  ? t('picker.runningBusy')
                  : liveEfforts().length
                    ? t('picker.runningEffort')
                    : t('picker.running')}
            </p>
          </Show>
          <Show when={liveEfforts().length}>
            <div class="menu-efforts" role="group" aria-label={t('common.reasoning')}>
              <span class="menu-hint">{t('common.reasoning')}</span>
              <div class="seg small">
                <For each={liveEfforts()}>
                  {(e) => (
                    <button type="button" data-item aria-pressed={props.runningEffort === e} onClick={() => props.onRunningEffort?.(e)}>
                      {effortLabel(e)}
                    </button>
                  )}
                </For>
              </div>
            </div>
          </Show>
          <Show when={agentFor(props.provider)} fallback={<AgentsState />}>
            {(agent) => (
              <>
                <For each={agent().models}>
                  {(m) => (
                    <button
                      type="button"
                      role="menuitemradio"
                      data-item
                      class="menu-item"
                      aria-checked={(props.running ? props.runningModel : choice().model) === m.id}
                      disabled={props.running && !props.onRunningModel}
                      onClick={() => pick(m)}
                    >
                      <Icon name="check" size={14} class="menu-check" />
                      <ModelMark provider={props.provider} model={m.id} />
                      <span class="grow">{m.label || m.id}</span>
                      <Show when={m.id === agent().defaultModel}>
                        <span class="menu-hint">{t('common.default')}</span>
                      </Show>
                    </button>
                  )}
                </For>
                <Show when={!props.running && current() && current()!.efforts.length > 1}>
                  <div class="menu-efforts" role="group" aria-label={t('common.reasoning')}>
                    <span class="menu-hint">{t('common.reasoning')}</span>
                    <div class="seg small">
                      <For each={current()!.efforts}>
                        {(e) => (
                          <button
                            type="button"
                            data-item
                            aria-pressed={choice().effort === e}
                            onClick={() => setEffort(props.provider, choice().model, e)}
                          >
                            {effortLabel(e)}
                          </button>
                        )}
                      </For>
                    </div>
                  </div>
                </Show>
              </>
            )}
          </Show>
          <For each={switchTargets(props.provider)}>
            {(to) => (
              <>
                <div class="menu-sep" role="separator" />
                <div class="menu-section">
                  <Icon name="swap" size={13} /> {props.exists ? t('common.switchTo', { agent: providerLabel[to] }) : providerLabel[to]}
                </div>
                <Show when={agentFor(to)} fallback={<AgentsState />}>
                  {(agent) => (
                    <Show
                      when={agent().installed}
                      fallback={
                        <p class="menu-note">
                          {t('picker.notInstalled', { agent: providerLabel[to] })}{' '}
                          <Show when={agent().installUrl}>
                            <button type="button" class="link-btn" data-item onClick={() => openExternal(agent().installUrl)}>
                              {t('more.installPage')}
                            </button>
                          </Show>
                        </p>
                      }
                    >
                      <For each={agent().models}>
                        {(m) => (
                          <button type="button" role="menuitem" data-item class="menu-item" onClick={() => pickOther(to, m)}>
                            <ModelMark provider={to} model={m.id} />
                            <span class="grow">{m.label || m.id}</span>
                            <Show when={props.exists}>
                              <Icon name="chevron" size={13} class="menu-hint" />
                            </Show>
                          </button>
                        )}
                      </For>
                    </Show>
                  )}
                </Show>
              </>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}

function AgentsState() {
  return (
    <Show when={!agents() || agentsLoading() || agentsError()} fallback={<p class="menu-note">{t('picker.none')}</p>}>
    <Show
      when={!agentsLoading() && agentsError()}
      fallback={
        <p class="menu-note">
          <span class="spinner" aria-hidden="true" /> {t('picker.loading')}
        </p>
      }
    >
      <p class="menu-note error">
        {agentsError()}{' '}
        <button type="button" class="link-btn" data-item onClick={() => void loadAgents(true)}>
          {t('common.retry')}
        </button>
      </p>
    </Show>
    </Show>
  );
}
