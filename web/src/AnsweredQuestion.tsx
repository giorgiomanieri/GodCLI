import { For, Show } from 'solid-js';

import { t } from '@/i18n';
import { Icon } from '@/icons';
import type { AnsweredQuestion } from '@/types';

type Q = { question: string; header: string; options: { label: string; description: string }[]; multiSelect: boolean };

const rec = (v: unknown): Record<string, unknown> => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const str = (v: unknown) => (typeof v === 'string' ? v : '');

/** The questions of an AskUserQuestion input, loosely read. */
export function readQuestions(v: unknown): Q[] {
  return (Array.isArray(v) ? v : []).map((raw) => {
    const q = rec(raw);
    const options = (Array.isArray(q.options) ? q.options : []).map((o) => ({ label: str(rec(o).label), description: str(rec(o).description) }));
    return { question: str(q.question), header: str(q.header), options, multiSelect: q.multiSelect === true };
  });
}

/** The options an answer picked, and what was written beside them ("a, b, my words"). */
function split(q: Q, answer: string) {
  const labels = q.options.map((o) => o.label).filter(Boolean);
  if (labels.includes(answer)) return { picked: [answer], other: '' };
  const parts = answer.split(', ');
  const picked = labels.filter((l) => parts.includes(l));
  const other = parts.filter((p) => !labels.includes(p)).join(', ');
  return { picked, other };
}

/** A question card once answered: what was asked, the options, the answer given. It stays in the chat where it was asked. */
export function AnsweredQuestionCard(props: { item: AnsweredQuestion }) {
  const qs = () => readQuestions(props.item.questions);
  return (
    <section class="answered-card" aria-label={t('answered.aria')}>
      <div class="answered-head">
        <Icon name="check" size={14} />
        <span>{t('answered.title')}</span>
      </div>
      <For each={qs()}>
        {(q) => {
          const a = () => split(q, props.item.answers[q.question] ?? '');
          return (
            <div class="answered-q">
              <div class="answered-text">
                <Show when={q.header}>
                  <span class="chip">{q.header}</span>{' '}
                </Show>
                {q.question}
              </div>
              <div class="answered-options">
                <For each={q.options}>
                  {(o) => (
                    <span class="answered-option" classList={{ picked: a().picked.includes(o.label) }} title={o.description}>
                      <Show when={a().picked.includes(o.label)}>
                        <Icon name="check" size={12} />
                      </Show>
                      {o.label}
                    </span>
                  )}
                </For>
              </div>
              <Show when={a().other}>
                <div class="answered-other">
                  <span class="muted">{t('answered.other')}</span> {a().other}
                </div>
              </Show>
            </div>
          );
        }}
      </For>
    </section>
  );
}
