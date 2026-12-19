import { For, Show } from 'solid-js';

import { agentFor, agents, agentsError, agentsLoading, choiceText, effortLabel, loadAgents, modelChoice, setModelChoice, validChoice } from '@/agents';
import { Icon } from '@/icons';
import { usePopover } from '@/popover';
import { otherProvider, providerLabel, type ModelChoice, type ModelInfo, type Provider } from '@/types';

/**
 * The model and effort for the CLI's start, and the way to another agent: its
 * models are listed under its name. Once the CLI runs, the own models are
 * shown read-only.
 */
export function ModelPicker(props: {
  provider: Provider;
  /** The CLI already runs: model and effort are fixed. */
  running: boolean;
  /** What it was started with, when known. */
  fixed?: string;
  /** The conversation exists: another agent means a switch, else it just changes the new conversation's agent. */
  exists: boolean;
  onOtherAgent: (to: Provider, choice: ModelChoice) => void;
}) {
  const pop = usePopover();
  const other = () => otherProvider(props.provider);
  const choice = () => modelChoice(props.provider);

  const toggle = () => {
    if (!pop.open()) void loadAgents();
    pop.toggle();
  };
  const label = () => (props.running ? props.fixed || 'Modello in uso' : choiceText(props.provider, choice()));
  const pick = (m: ModelInfo) => {
    setModelChoice(props.provider, validChoice(props.provider, { model: m.id, effort: choice().effort }));
  };
  const pickOther = (m: ModelInfo) => {
    pop.close(false);
    props.onOtherAgent(other(), validChoice(other(), { model: m.id, effort: modelChoice(other()).effort }));
  };
  const current = () => agentFor(props.provider)?.models.find((m) => m.id === choice().model);

  return (
    <div class="picker" ref={pop.root}>
      <button
        type="button"
        class="picker-btn"
        ref={pop.trigger}
        aria-haspopup="menu"
        aria-expanded={pop.open()}
        onClick={toggle}
        title={props.running ? 'Modello e ragionamento in uso; da qui puoi passare a ' + providerLabel[other()] : 'Modello e ragionamento per l’avvio della CLI'}
      >
        <Icon name="sparkle" size={14} />
        <span class="picker-label">{label()}</span>
        <Icon name="chevron" size={12} class="picker-chev" />
      </button>
      <Show when={pop.open()}>
        <div class="menu picker-menu" role="menu" aria-label="Modello e agente" onKeyDown={pop.onKeyDown}>
          <div class="menu-section">{providerLabel[props.provider]}</div>
          <Show when={props.running}>
            <p class="menu-note">La CLI è già avviata: modello e ragionamento restano questi fino al prossimo avvio.</p>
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
                      aria-checked={!props.running && choice().model === m.id}
                      disabled={props.running}
                      onClick={() => pick(m)}
                    >
                      <Icon name="check" size={14} class="menu-check" />
                      <span class="grow">{m.label || m.id}</span>
                      <Show when={m.id === agent().defaultModel}>
                        <span class="menu-hint">predefinito</span>
                      </Show>
                    </button>
                  )}
                </For>
                <Show when={!props.running && current() && current()!.efforts.length > 1}>
                  <div class="menu-efforts" role="group" aria-label="Ragionamento">
                    <span class="menu-hint">Ragionamento</span>
                    <div class="seg small">
                      <For each={current()!.efforts}>
                        {(e) => (
                          <button
                            type="button"
                            data-item
                            aria-pressed={choice().effort === e}
                            onClick={() => setModelChoice(props.provider, { model: choice().model, effort: e })}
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
          <div class="menu-sep" role="separator" />
          <div class="menu-section">
            <Icon name="swap" size={13} /> {props.exists ? 'Passa a ' + providerLabel[other()] : providerLabel[other()]}
          </div>
          <Show when={agentFor(other())} fallback={<AgentsState />}>
            {(agent) => (
              <Show when={agent().installed} fallback={<p class="menu-note">{providerLabel[other()]} non è installato.</p>}>
                <For each={agent().models}>
                  {(m) => (
                    <button type="button" role="menuitem" data-item class="menu-item" onClick={() => pickOther(m)}>
                      <span class="dot-slot">
                        <span class={'dot ' + other()} aria-hidden="true" />
                      </span>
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
        </div>
      </Show>
    </div>
  );
}

function AgentsState() {
  return (
    <Show when={!agents() || agentsLoading() || agentsError()} fallback={<p class="menu-note">Nessun modello disponibile.</p>}>
    <Show
      when={!agentsLoading() && agentsError()}
      fallback={
        <p class="menu-note">
          <span class="spinner" aria-hidden="true" /> Carico i modelli…
        </p>
      }
    >
      <p class="menu-note error">
        {agentsError()}{' '}
        <button type="button" class="link-btn" data-item onClick={() => void loadAgents(true)}>
          Riprova
        </button>
      </p>
    </Show>
    </Show>
  );
}
