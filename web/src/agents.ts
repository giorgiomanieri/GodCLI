import { createSignal } from 'solid-js';

import { api } from '@/api';
import { subscribe } from '@/events';
import { errorText, isRecord } from '@/format';
import { t, type Key } from '@/i18n';
import { PROVIDERS, type AgentInfo, type ModelChoice, type ModelInfo, type Provider } from '@/types';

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

const EFFORTS: Record<string, Key> = { none: 'effort.none', minimal: 'effort.minimal', low: 'effort.low', medium: 'effort.medium', high: 'effort.high', xhigh: 'effort.xhigh', max: 'effort.max', ultra: 'effort.ultra', persistent: 'effort.persistent' };
export const effortLabel = (e: string): string => (EFFORTS[e] ? t(EFFORTS[e]) : e);

const CHOICE_KEY = 'godcli.model.';
const EFFORT_KEY = 'godcli.efforts.';

function readChoice(p: Provider): ModelChoice | undefined {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(CHOICE_KEY + p) ?? 'null');
    if (isRecord(raw) && typeof raw.model === 'string' && typeof raw.effort === 'string') return { model: raw.model, effort: raw.effort };
  } catch {
    // ignored: no choice yet
  }
  return undefined;
}

/** The efforts the user picked, per agent and model: a model without one starts at its own default. */
function readEfforts(p: Provider): Record<string, string> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(EFFORT_KEY + p) ?? 'null');
    if (isRecord(raw)) return Object.fromEntries(Object.entries(raw).filter((e): e is [string, string] => typeof e[1] === 'string'));
  } catch {
    // ignored: no choice yet
  }
  return {};
}

const [choices, setChoices] = createSignal<Partial<Record<Provider, ModelChoice>>>(Object.fromEntries(PROVIDERS.map((p) => [p, readChoice(p)])));
const [efforts, setEfforts] = createSignal<Record<Provider, Record<string, string>>>(
  Object.fromEntries(PROVIDERS.map((p) => [p, readEfforts(p)])) as Record<Provider, Record<string, string>>,
);

/** False only when the agents are known and this one is not installed. */
export const installed = (p: Provider): boolean => agentFor(p)?.installed ?? true;

/** A model and effort the agent offers: the given ones when valid, else its defaults. */
export function validChoice(p: Provider, wanted: ModelChoice | undefined): ModelChoice {
  const agent = agentFor(p);
  if (!agent) return wanted ?? { model: '', effort: '' };
  const model = agent.models.find((m) => m.id === wanted?.model) ?? agent.models.find((m) => m.id === agent.defaultModel) ?? agent.models[0];
  if (!model) return { model: '', effort: '' };
  const effort = wanted && model.efforts.includes(wanted.effort) ? wanted.effort : model.defaultEffort;
  return { model: model.id, effort };
}

/** A model with the effort the user picked for it, else the model's default effort. */
export const choiceFor = (p: Provider, model: string): ModelChoice => validChoice(p, { model, effort: efforts()[p][model] ?? '' });

/** The last model chosen for an agent, with its effort, checked against what the agent offers. */
export const modelChoice = (p: Provider): ModelChoice => choiceFor(p, choices()[p]?.model ?? '');

/** The model to start the agent with; its effort stays the one picked for it, or its default. */
export function setModel(p: Provider, model: string) {
  const choice = { model, effort: choiceFor(p, model).effort };
  setChoices((prev) => ({ ...prev, [p]: choice }));
  localStorage.setItem(CHOICE_KEY + p, JSON.stringify(choice));
}

/** Remembers the effort picked for one model, without changing which model new sessions start with. */
export function rememberEffort(p: Provider, model: string, effort: string) {
  const next = { ...efforts()[p], [model]: effort };
  setEfforts((prev) => ({ ...prev, [p]: next }));
  localStorage.setItem(EFFORT_KEY + p, JSON.stringify(next));
}

/** The level picked in each session ("auto" too): a pick in one must not change the others. */
const SESSION_EFFORT_KEY = 'godcli.sessionEffort';
const [sessionEfforts, setSessionEfforts] = createSignal<Record<string, string>>(readSessionEfforts());
function readSessionEfforts(): Record<string, string> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(SESSION_EFFORT_KEY) ?? 'null');
    if (isRecord(raw)) return Object.fromEntries(Object.entries(raw).filter((e): e is [string, string] => typeof e[1] === 'string'));
  } catch {
    // ignored: no choice yet
  }
  return {};
}
export const sessionEffort = (sessionId: string | undefined): string => (sessionId ? (sessionEfforts()[sessionId] ?? '') : '');
export function setSessionEffort(sessionId: string, effort: string) {
  const next = { ...readSessionEfforts(), [sessionId]: effort };
  setSessionEfforts(next);
  localStorage.setItem(SESSION_EFFORT_KEY, JSON.stringify(next));
}

/** The effort the user picked for one model, and that model for the next sessions. */
export function setEffort(p: Provider, model: string, effort: string) {
  rememberEffort(p, model, effort);
  setModel(p, model);
}

/** "Opus 5.5 · Alto", or the agent's default when nothing is known. */
export function choiceText(p: Provider, c: ModelChoice | undefined): string {
  if (!c?.model) return t('picker.defaultModel');
  return modelLabel(p, c.model) + (c.effort ? ' · ' + effortLabel(c.effort) : '');
}

const AUTO_KEY = 'godcli.effortAuto.';
const [autoOn, setAutoOn] = createSignal<Record<string, boolean>>(
  Object.fromEntries(PROVIDERS.map((p) => [p, localStorage.getItem(AUTO_KEY + p) === '1'])),
);
/** "Auto" in the effort select: Haiku picks each Claude prompt's effort. */
export const autoEffort = (p: Provider, sessionId?: string): boolean => {
  const own = sessionEffort(sessionId);
  return p === 'claude' && (own ? own === 'auto' : !!autoOn()[p]);
};
export function setAutoEffort(p: Provider, on: boolean) {
  setAutoOn((prev) => ({ ...prev, [p]: on }));
  if (on) localStorage.setItem(AUTO_KEY + p, '1');
  else localStorage.removeItem(AUTO_KEY + p);
}
const [picked, setPicked] = createSignal<Record<string, { effort: string; why?: string }>>({});
/** The level "Auto" last picked in a session. */
export const autoPicked = (sessionId: string | undefined) => (sessionId ? picked()[sessionId] : undefined);
export function notePicked(sessionId: string, effort: string, why?: string) {
  setPicked((prev) => ({ ...prev, [sessionId]: { effort, why } }));
}

subscribe('effort', (e) => notePicked(e.sessionId, e.effort, e.why));
