import { createSignal } from 'solid-js';

import { api } from '@/api';
import { errorText, isRecord } from '@/format';
import type { AgentInfo, ModelChoice, ModelInfo, Provider } from '@/types';

const [agents, setAgents] = createSignal<AgentInfo[]>();
const [agentsError, setAgentsError] = createSignal('');
const [agentsLoading, setAgentsLoading] = createSignal(false);
let inflight: Promise<AgentInfo[]> | undefined;

export { agents, agentsError, agentsLoading };

/** The agents with their versions and models; once per page unless force. */
export function loadAgents(force = false): Promise<AgentInfo[]> {
  const known = agents();
  if (known && !force) return Promise.resolve(known);
  inflight ??= (async () => {
    setAgentsLoading(true);
    try {
      const list = (await api<AgentInfo[]>('/agents')) ?? [];
      setAgents(list);
      setAgentsError('');
      return list;
    } catch (e) {
      setAgentsError(errorText(e));
      return agents() ?? [];
    } finally {
      setAgentsLoading(false);
      inflight = undefined;
    }
  })();
  return inflight;
}

export const agentFor = (p: Provider): AgentInfo | undefined => agents()?.find((a) => a.provider === p);
export const modelInfo = (p: Provider, id: string): ModelInfo | undefined => agentFor(p)?.models.find((m) => m.id === id);
export const modelLabel = (p: Provider, id: string): string => modelInfo(p, id)?.label || id;

const EFFORTS: Record<string, string> = { none: 'Nessuno', minimal: 'Minimo', low: 'Basso', medium: 'Medio', high: 'Alto', xhigh: 'Molto alto', max: 'Massimo' };
export const effortLabel = (e: string): string => EFFORTS[e] ?? e;

const CHOICE_KEY = 'godcli.model.';

function readChoice(p: Provider): ModelChoice | undefined {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(CHOICE_KEY + p) ?? 'null');
    if (isRecord(raw) && typeof raw.model === 'string' && typeof raw.effort === 'string') return { model: raw.model, effort: raw.effort };
  } catch {
    // ignored: no choice yet
  }
  return undefined;
}

const [choices, setChoices] = createSignal<Partial<Record<Provider, ModelChoice>>>({ claude: readChoice('claude'), codex: readChoice('codex') });

/** A model and effort the agent offers: the given ones when valid, else its defaults. */
export function validChoice(p: Provider, wanted: ModelChoice | undefined): ModelChoice {
  const agent = agentFor(p);
  if (!agent) return wanted ?? { model: '', effort: '' };
  const model = agent.models.find((m) => m.id === wanted?.model) ?? agent.models.find((m) => m.id === agent.defaultModel) ?? agent.models[0];
  if (!model) return { model: '', effort: '' };
  const effort = wanted && model.efforts.includes(wanted.effort) ? wanted.effort : model.defaultEffort;
  return { model: model.id, effort };
}

/** The last model and effort chosen for an agent, checked against what it offers. */
export const modelChoice = (p: Provider): ModelChoice => validChoice(p, choices()[p]);

export function setModelChoice(p: Provider, choice: ModelChoice) {
  setChoices((prev) => ({ ...prev, [p]: choice }));
  localStorage.setItem(CHOICE_KEY + p, JSON.stringify(choice));
}

/** "Opus 5.5 · Alto", or the agent's default when nothing is known. */
export function choiceText(p: Provider, c: ModelChoice | undefined): string {
  if (!c?.model) return 'Modello predefinito';
  return modelLabel(p, c.model) + (c.effort ? ' · ' + effortLabel(c.effort) : '');
}
