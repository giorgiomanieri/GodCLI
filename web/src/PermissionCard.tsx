import { createSignal, For, Index, Match, Show, Switch } from 'solid-js';

import { renderMarkdown } from '@/markdown';
import { providerLabel, type PermissionRequest } from '@/types';

/** The body of POST /chat/permissions/{id}. */
export type PermissionAnswer = {
  allow: boolean;
  updatedInput?: Record<string, unknown>;
  alwaysAllow?: boolean;
  message?: string;
};

type Respond = (answer: PermissionAnswer) => void;
type Option = { label: string; description: string };
type Question = { question: string; header: string; options: Option[]; multiSelect: boolean };

const asRecord = (v: unknown): Record<string, unknown> => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const asString = (v: unknown): string => (typeof v === 'string' ? v : '');

function parseQuestions(input: Record<string, unknown>): Question[] {
  const list = Array.isArray(input.questions) ? input.questions : [];
  return list.map((raw) => {
    const q = asRecord(raw);
    const options = (Array.isArray(q.options) ? q.options : []).map((o) => {
      const r = asRecord(o);
      return { label: asString(r.label), description: asString(r.description) };
    });
    return { question: asString(q.question), header: asString(q.header), options, multiSelect: q.multiSelect === true };
  });
}

/** The line that says what a tool call does: its command, file, pattern or address. */
export function inputSummary(input: Record<string, unknown>): string {
  for (const key of ['command', 'file_path', 'path', 'pattern', 'url', 'query', 'description', 'prompt']) {
    const v = input[key];
    if (typeof v === 'string' && v.trim()) return v.length > 300 ? `${v.slice(0, 300)}…` : v;
  }
  return '';
}

function GenericPermission(props: { request: PermissionRequest; busy: boolean; respond: Respond }) {
  const [message, setMessage] = createSignal('');
  const summary = () => inputSummary(props.request.input);
  return (
    <>
      <p class="permission-title">
        {providerLabel[props.request.provider]} chiede di usare <strong>{props.request.toolName}</strong>
      </p>
      <Show when={summary()}>
        <pre class="permission-summary">{summary()}</pre>
      </Show>
      <details>
        <summary class="muted small">Dettagli</summary>
        <pre class="permission-summary">{JSON.stringify(props.request.input, null, 2)}</pre>
      </details>
      <label class="field small">
        Messaggio se neghi (facoltativo)
        <input type="text" value={message()} onInput={(e) => setMessage(e.currentTarget.value)} />
      </label>
      <div class="actions">
        <button class="primary" disabled={props.busy} onClick={() => props.respond({ allow: true })}>
          Consenti
        </button>
        <button disabled={props.busy} onClick={() => props.respond({ allow: true, alwaysAllow: true })}>
          Consenti sempre
        </button>
        <button
          class="danger"
          disabled={props.busy}
          onClick={() => props.respond({ allow: false, message: message().trim() || undefined })}
        >
          Nega
        </button>
      </div>
    </>
  );
}

function QuestionBlock(props: {
  question: Question;
  index: number;
  chosen: string[];
  other: string | undefined;
  onChosen: (labels: string[]) => void;
  onOther: (text: string | undefined) => void;
}) {
  const multi = () => props.question.multiSelect;
  const toggle = (label: string) => {
    const on = props.chosen.includes(label);
    if (multi()) props.onChosen(on ? props.chosen.filter((l) => l !== label) : [...props.chosen, label]);
    else {
      props.onChosen(on ? [] : [label]);
      props.onOther(undefined);
    }
  };
  const toggleOther = () => {
    if (props.other !== undefined) props.onOther(undefined);
    else {
      props.onOther('');
      if (!multi()) props.onChosen([]);
    }
  };
  const headingId = () => `q-${props.index}`;
  return (
    <fieldset class="question" aria-labelledby={headingId()}>
      <legend id={headingId()}>
        <Show when={props.question.header}>
          <span class="chip">{props.question.header}</span>{' '}
        </Show>
        {props.question.question}
        <Show when={multi()}>
          <span class="muted small"> (scelta multipla)</span>
        </Show>
      </legend>
      <div class="options">
        <For each={props.question.options}>
          {(o) => (
            <button type="button" class="option" aria-pressed={props.chosen.includes(o.label)} onClick={() => toggle(o.label)}>
              <span class="option-label">{o.label}</span>
              <Show when={o.description}>
                <span class="muted small">{o.description}</span>
              </Show>
            </button>
          )}
        </For>
        <button type="button" class="option" aria-pressed={props.other !== undefined} onClick={toggleOther}>
          <span class="option-label">Altro…</span>
        </button>
      </div>
      <Show when={props.other !== undefined}>
        <label class="field small">
          La tua risposta
          <input type="text" value={props.other ?? ''} onInput={(e) => props.onOther(e.currentTarget.value)} />
        </label>
      </Show>
    </fieldset>
  );
}

function QuestionPermission(props: { request: PermissionRequest; busy: boolean; respond: Respond }) {
  const questions = () => parseQuestions(props.request.input);
  const [chosen, setChosen] = createSignal<Record<number, string[]>>({});
  const [others, setOthers] = createSignal<Record<number, string | undefined>>({});

  const answerOf = (i: number): string => {
    const q = questions()[i];
    const picked = q.options.map((o) => o.label).filter((l) => (chosen()[i] ?? []).includes(l));
    const other = others()[i]?.trim();
    return [...picked, ...(other ? [other] : [])].join(', ');
  };
  const ready = () => questions().length > 0 && questions().every((_, i) => answerOf(i) !== '');

  const submit = () => {
    const answers: Record<string, string> = {};
    questions().forEach((q, i) => (answers[q.question] = answerOf(i)));
    props.respond({ allow: true, updatedInput: { ...props.request.input, answers } });
  };

  return (
    <>
      <p class="permission-title">{providerLabel[props.request.provider]} ti fa una domanda</p>
      <Index each={questions()}>
        {(q, i) => (
          <QuestionBlock
            question={q()}
            index={i}
            chosen={chosen()[i] ?? []}
            other={others()[i]}
            onChosen={(labels) => setChosen({ ...chosen(), [i]: labels })}
            onOther={(text) => setOthers({ ...others(), [i]: text })}
          />
        )}
      </Index>
      <div class="actions">
        <button class="primary" disabled={props.busy || !ready()} onClick={submit}>
          Invia risposte
        </button>
        <button disabled={props.busy} onClick={() => props.respond({ allow: false, message: "L'utente non ha voluto rispondere." })}>
          Annulla
        </button>
      </div>
    </>
  );
}

function PlanPermission(props: { request: PermissionRequest; busy: boolean; respond: Respond }) {
  const [feedback, setFeedback] = createSignal('');
  return (
    <>
      <p class="permission-title">Piano proposto</p>
      {/* sanitized by DOMPurify in renderMarkdown */}
      <div class="markdown plan" innerHTML={renderMarkdown(asString(props.request.input.plan))} />
      <label class="field small">
        Commento (per rifiutare)
        <textarea rows={2} value={feedback()} onInput={(e) => setFeedback(e.currentTarget.value)} />
      </label>
      <div class="actions">
        <button class="primary" disabled={props.busy} onClick={() => props.respond({ allow: true })}>
          Approva
        </button>
        <button
          class="danger"
          disabled={props.busy || !feedback().trim()}
          onClick={() => props.respond({ allow: false, message: feedback().trim() })}
        >
          Rifiuta con commento
        </button>
      </div>
    </>
  );
}

/** One open permission request, answered with the buttons that fit its tool. */
export function PermissionCard(props: { request: PermissionRequest; onRespond: (answer: PermissionAnswer) => Promise<void> }) {
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const respond: Respond = async (answer) => {
    setBusy(true);
    setError('');
    try {
      await props.onRespond(answer);
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Risposta non inviata');
    } finally {
      setBusy(false);
    }
  };
  return (
    <section class="permission" aria-label={`Richiesta: ${props.request.toolName}`}>
      <Switch fallback={<GenericPermission request={props.request} busy={busy()} respond={respond} />}>
        <Match when={props.request.toolName === 'AskUserQuestion'}>
          <QuestionPermission request={props.request} busy={busy()} respond={respond} />
        </Match>
        <Match when={props.request.toolName === 'ExitPlanMode'}>
          <PlanPermission request={props.request} busy={busy()} respond={respond} />
        </Match>
      </Switch>
      <Show when={error()}>
        <p class="error small" role="alert">
          {error()}
        </p>
      </Show>
    </section>
  );
}
