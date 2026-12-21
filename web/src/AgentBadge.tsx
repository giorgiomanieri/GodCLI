import { Show } from 'solid-js';

import { AgentMark } from '@/AccountSwitch';
import { providerLabel, type Provider } from '@/types';

const LETTER: Record<string, { letter: string; bg: string; fg: string }> = {
  cursor: { letter: 'C', bg: '#1f1f1f', fg: '#f5f5f5' },
  opencode: { letter: 'O', bg: '#3b3f4a', fg: '#f5f5f5' },
  ollama: { letter: 'O', bg: '#f4f4f4', fg: '#111111' },
  api: { letter: 'A', bg: '#5b3cc4', fg: '#ffffff' },
};

/** Open-weight model families, by their id: a local or API agent shows the model that answered, not itself. */
const FAMILIES: { re: RegExp; letter: string; bg: string; fg: string; name: string }[] = [
  { re: /qwen|qwq/i, letter: 'Q', bg: '#615ced', fg: '#ffffff', name: 'Qwen' },
  { re: /deepseek/i, letter: 'D', bg: '#4d6bfe', fg: '#ffffff', name: 'DeepSeek' },
  { re: /llama|meta/i, letter: 'L', bg: '#0866ff', fg: '#ffffff', name: 'Llama' },
  { re: /gemma|gemini/i, letter: 'G', bg: '#1a73e8', fg: '#ffffff', name: 'Gemma' },
  { re: /mistral|mixtral|devstral|magistral|codestral/i, letter: 'M', bg: '#fa520f', fg: '#ffffff', name: 'Mistral' },
  { re: /glm|zhipu|chatglm/i, letter: 'Z', bg: '#2b5cff', fg: '#ffffff', name: 'GLM' },
  { re: /kimi|moonshot/i, letter: 'K', bg: '#111111', fg: '#ffffff', name: 'Kimi' },
  { re: /gpt-oss/i, letter: 'O', bg: '#10a37f', fg: '#ffffff', name: 'gpt-oss' },
  { re: /phi-?\d/i, letter: 'P', bg: '#0078d4', fg: '#ffffff', name: 'Phi' },
  { re: /nemo|nemotron/i, letter: 'N', bg: '#76b900', fg: '#0b1a00', name: 'Nemotron' },
  { re: /hunyuan|hy\d|hy4/i, letter: 'H', bg: '#0052d9', fg: '#ffffff', name: 'Hunyuan' },
  { re: /minimax/i, letter: 'X', bg: '#e8443a', fg: '#ffffff', name: 'MiniMax' },
];

/** The family of a model id, when it is one of FAMILIES. */
export const modelFamily = (model?: string) => (model ? FAMILIES.find((f) => f.re.test(model)) : undefined);

/** The mark of the agent that wrote a reply, beside each of its answers; for a local or API agent, the mark of its model. */
export function AgentBadge(props: { provider: string; model?: string }) {
  const known = () => props.provider as Provider;
  const fam = () => (props.provider === 'ollama' || props.provider === 'api' ? modelFamily(props.model) : undefined);
  return (
    <Show
      when={fam()}
      fallback={<ProviderMark provider={props.provider} known={known()} />}
    >
      {(f) => (
        <span class="agent-badge" title={f().name + ' · ' + (props.model ?? '') + ' (' + (providerLabel[known()] ?? props.provider) + ')'} aria-hidden="true">
          <span class="agent-badge-letter" style={{ background: f().bg, color: f().fg }}>
            {f().letter}
          </span>
        </span>
      )}
    </Show>
  );
}

function ProviderMark(props: { provider: string; known: Provider }) {
  return (
    <span class="agent-badge" title={providerLabel[props.known] ?? props.provider} aria-hidden="true">
      <Show
        when={props.provider === 'claude' || props.provider === 'codex'}
        fallback={
          <span class="agent-badge-letter" style={{ background: LETTER[props.provider]?.bg ?? 'var(--surface-3)', color: LETTER[props.provider]?.fg ?? 'var(--text-2)' }}>
            {LETTER[props.provider]?.letter ?? (props.provider[0] ?? '?').toUpperCase()}
          </span>
        }
      >
        <AgentMark provider={props.provider as 'claude' | 'codex'} size={18} />
      </Show>
    </span>
  );
}

/**
 * The mark of a model, before its name in the model picker: Claude and OpenAI models show
 * their maker's mark, open-weight families their letter, anything else its agent's mark.
 */
export function ModelMark(props: { provider: Provider; model?: string }) {
  const maker = (): 'claude' | 'codex' | undefined => {
    const m = props.model ?? '';
    if (/claude|opus|sonnet|haiku|fable/i.test(m)) return 'claude';
    if (/gpt-oss/i.test(m)) return undefined;
    if (/gpt|codex|^o\d/i.test(m)) return 'codex';
    if (!m && (props.provider === 'claude' || props.provider === 'codex')) return props.provider;
    return undefined;
  };
  const fam = () => (maker() ? undefined : modelFamily(props.model));
  return (
    <span class="model-mark" aria-hidden="true">
      <Show
        when={maker()}
        fallback={
          <Show when={fam()} fallback={<ProviderMark provider={props.provider} known={props.provider} />}>
            {(f) => (
              <span class="agent-badge-letter" style={{ background: f().bg, color: f().fg }}>
                {f().letter}
              </span>
            )}
          </Show>
        }
      >
        {(p) => <AgentMark provider={p()} size={16} />}
      </Show>
    </span>
  );
}
