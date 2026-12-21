import { createSignal, Match, onMount, Show, Switch } from 'solid-js';

import { t } from '@/i18n';
import { Icon, type IconName } from '@/icons';
import { Modal } from '@/ui';

type Ask =
  | { kind: 'name'; title: string; label: string; value: string; confirm: string; select?: [number, number]; done: (v: string | undefined) => void }
  | { kind: 'confirm'; title: string; text: string; confirm: string; danger?: boolean; icon?: IconName; alt?: string; done: (ok: boolean | 'alt') => void }
  | { kind: 'unsaved'; name: string; done: (v: 'save' | 'discard' | 'cancel') => void };

const [ask, setAsk] = createSignal<Ask>();

/** Asks for a name (new file, rename, new branch); undefined when cancelled. */
export function askName(o: { title: string; label: string; value?: string; confirm: string; selectStem?: boolean }): Promise<string | undefined> {
  return new Promise((resolve) => {
    const value = o.value ?? '';
    const dot = value.lastIndexOf('.');
    const select: [number, number] | undefined = o.selectStem && dot > 0 ? [0, dot] : undefined;
    setAsk({ kind: 'name', title: o.title, label: o.label, value, confirm: o.confirm, select, done: resolve });
  });
}

/** Asks to confirm an action; danger paints the button red. */
export function askConfirm(o: { title: string; text: string; confirm: string; danger?: boolean; icon?: IconName }): Promise<boolean> {
  return new Promise((resolve) => setAsk({ kind: 'confirm', ...o, done: (v) => resolve(v === true) }));
}

/** Asks between two actions: 'yes' (confirm), 'alt' (the other button), undefined when cancelled. */
export function askChoice(o: { title: string; text: string; confirm: string; alt: string; icon?: IconName }): Promise<'yes' | 'alt' | undefined> {
  return new Promise((resolve) => setAsk({ kind: 'confirm', ...o, done: (v) => resolve(v === true ? 'yes' : v === 'alt' ? 'alt' : undefined) }));
}

/** A file has unsaved changes: save, throw them away, or stay. */
export function askUnsaved(name: string): Promise<'save' | 'discard' | 'cancel'> {
  return new Promise((resolve) => setAsk({ kind: 'unsaved', name, done: resolve }));
}

function NameDialog(props: { a: Extract<Ask, { kind: 'name' }> }) {
  let input!: HTMLInputElement;
  const [value, setValue] = createSignal(props.a.value);
  const finish = (v: string | undefined) => {
    setAsk(undefined);
    props.a.done(v);
  };
  onMount(() => {
    input.focus();
    const s = props.a.select;
    if (s) input.setSelectionRange(s[0], s[1]);
    else input.select();
  });
  return (
    <Modal label={props.a.title} class="dialog" onClose={() => finish(undefined)}>
      <form
        class="dialog-body"
        onSubmit={(e) => {
          e.preventDefault();
          if (value().trim()) finish(value().trim());
        }}
      >
        <header class="dialog-head">
          <h2>{props.a.title}</h2>
        </header>
        <label class="field">
          {props.a.label}
          <input ref={input} class="input" value={value()} onInput={(e) => setValue(e.currentTarget.value)} spellcheck={false} maxLength={255} />
        </label>
        <footer class="dialog-foot">
          <button type="button" class="btn" onClick={() => finish(undefined)}>
            {t('common.cancel')}
          </button>
          <button type="submit" class="btn primary" disabled={!value().trim()}>
            {props.a.confirm}
          </button>
        </footer>
      </form>
    </Modal>
  );
}

function ConfirmDialog(props: { a: Extract<Ask, { kind: 'confirm' }> }) {
  const finish = (ok: boolean | 'alt') => {
    setAsk(undefined);
    props.a.done(ok);
  };
  return (
    <Modal label={props.a.title} class="dialog" onClose={() => finish(false)}>
      <header class="dialog-head">
        <span class="dialog-icon" classList={{ danger: !!props.a.danger }}>
          <Icon name={props.a.icon ?? (props.a.danger ? 'trash' : 'alert')} size={18} />
        </span>
        <div>
          <h2>{props.a.title}</h2>
        </div>
      </header>
      <p class="dialog-text">{props.a.text}</p>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={() => finish(false)}>
          {t('common.cancel')}
        </button>
        <Show when={props.a.alt}>
          <button type="button" class="btn" onClick={() => finish('alt')}>
            {props.a.alt}
          </button>
        </Show>
        <button type="button" class="btn" classList={{ primary: !props.a.danger, stop: !!props.a.danger }} onClick={() => finish(true)}>
          {props.a.confirm}
        </button>
      </footer>
    </Modal>
  );
}

function UnsavedDialog(props: { a: Extract<Ask, { kind: 'unsaved' }> }) {
  const finish = (v: 'save' | 'discard' | 'cancel') => {
    setAsk(undefined);
    props.a.done(v);
  };
  return (
    <Modal label={t('ws.unsavedTitle')} class="dialog" onClose={() => finish('cancel')}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="alert" size={18} />
        </span>
        <div>
          <h2>{t('ws.unsavedTitle')}</h2>
          <p class="muted">{props.a.name}</p>
        </div>
      </header>
      <p class="dialog-text">{t('ws.unsavedText')}</p>
      <footer class="dialog-foot">
        <button type="button" class="btn" onClick={() => finish('cancel')}>
          {t('common.cancel')}
        </button>
        <button type="button" class="btn danger" onClick={() => finish('discard')}>
          {t('ws.dontSave')}
        </button>
        <button type="button" class="btn primary" onClick={() => finish('save')}>
          {t('ws.save')}
        </button>
      </footer>
    </Modal>
  );
}

/** Where the workspace's questions appear; mounted once in Workspace. */
export function WorkspaceDialogHost() {
  return (
    <Show when={ask()} keyed>
      {(a) => (
        <Switch>
          <Match when={a.kind === 'name' && a}>{(n) => <NameDialog a={n()} />}</Match>
          <Match when={a.kind === 'confirm' && a}>{(c) => <ConfirmDialog a={c()} />}</Match>
          <Match when={a.kind === 'unsaved' && a}>{(u) => <UnsavedDialog a={u()} />}</Match>
        </Switch>
      )}
    </Show>
  );
}
