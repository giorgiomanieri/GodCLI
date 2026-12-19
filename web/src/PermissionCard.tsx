import { createContext, createMemo, createSignal, For, Index, Match, onCleanup, Show, Switch, useContext } from 'solid-js';

import { isEditable } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { renderMarkdown } from '@/markdown';
import { QuestionImageStrip } from '@/QuestionImageStrip';
import { comparisonKey, findRecentImagePaths, questionDisplayText, selectQuestionImages, type QuestionImages } from '@/questionImages';
import { toolIcon } from '@/tools';
import { providerLabel, type Message, type PermissionAnswer, type PermissionRequest } from '@/types';
import { Kbd } from '@/ui';

export type { PermissionAnswer };

type Respond = (answer: PermissionAnswer) => void;
type Option = { label: string; description: string };
type Question = { question: string; header: string; options: Option[]; multiSelect: boolean };
type Keys = { enter?: () => void; escape?: () => void; digit?: (n: number) => void };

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
    if (typeof v === 'string' && v.trim()) return v.length > 300 ? v.slice(0, 300) + '…' : v;
  }
  return '';
}

/** Whether a key press belongs to the card: not in a dialog or the terminal, not typed into a field (the empty composer excepted for Enter and Esc). */
function forCard(e: KeyboardEvent, kind: 'enter' | 'escape' | 'digit'): boolean {
  if (e.defaultPrevented || e.ctrlKey || e.altKey || e.metaKey || e.isComposing) return false;
  if (document.querySelector('[data-modal]')) return false;
  const t = e.target;
  if (t instanceof HTMLElement && t.closest('.xterm')) return false;
  if (kind === 'enter' && (e.shiftKey || (t instanceof HTMLElement && /^(BUTTON|A|SUMMARY)$/.test(t.tagName)))) return false;
  if (isEditable(t)) {
    if (kind === 'digit') return false;
    return t instanceof HTMLTextAreaElement && t.dataset.composer !== undefined && t.value.trim() === '';
  }
  return true;
}

/** False for the cards of a tab not shown: only the shown tab's card takes keys. */
const DockActive = createContext<() => boolean>(() => true);

function useCardKeys(keys: Keys) {
  const active = useContext(DockActive);
  const listener = (e: KeyboardEvent) => {
    if (!active()) return;
    if (e.key === 'Enter' && keys.enter && forCard(e, 'enter')) {
      e.preventDefault();
      keys.enter();
    } else if (e.key === 'Escape' && keys.escape && forCard(e, 'escape')) {
      e.preventDefault();
      keys.escape();
    } else if (/^[1-9]$/.test(e.key) && keys.digit && forCard(e, 'digit')) {
      e.preventDefault();
      keys.digit(Number(e.key));
    }
  };
  document.addEventListener('keydown', listener);
  onCleanup(() => document.removeEventListener('keydown', listener));
}

function GenericPermission(props: { request: PermissionRequest; busy: boolean; respond: Respond }) {
  const [message, setMessage] = createSignal('');
  const summary = () => inputSummary(props.request.input);
  const allow = () => !props.busy && props.respond({ allow: true });
  const deny = () => !props.busy && props.respond({ allow: false, message: message().trim() || undefined });
  useCardKeys({ enter: allow, escape: deny });
  return (
    <>
      <header class="card-head">
        <span class="card-icon">
          <Icon name={toolIcon(props.request.toolName)} />
        </span>
        <div class="card-heading">
          <span class="card-kicker">{t('perm.kicker')}</span>
          <span class="card-title">
            {t('perm.wants', { agent: providerLabel[props.request.provider] })} <strong>{props.request.toolName}</strong>
          </span>
        </div>
      </header>
      <Show when={summary()}>
        <pre class="code-block">{summary()}</pre>
      </Show>
      <details class="card-details">
        <summary>{t('perm.details')}</summary>
        <pre class="code-block">{JSON.stringify(props.request.input, null, 2)}</pre>
      </details>
      <div class="card-actions">
        <button class="btn primary" disabled={props.busy} onClick={allow}>
          {t('perm.allow')} <Kbd keys="Enter" />
        </button>
        <button class="btn" disabled={props.busy} onClick={() => props.respond({ allow: true, alwaysAllow: true })} title={t('perm.alwaysTitle')}>
          {t('perm.always')}
        </button>
        <input
          class="input grow"
          type="text"
          placeholder={t('perm.reasonPh')}
          aria-label={t('perm.reasonAria')}
          value={message()}
          onInput={(e) => setMessage(e.currentTarget.value)}
        />
        <button class="btn danger" disabled={props.busy} onClick={deny}>
          {t('perm.deny')} <Kbd keys="Esc" />
        </button>
      </div>
    </>
  );
}

function QuestionBlock(props: {
  question: Question;
  index: number;
  current: boolean;
  chosen: string[];
  other: string | undefined;
  onToggle: (label: string) => void;
  onToggleOther: () => void;
  onOther: (text: string) => void;
  /** The thumbnails under the question; none when they repeat the question above. */
  images?: QuestionImages;
  provider: string;
  sessionId: string;
}) {
  const headingId = () => 'q-' + props.index;
  return (
    <fieldset class="question" classList={{ current: props.current }} aria-labelledby={headingId()}>
      <legend id={headingId()}>
        <Show when={props.question.header}>
          <span class="chip">{props.question.header}</span>{' '}
        </Show>
        {questionDisplayText(props.question.question)}
        <Show when={props.question.multiSelect}>
          <span class="muted"> · {t('perm.multi')}</span>
        </Show>
      </legend>
      <Show when={props.images}>
        {(img) => <QuestionImageStrip provider={props.provider} sessionId={props.sessionId} paths={img().paths} recent={img().source === 'recent'} />}
      </Show>
      <div class="options">
        <For each={props.question.options}>
          {(o, i) => (
            <button type="button" class="option" aria-pressed={props.chosen.includes(o.label)} onClick={() => props.onToggle(o.label)}>
              <Show when={props.current}>
                <kbd class="option-num">{i() + 1}</kbd>
              </Show>
              <span class="option-text">
                <span class="option-label">{questionDisplayText(o.label)}</span>
                <Show when={o.description}>
                  <span class="option-desc">{questionDisplayText(o.description)}</span>
                </Show>
              </span>
            </button>
          )}
        </For>
        <button type="button" class="option" aria-pressed={props.other !== undefined} onClick={() => props.onToggleOther()}>
          <Show when={props.current}>
            <kbd class="option-num">{props.question.options.length + 1}</kbd>
          </Show>
          <span class="option-text">
            <span class="option-label">{t('perm.other')}</span>
          </span>
        </button>
      </div>
      <Show when={props.other !== undefined}>
        <input
          class="input"
          type="text"
          placeholder={t('perm.yourAnswer')}
          aria-label={t('perm.yourAnswer')}
          ref={(el) => queueMicrotask(() => el.focus())}
          value={props.other ?? ''}
          onInput={(e) => props.onOther(e.currentTarget.value)}
        />
      </Show>
    </fieldset>
  );
}

function QuestionPermission(props: { request: PermissionRequest; busy: boolean; respond: Respond; messages?: Message[] }) {
  const questions = () => parseQuestions(props.request.input);
  /** What the person was last shown in this turn, for questions that name no image. */
  const recent = createMemo(() => findRecentImagePaths(props.messages ?? []), [], { equals: (a, b) => a.join('\n') === b.join('\n') });
  /** Each question's images; all questions show at once, so a list equal to the one above is not repeated. */
  const images = createMemo(() => {
    const qs = questions();
    const key = (i: QuestionImages) => i.source + '\n' + i.paths.map(comparisonKey).join('\n');
    return qs.map((_, i) => {
      const own = selectQuestionImages(qs, i, recent());
      if (own.paths.length === 0) return undefined;
      return i > 0 && key(own) === key(selectQuestionImages(qs, i - 1, recent())) ? undefined : own;
    });
  });
  const [chosen, setChosen] = createSignal<Record<number, string[]>>({});
  const [others, setOthers] = createSignal<Record<number, string | undefined>>({});

  const answerOf = (i: number): string => {
    const q = questions()[i];
    const picked = q.options.map((o) => o.label).filter((l) => (chosen()[i] ?? []).includes(l));
    const other = others()[i]?.trim();
    return [...picked, ...(other ? [other] : [])].join(', ');
  };
  const ready = () => questions().length > 0 && questions().every((_, i) => answerOf(i) !== '');
  /** The question that number keys answer: the first without an answer, else the last. */
  const current = () => {
    const i = questions().findIndex((_, n) => answerOf(n) === '');
    return i >= 0 ? i : questions().length - 1;
  };

  const toggle = (i: number, label: string) => {
    const list = chosen()[i] ?? [];
    const on = list.includes(label);
    if (questions()[i].multiSelect) setChosen({ ...chosen(), [i]: on ? list.filter((l) => l !== label) : [...list, label] });
    else {
      setChosen({ ...chosen(), [i]: on ? [] : [label] });
      setOthers({ ...others(), [i]: undefined });
    }
  };
  const toggleOther = (i: number) => {
    if (others()[i] !== undefined) setOthers({ ...others(), [i]: undefined });
    else {
      setOthers({ ...others(), [i]: '' });
      if (!questions()[i].multiSelect) setChosen({ ...chosen(), [i]: [] });
    }
  };

  const submit = () => {
    if (props.busy || !ready()) return;
    const answers: Record<string, string> = {};
    questions().forEach((q, i) => (answers[q.question] = answerOf(i)));
    props.respond({ allow: true, updatedInput: { ...props.request.input, answers } });
  };
  const cancel = () => !props.busy && props.respond({ allow: false, message: t('perm.declined') });

  useCardKeys({
    enter: submit,
    escape: cancel,
    digit: (n) => {
      const i = current();
      const q = questions()[i];
      if (!q) return;
      if (n <= q.options.length) toggle(i, q.options[n - 1].label);
      else if (n === q.options.length + 1) toggleOther(i);
    },
  });

  return (
    <>
      <header class="card-head">
        <span class="card-icon">
          <Icon name="chat" />
        </span>
        <div class="card-heading">
          <span class="card-kicker">{t('perm.question')}</span>
          <span class="card-title">{t('perm.asks', { agent: providerLabel[props.request.provider] })}</span>
        </div>
      </header>
      <Index each={questions()}>
        {(q, i) => (
          <QuestionBlock
            question={q()}
            index={i}
            current={questions().length > 0 && current() === i}
            chosen={chosen()[i] ?? []}
            other={others()[i]}
            onToggle={(label) => toggle(i, label)}
            onToggleOther={() => toggleOther(i)}
            onOther={(text) => setOthers({ ...others(), [i]: text })}
            images={images()[i]}
            provider={props.request.provider}
            sessionId={props.request.sessionId}
          />
        )}
      </Index>
      <div class="card-actions">
        <button class="btn primary" disabled={props.busy || !ready()} onClick={submit}>
          {t('perm.sendAnswers')} <Kbd keys="Enter" />
        </button>
        <button class="btn" disabled={props.busy} onClick={cancel}>
          {t('common.cancel')} <Kbd keys="Esc" />
        </button>
        <span class="card-hint">
          <Kbd keys="1-9" /> {t('perm.pickHint')}
        </span>
      </div>
    </>
  );
}

function PlanPermission(props: { request: PermissionRequest; busy: boolean; respond: Respond }) {
  const [feedback, setFeedback] = createSignal('');
  const approve = () => !props.busy && props.respond({ allow: true });
  const reject = () => !props.busy && props.respond({ allow: false, message: feedback().trim() || t('perm.planRejected') });
  useCardKeys({ enter: approve, escape: reject });
  return (
    <>
      <header class="card-head">
        <span class="card-icon">
          <Icon name="list" />
        </span>
        <div class="card-heading">
          <span class="card-kicker">{t('perm.planKicker')}</span>
          <span class="card-title">{t('perm.planQuestion')}</span>
        </div>
      </header>
      {/* sanitized by DOMPurify in renderMarkdown */}
      <div class="markdown plan" innerHTML={renderMarkdown(asString(props.request.input.plan))} />
      <textarea
        class="input"
        rows={2}
        placeholder={t('perm.planCommentPh')}
        aria-label={t('perm.planCommentAria')}
        value={feedback()}
        onInput={(e) => setFeedback(e.currentTarget.value)}
      />
      <div class="card-actions">
        <button class="btn primary" disabled={props.busy} onClick={approve}>
          {t('perm.approve')} <Kbd keys="Enter" />
        </button>
        <button class="btn danger" disabled={props.busy} onClick={reject}>
          {feedback().trim() ? t('perm.rejectWith') : t('perm.reject')} <Kbd keys="Esc" />
        </button>
      </div>
    </>
  );
}

/** One open permission request, answered with the buttons (and keys) that fit its tool. */
export function PermissionCard(props: { request: PermissionRequest; messages?: Message[]; onRespond: (answer: PermissionAnswer) => Promise<void> }) {
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const respond: Respond = async (answer) => {
    setBusy(true);
    setError('');
    try {
      await props.onRespond(answer);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('perm.notSent'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section class="card" aria-label={t('perm.requestAria', { tool: props.request.toolName })}>
      <Switch fallback={<GenericPermission request={props.request} busy={busy()} respond={respond} />}>
        <Match when={props.request.toolName === 'AskUserQuestion'}>
          <QuestionPermission request={props.request} busy={busy()} respond={respond} messages={props.messages} />
        </Match>
        <Match when={props.request.toolName === 'ExitPlanMode'}>
          <PlanPermission request={props.request} busy={busy()} respond={respond} />
        </Match>
      </Switch>
      <Show when={error()}>
        <p class="card-error" role="alert">
          {error()}
        </p>
      </Show>
    </section>
  );
}

/** The oldest open request, pinned above the composer; the others wait their turn. */
export function PermissionDock(props: { requests: PermissionRequest[]; messages?: Message[]; active?: boolean; onRespond: (request: PermissionRequest, answer: PermissionAnswer) => Promise<void> }) {
  return (
    <DockActive.Provider value={() => props.active !== false}>
    <Show when={props.requests[0]} keyed>
      {(first) => (
        <div class="dock-card">
          <PermissionCard request={first} messages={props.messages} onRespond={(a) => props.onRespond(first, a)} />
          <Show when={props.requests.length > 1}>
            <p class="dock-more">
              {t('perm.queued', { count: props.requests.length - 1 })}
            </p>
          </Show>
        </div>
      )}
    </Show>
    </DockActive.Provider>
  );
}
