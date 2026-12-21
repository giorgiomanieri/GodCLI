import { createSignal, For, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { closeDialog } from '@/dialogs';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { Modal } from '@/ui';

type CtxFile = { path: string; name: string; scope: 'global' | 'project' | 'memory' | 'attached'; agent: string; exists: boolean; text: string; size: number };
type Ctx = { dir: string; memoryDir: string; files: CtxFile[] };

const SCOPES = ['project', 'memory', 'attached', 'global'] as const;
const isText = (f: CtxFile) => f.size <= 1 << 20 && !/\.(pdf|png|jpe?g|gif|webp|zip|docx?|xlsx?|pptx?)$/i.test(f.name);

/** Contesto of a project or a session: the instructions and memories the agents read in its folder. */
export function ContextDialog(props: { dir: string; title: string }) {
  const [ctx, setCtx] = createSignal<Ctx>();
  const [sel, setSel] = createSignal('');
  const [draft, setDraft] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [newNote, setNewNote] = createSignal<string>();
  let fileInput: HTMLInputElement | undefined;

  const current = () => ctx()?.files.find((f) => f.path === sel());
  const pick = (f?: CtxFile) => {
    setSel(f?.path ?? '');
    setDraft(f?.text ?? '');
    setNewNote(undefined);
  };
  const call = async (p: Promise<Ctx>, keep = sel()) => {
    setBusy(true);
    setError('');
    try {
      const c = await p;
      setCtx(c);
      pick(c.files.find((f) => f.path === keep) ?? c.files.find((f) => f.scope === 'project'));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  onMount(() => void call(api<Ctx>('/context?dir=' + encodeURIComponent(props.dir))));

  const save = () => void call(api<Ctx>('/context', { method: 'PUT', json: { dir: props.dir, path: sel(), text: draft() } }));
  const addNote = () => {
    const name = (newNote() ?? '').trim();
    if (!name) return;
    void call(api<Ctx>('/context/memory', { method: 'POST', json: { dir: props.dir, name, text: '' } }), '');
  };
  const remove = () => void call(api<Ctx>('/context?dir=' + encodeURIComponent(props.dir) + '&path=' + encodeURIComponent(sel()), { method: 'DELETE' }), '');
  const attach = async (file: File) => {
    const buf = new Uint8Array(await file.arrayBuffer());
    let bin = '';
    for (let i = 0; i < buf.length; i += 0x8000) bin += String.fromCharCode(...buf.subarray(i, i + 0x8000));
    await call(api<Ctx>('/context/attach', { method: 'POST', json: { dir: props.dir, name: file.name, data: btoa(bin) } }));
  };
  const dirty = () => !!current() && draft() !== current()!.text;

  return (
    <Modal label={t('ctx.title')} class="dialog context-dialog" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon"><Icon name="file" size={18} /></span>
        <div class="grow">
          <h2>{t('ctx.title')} · {props.title}</h2>
          <p class="muted mono">{props.dir}</p>
        </div>
      </header>
      <Show when={error()}>
        <div class="banner error" role="alert"><Icon name="alert" size={18} /><span class="banner-text">{error()}</span></div>
      </Show>
      <div class="ctx-body">
        <nav class="ctx-list">
          <For each={SCOPES}>
            {(scope) => (
              <section>
                <h4>{t(('ctx.scope.' + scope) as Key)}</h4>
                <For each={ctx()?.files.filter((f) => f.scope === scope)} fallback={<p class="field-hint">{t('ctx.none')}</p>}>
                  {(f) => (
                    <button type="button" class="ctx-item" classList={{ on: sel() === f.path, missing: !f.exists }} onClick={() => pick(f)} title={f.path}>
                      <span class="grow">{f.name}</span>
                      <small class="muted">{f.agent === 'both' ? '' : f.agent === 'claude' ? 'Claude' : 'Codex'}</small>
                    </button>
                  )}
                </For>
                <Show when={scope === 'memory'}>
                  <Show when={newNote() !== undefined} fallback={<button type="button" class="btn ghost small" disabled={busy()} onClick={() => setNewNote('')}><Icon name="plus" size={14} /> {t('ctx.addNote')}</button>}>
                    <form class="ctx-new" onSubmit={(e) => (e.preventDefault(), addNote())}>
                      <input class="input" autofocus placeholder={t('ctx.noteName')} value={newNote()} onInput={(e) => setNewNote(e.currentTarget.value)} />
                    </form>
                  </Show>
                </Show>
                <Show when={scope === 'attached'}>
                  <button type="button" class="btn ghost small" disabled={busy()} onClick={() => fileInput?.click()}><Icon name="paperclip" size={14} /> {t('ctx.attach')}</button>
                </Show>
              </section>
            )}
          </For>
          <input ref={fileInput} type="file" hidden onChange={(e) => { const f = e.currentTarget.files?.[0]; e.currentTarget.value = ''; if (f) void attach(f); }} />
        </nav>
        <div class="ctx-editor">
          <Show when={current()} fallback={<p class="field-hint">{t('ctx.pick')}</p>}>
            {(f) => (
              <>
                <p class="field-hint">{f().exists ? t(('ctx.hint.' + f().scope) as Key) : t('ctx.missing')}</p>
                <Show when={isText(f())} fallback={<p class="field-hint">{t('ctx.binary', { size: Math.ceil(f().size / 1024) })}</p>}>
                  <textarea class="input mono ctx-text" spellcheck={false} value={draft()} onInput={(e) => setDraft(e.currentTarget.value)} />
                </Show>
                <div class="remote-actions">
                  <Show when={f().scope === 'memory' || f().scope === 'attached'}>
                    <button type="button" class="btn danger" disabled={busy()} onClick={remove}><Icon name="trash" size={15} /> {t('ctx.delete')}</button>
                  </Show>
                  <Show when={isText(f())}>
                    <button type="button" class="btn primary" disabled={busy() || !dirty()} onClick={save}><Icon name="check" size={15} /> {f().exists ? t('ctx.save') : t('ctx.create')}</button>
                  </Show>
                </div>
              </>
            )}
          </Show>
        </div>
      </div>
    </Modal>
  );
}
