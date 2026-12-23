import { createEffect, createMemo, createSignal, For, on, onCleanup, onMount, Show } from 'solid-js';

import { agentCfg, type Skill } from '@/agentcfg';
import { api, ApiError } from '@/api';
import { useBackStep } from '@/backClose';
import { useConversation } from '@/conversationState';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { MessageList } from '@/MessageList';
import { PermissionDock } from '@/PermissionCard';
import { ScreenQuestion } from '@/ScreenQuestion';
import { openSessionById } from '@/store';
import { providerLabel, type Provider, type Session } from '@/types';

type Agent = 'claude' | 'codex';
const SCOPES = ['project', 'user', 'plugin', 'system'] as const;
/** The largest SKILL.md the server shows and saves. */
const MAX_SKILL = 256 * 1024;

/** The creator chat last used from each project folder, to take it up again. */
const STORE = 'godcli.skillchat';
function savedChats(): Record<string, string> {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(STORE) ?? '{}');
    return v && typeof v === 'object' ? (v as Record<string, string>) : {};
  } catch {
    return {};
  }
}
const keepChat = (project: string, id: string) => localStorage.setItem(STORE, JSON.stringify({ ...savedChats(), [project]: id }));

/** An agent's skills, with the project's own when GodCLI knows the folder (else `project` is ''). */
async function loadSkills(agent: Agent, project: string) {
  try {
    return { project, ...(await agentCfg.skills(agent, project || undefined)) };
  } catch (e) {
    if (!project || !(e instanceof ApiError) || !e.code.startsWith('PROJECT_')) throw e;
    return { project: '', ...(await agentCfg.skills(agent)) };
  }
}

const problem = (e: unknown) => (e instanceof ApiError && e.status === 404 && !e.code ? t('skills.localOnly') : errorText(e));
const keyOf = (s: Skill) => s.scope + '|' + (s.plugin ?? '') + '|' + s.name;

/**
 * The panel of the agents' skills beside a chat: the list, where each can be read, changed or
 * deleted, and a chat with Claude that creates a new one (internal/agentcfg/creator.go).
 */
export function SkillsPanel(props: { provider: Provider; cwd: string; active: boolean; onClose: () => void }) {
  const [agent, setAgent] = createSignal<Agent>(props.provider === 'codex' ? 'codex' : 'claude');
  const [view, setView] = createSignal<'list' | 'chat'>('list');
  const [chat, setChat] = createSignal<{ cwd: string; id: string; draft: string }>();
  const [saved, setSaved] = createSignal(savedChats()[props.cwd] ?? '');
  const [error, setError] = createSignal('');
  const [opening, setOpening] = createSignal(false);
  /** Raised when the list may have changed. */
  const [version, setVersion] = createSignal(0);

  const openChat = async (id: string, draft = '') => {
    setOpening(true);
    setError('');
    try {
      const { cwd } = await agentCfg.skillCreator(props.cwd);
      setChat({ cwd, id, draft });
      setView('chat');
    } catch (e) {
      setError(problem(e));
    } finally {
      setOpening(false);
    }
  };
  const toList = () => {
    setVersion((v) => v + 1);
    setView('list');
  };

  useBackStep(() => (props.active ? (view() === 'chat' ? toList : () => props.onClose()) : undefined));

  return (
    <aside class="side-panel skills-panel" aria-label={t('skills.title')}>
      <header class="side-panel-head">
        <Show when={view() === 'chat'}>
          <button type="button" class="icon-btn" onClick={toList} aria-label={t('skills.back')} title={t('skills.back')}>
            <Icon name="arrowLeft" size={16} />
          </button>
        </Show>
        <h2>{view() === 'chat' ? t('skills.create') : t('skills.title')}</h2>
        <Show
          when={view() === 'chat'}
          fallback={
            <>
              <div class="skills-agents" role="group">
                <For each={['claude', 'codex'] as const}>
                  {(a) => (
                    <button type="button" aria-pressed={agent() === a} onClick={() => setAgent(a)}>
                      {providerLabel[a]}
                    </button>
                  )}
                </For>
              </div>
              <Show when={saved() || chat()}>
                <button type="button" class="icon-btn" disabled={opening()} onClick={() => (chat() ? setView('chat') : void openChat(saved()))} aria-label={t('skills.resume')} title={t('skills.resume')}>
                  <Icon name="chat" size={15} />
                </button>
              </Show>
              <button type="button" class="icon-btn" disabled={opening()} onClick={() => void openChat('')} aria-label={t('skills.create')} title={t('skills.create')}>
                <Icon name="plus" size={16} />
              </button>
            </>
          }
        >
          <Show when={saved()}>
            <button type="button" class="icon-btn" onClick={() => void openSessionById('claude', saved())} aria-label={t('skills.openSession')} title={t('skills.openSession')}>
              <Icon name="external" size={15} />
            </button>
          </Show>
          <button type="button" class="icon-btn" disabled={opening()} onClick={() => void openChat('')} aria-label={t('skills.newChat')} title={t('skills.newChat')}>
            <Icon name="plus" size={16} />
          </button>
        </Show>
        <button type="button" class="icon-btn" onClick={() => props.onClose()} aria-label={t('skills.close')} title={t('skills.close')}>
          <Icon name="close" size={16} />
        </button>
      </header>
      <Show when={error()}>
        <p class="field-hint field-error skills-error" role="alert">
          {error()}
        </p>
      </Show>
      <Show when={view() === 'list'}>
        <SkillList
          agent={agent()}
          project={props.cwd}
          version={version()}
          opening={opening()}
          onEditWithClaude={(s) => void openChat('', t('skills.editDraft', { name: s.name + ', ' + providerLabel[agent()], path: s.path }))}
        />
      </Show>
      {/* Kept while the list is shown: the chat goes on, and what was typed stays. */}
      <Show when={chat()} keyed>
        {(open) => (
          <SkillChat
            cwd={open.cwd}
            project={props.cwd}
            id={open.id}
            draft={open.draft}
            active={props.active}
            shown={view() === 'chat'}
            onId={(id) => {
              keepChat(props.cwd, id);
              setSaved(id);
            }}
            onShow={(a) => {
              setAgent(a);
              toList();
            }}
          />
        )}
      </Show>
    </aside>
  );
}

function SkillList(props: {
  agent: Agent;
  project: string;
  version: number;
  opening: boolean;
  onEditWithClaude: (s: Skill) => void;
}) {
  const [data, setData] = createSignal<Awaited<ReturnType<typeof loadSkills>>>();
  const [error, setError] = createSignal('');
  const [note, setNote] = createSignal('');
  const [filter, setFilter] = createSignal('');
  /** The skill open, with its SKILL.md; `draft` while it is being edited. */
  const [open, setOpen] = createSignal<{ key: string; content: string; draft?: string }>();
  const [asking, setAsking] = createSignal('');
  const [busy, setBusy] = createSignal(false);

  let asked = 0;
  const load = async () => {
    const turn = ++asked;
    try {
      const next = await loadSkills(props.agent, props.project);
      if (turn !== asked) return;
      setData(next);
      setError('');
    } catch (e) {
      if (turn !== asked) return;
      setData(undefined);
      setError(problem(e));
    }
  };
  createEffect(
    on([() => props.agent, () => props.version], () => {
      setOpen(undefined);
      setAsking('');
      setNote('');
      void load();
    }),
  );

  const groups = createMemo(() => {
    const q = filter().trim().toLowerCase();
    const all = (data()?.skills ?? []).filter((s) => !q || (s.name + ' ' + s.description + ' ' + (s.plugin ?? '')).toLowerCase().includes(q));
    return SCOPES.map((scope) => ({ scope, skills: all.filter((s) => s.scope === scope).sort((a, b) => a.name.localeCompare(b.name)) })).filter((g) => g.skills.length);
  });
  const project = () => data()?.project || undefined;

  const toggle = async (s: Skill) => {
    setAsking('');
    setNote('');
    if (open()?.key === keyOf(s)) return setOpen(undefined);
    try {
      const r = await agentCfg.skill(props.agent, s, project());
      setOpen({ key: keyOf(s), content: r.content });
    } catch (e) {
      setError(problem(e));
    }
  };
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    setNote('');
    try {
      await f();
    } catch (e) {
      setError(problem(e));
    } finally {
      setBusy(false);
    }
  };
  const save = (s: Skill, content: string) =>
    act(async () => {
      await agentCfg.saveSkill(props.agent, s, content, project());
      await load();
      setOpen({ key: keyOf(s), content });
      setNote(t('skills.saved'));
    });
  const remove = (s: Skill) =>
    act(async () => {
      await agentCfg.deleteSkill(props.agent, s, project());
      setAsking('');
      setOpen(undefined);
      await load();
    });

  const row = (s: Skill) => {
    const mine = () => (open()?.key === keyOf(s) ? open() : undefined);
    return (
      <li class="skills-item" classList={{ open: !!mine() }}>
        <button type="button" class="skills-row" title={s.description} aria-expanded={!!mine()} onClick={() => void toggle(s)}>
          <span class="skills-name">
            {s.name}
            <Show when={s.plugin}>
              <span class="skills-plugin">{s.plugin!.split('@')[0]}</span>
            </Show>
          </span>
        </button>
        <Show when={mine()}>
          {(o) => (
            <div class="skills-detail">
              <Show when={s.description}>
                <p class="skills-desc">{s.description}</p>
              </Show>
              <Show
                when={o().draft !== undefined}
                fallback={<pre class="acfg-skill-md">{o().content}</pre>}
              >
                <textarea
                  class="input mono skills-editor"
                  aria-label={'SKILL.md ' + s.name}
                  spellcheck={false}
                  value={o().draft}
                  onInput={(e) => setOpen({ ...o(), draft: e.currentTarget.value })}
                />
              </Show>
              <div class="skills-actions">
                <Show
                  when={o().draft !== undefined}
                  fallback={
                    <Show when={s.deletable}>
                      <Show
                        when={asking() !== keyOf(s)}
                        fallback={
                          <span class="acfg-confirm" role="group">
                            <span class="acfg-confirm-q">{t(data()?.trash === 'recycle' ? 'skills.deleteTrash' : 'skills.deleteForGood', { name: s.name })}</span>
                            <button type="button" class="btn sm" onClick={() => setAsking('')}>
                              {t('common.cancel')}
                            </button>
                            <button type="button" class="btn sm danger" disabled={busy()} onClick={() => void remove(s)}>
                              {t('skills.delete')}
                            </button>
                          </span>
                        }
                      >
                        <button type="button" class="btn ghost sm" disabled={o().content.length >= MAX_SKILL} title={o().content.length >= MAX_SKILL ? t('skills.tooLarge') : undefined} onClick={() => setOpen({ ...o(), draft: o().content })}>
                          <Icon name="edit" size={14} /> {t('skills.edit')}
                        </button>
                        <button type="button" class="btn ghost sm" disabled={props.opening} onClick={() => props.onEditWithClaude(s)}>
                          <Icon name="sparkle" size={14} /> {t('skills.editWithClaude')}
                        </button>
                        <button type="button" class="btn sm ghost danger" onClick={() => setAsking(keyOf(s))}>
                          <Icon name="trash" size={14} /> {t('skills.delete')}
                        </button>
                      </Show>
                    </Show>
                  }
                >
                  <button type="button" class="btn sm primary" disabled={busy() || o().draft === o().content} onClick={() => void save(s, o().draft!)}>
                    {t('skills.save')}
                  </button>
                  <button type="button" class="btn sm" onClick={() => setOpen({ key: o().key, content: o().content })}>
                    {t('common.cancel')}
                  </button>
                </Show>
              </div>
            </div>
          )}
        </Show>
      </li>
    );
  };

  return (
    <div class="side-panel-body skills-body">
      <input class="skills-search" type="search" value={filter()} placeholder={t('skills.search')} aria-label={t('skills.search')} onInput={(e) => setFilter(e.currentTarget.value)} />
      <Show when={error()}>
        <p class="field-hint field-error" role="alert">
          {error()}
        </p>
      </Show>
      <Show when={note()}>
        <p class="field-hint" role="status">
          {note()}
        </p>
      </Show>
      <Show when={data()} fallback={<Show when={!error()}>{<span class="spinner" aria-hidden="true" />}</Show>}>
        <Show when={groups().length} fallback={<p class="muted">{t(filter() ? 'skills.noMatch' : 'skills.empty')}</p>}>
          <For each={groups()}>
            {(g) => (
              // The plugins' and the CLI's skills are many: closed unless searched.
              <details class="skills-group" open={g.scope === 'project' || g.scope === 'user' || !!filter()}>
                <summary>
                  {t(('skills.scope.' + g.scope) as Key)} <span>{g.skills.length}</span>
                </summary>
                <ul>
                  <For each={g.skills}>{row}</For>
                </ul>
              </details>
            )}
          </For>
        </Show>
      </Show>
    </div>
  );
}

/** The chat with Claude that writes a skill: what is said, the questions and requests, and a box to answer. */
function SkillChat(props: {
  cwd: string;
  project: string;
  id: string;
  draft: string;
  active: boolean;
  shown: boolean;
  onId: (id: string) => void;
  onShow: (agent: Agent) => void;
}) {
  const [id, setId] = createSignal(props.id);
  const session = createMemo<Session>(() => ({ provider: 'claude', id: id(), title: '', cwd: props.cwd, model: '', firstTimestamp: '', lastActivity: '' }));
  const c = useConversation(session, () => props.active, 'skill-creator', {
    side: true,
    onCreated: (next) => {
      setId(next);
      props.onId(next);
    },
  });
  const [text, setText] = createSignal(props.draft);
  const [sending, setSending] = createSignal(false);
  const [answering, setAnswering] = createSignal(false);
  const working = () => c.activity().state !== 'idle';

  /** The skills there before this chat, and those it added since. */
  const [added, setAdded] = createSignal<{ agent: Agent; name: string }[]>([]);
  let before: Set<string> | undefined;
  const names = async () => {
    const all: string[] = [];
    for (const agent of ['claude', 'codex'] as const) {
      const r = await loadSkills(agent, props.project).catch(() => undefined);
      for (const s of r?.skills ?? []) if (s.scope === 'user' || s.scope === 'project') all.push(agent + '|' + s.name);
    }
    return all;
  };
  onMount(async () => (before = new Set(await names())));
  createEffect(
    on(
      () => c.activity().state,
      async (now, was) => {
        if (now !== 'idle' || !was || was === 'idle' || !before) return;
        const fresh = (await names()).filter((n) => !before!.has(n));
        setAdded(fresh.map((n) => ({ agent: n.slice(0, n.indexOf('|')) as Agent, name: n.slice(n.indexOf('|') + 1) })));
      },
    ),
  );

  let scroller!: HTMLDivElement;
  let column!: HTMLDivElement;
  let box!: HTMLTextAreaElement;
  let atEnd = true;
  onMount(() => {
    // Follows the answer as it grows, unless the person scrolled up.
    const grown = new ResizeObserver(() => atEnd && (scroller.scrollTop = scroller.scrollHeight));
    grown.observe(column);
    onCleanup(() => grown.disconnect());
    box.focus();
    box.setSelectionRange(box.value.length, box.value.length);
  });

  const submit = async () => {
    const q = text().trim();
    if (!q || sending()) return;
    setSending(true);
    setText('');
    atEnd = true;
    if (!(await c.send(q))) setText((now) => now || q);
    setSending(false);
  };

  const question = () => (c.permissions().length ? undefined : c.attention());
  const answerTrust = async (qid: string, choice: 'yes' | 'no') => {
    setAnswering(true);
    try {
      await api('/chat/questions/' + qid, { method: 'POST', json: { choice } });
      c.dismissAttention();
    } catch (e) {
      c.setError(errorText(e));
    } finally {
      setAnswering(false);
    }
  };

  return (
    <div class="skills-chat" classList={{ hidden: !props.shown }}>
      <div
        class="scroller"
        ref={scroller}
        onScroll={() => (atEnd = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 40)}
      >
        <div class="column messages" ref={column}>
          <Show when={!c.messages().length && !c.pending().length}>
            <p class="field-hint">{t('skills.intro')}</p>
          </Show>
          <MessageList messages={[...c.messages(), ...c.pending()]} answered={c.answered()} cwd={props.cwd} sessionId={id()} />
          <For each={added()}>
            {(a) => (
              <div class="skills-added" role="status">
                <span>
                  {t('skills.added', { name: a.name })} <span class="muted">{providerLabel[a.agent]}</span>
                </span>
                <button type="button" class="btn sm" onClick={() => props.onShow(a.agent)}>
                  {t('skills.show')}
                </button>
              </div>
            )}
          </For>
        </div>
      </div>
      <div class="dock">
        <div class="column dock-column">
          <Show when={question()}>
            {(a) => {
              const q = () => a().question;
              return (
                <Show
                  when={q()?.kind === 'prompt'}
                  fallback={
                    <div class="banner attention" role="alert">
                      <Show
                        when={q()?.kind === 'trust'}
                        fallback={
                          <>
                            <span class="banner-text">{t('skills.needTerminal')}</span>
                            <button type="button" class="btn sm" onClick={() => void openSessionById('claude', id())}>
                              {t('skills.openSession')}
                            </button>
                          </>
                        }
                      >
                        <div class="banner-text">
                          <strong>{t('chat.trustTitle')}</strong>
                          <span>{t('chat.trustBody', { agent: providerLabel.claude, folder: (q() as { folder: string }).folder })}</span>
                        </div>
                        <button type="button" class="btn sm primary" disabled={answering()} onClick={() => void answerTrust((q() as { id: string }).id, 'yes')}>
                          {t('chat.trustYes')}
                        </button>
                        <button type="button" class="btn sm" disabled={answering()} onClick={() => void answerTrust((q() as { id: string }).id, 'no')}>
                          {t('chat.trustNo')}
                        </button>
                      </Show>
                    </div>
                  }
                >
                  <ScreenQuestion
                    id={(q() as { id: string }).id}
                    agent={providerLabel.claude}
                    prompt={(q() as unknown as { prompt: Parameters<typeof ScreenQuestion>[0]['prompt'] }).prompt}
                    onDone={() => c.dismissAttention()}
                    onError={c.setError}
                    onOpenTerminal={() => void openSessionById('claude', id())}
                  />
                </Show>
              );
            }}
          </Show>
          <Show when={c.error()}>
            <div class="banner error" role="alert">
              <span class="banner-text">{c.error()}</span>
              <button type="button" class="icon-btn" aria-label={t('chat.dismissError')} onClick={() => c.setError('')}>
                <Icon name="close" />
              </button>
            </div>
          </Show>
          <PermissionDock requests={c.permissions()} active={props.active && props.shown} onRespond={c.answer} />
          <form
            class="skills-form"
            onSubmit={(e) => {
              e.preventDefault();
              void submit();
            }}
          >
            <textarea
              class="input"
              ref={box}
              rows={2}
              value={text()}
              placeholder={t('skills.placeholder')}
              aria-label={t('skills.placeholder')}
              onInput={(e) => setText(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
                  e.preventDefault();
                  void submit();
                }
              }}
            />
            <Show
              when={working() && !text().trim()}
              fallback={
                <button type="submit" class="icon-btn skills-send" disabled={!text().trim() || sending()} aria-label={t('skills.send')} title={t('skills.send')}>
                  <Icon name="send" size={16} />
                </button>
              }
            >
              <button type="button" class="icon-btn skills-send" onClick={() => void c.stop()} aria-label={t('skills.stop')} title={t('skills.stop')}>
                <Icon name="stop" size={16} />
              </button>
            </Show>
          </form>
        </div>
      </div>
    </div>
  );
}
