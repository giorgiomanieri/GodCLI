import { createEffect, createMemo, createResource, createSignal, For, on, onMount, Show } from 'solid-js';

import { CloudMark } from '@/CloudMark';
import { agentFor, installed, loadAgents } from '@/agents';
import { loadProjects, projects } from '@/catalog';
import { openAgents } from '@/dialogs';
import { canReveal } from '@/FileTree';
import { crumbs, listFolder, makeFolder, pickFolder, type FolderList } from '@/folders';
import { ago, errorText, folderName } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { openExternal } from '@/remote';
import { changeFolder, chooseAgent, chooseFolder, lastFolder, sidebarHidden, toggleSidebar } from '@/store';
import { tabByKey } from '@/tabs';
import { PROVIDERS, providerLabel, type Provider } from '@/types';

/**
 * The "new session" page, in the tab itself: first the folder (recent ones, cloud services,
 * drives, Windows' own chooser, or browsing with a breadcrumb and a new-folder button), then a
 * card per agent; a click on a card starts the chat with it.
 */
export function AgentChoice(props: { tabKey: string; active: boolean }) {
  const cwd = () => tabByKey(props.tabKey)?.session.cwd ?? '';
  return (
    <section class="session agent-choice" classList={{ hidden: !props.active }} aria-hidden={!props.active}>
      <Show when={sidebarHidden()}>
        <button class="icon-btn home-menu" onClick={toggleSidebar} aria-label={t('header.showSidebar')} title={t('header.showSidebarTitle')}>
          <Icon name="menu" size={18} />
        </button>
      </Show>
      <div class="home-inner">
        <ol class="np-steps" aria-label={t('common.newSession')}>
          <li classList={{ on: !cwd(), done: !!cwd() }}>1 · {t('np.stepFolder')}</li>
          <li classList={{ on: !!cwd() }}>2 · {t('np.stepAgent')}</li>
        </ol>
        <Show when={cwd()} keyed fallback={<FolderStep tabKey={props.tabKey} active={props.active} />}>
          {(dir) => <AgentStep tabKey={props.tabKey} cwd={dir} />}
        </Show>
      </div>
    </section>
  );
}

function AgentStep(props: { tabKey: string; cwd: string }) {
  onMount(() => void loadAgents());
  const [info] = createResource(() => props.cwd, (p) => listFolder(p).catch(() => undefined));
  // A missing Claude Code or Codex opens Agenti, whose button installs it; another CLI opens its official page.
  const installable = (p: Provider) => p === 'claude' || p === 'codex';
  const start = (p: Provider) => {
    const url = agentFor(p)?.installUrl;
    if (!installed(p) && installable(p)) openAgents();
    else if (!installed(p) && url) openExternal(url);
    else chooseAgent(props.tabKey, p);
  };
  return (
    <>
      <div class="new-hero">
        <h2>{t('chat.newIn', { folder: folderName(props.cwd) })}</h2>
        <p class="muted mono" title={props.cwd}>
          {props.cwd}
          <Show when={info()?.branch}>{(b) => <span class="np-branch"><Icon name="branch" size={12} /> {b()}</span>}</Show>
        </p>
        <button type="button" class="link-btn" onClick={() => changeFolder(props.tabKey)}>
          {t('np.changeFolder')}
        </button>
        <p>{t('sidebar.choose.hint')}</p>
      </div>
      <div class="home-actions" role="group" aria-label={t('sidebar.choose.hint')}>
        <For each={PROVIDERS}>
          {(p) => (
            <button class={'start-card ' + p} classList={{ 'more-missing': !installed(p) }} onClick={() => start(p)}>
              <span class="start-icon">
                <Icon name={installed(p) ? 'plus' : 'download'} size={18} />
              </span>
              <span class="start-text">
                <strong>{providerLabel[p]}</strong>
                <small>{installed(p) ? t('sidebar.choose.start') : installable(p) ? t('agents.install') : t('more.notInstalledOpen')}</small>
              </span>
            </button>
          )}
        </For>
      </div>
    </>
  );
}

function FolderStep(props: { tabKey: string; active: boolean }) {
  const [query, setQuery] = createSignal('');
  /** The folder being browsed; undefined on the overview. */
  const [browse, setBrowse] = createSignal<string>();
  const [error, setError] = createSignal('');
  const [base] = createResource(() => listFolder().catch(() => undefined));
  onMount(() => void loadProjects());
  let search!: HTMLInputElement;
  createEffect(on(() => props.active, (a) => a && !browse() && queueMicrotask(() => search?.focus())));

  const last = lastFolder();
  const recent = createMemo(() => {
    const q = query().trim().toLowerCase();
    const list = (projects() ?? []).slice().sort((a, b) => (a.path === last ? -1 : b.path === last ? 1 : (b.lastActivity ?? '').localeCompare(a.lastActivity ?? '')));
    const hit = q ? list.filter((p) => p.name.toLowerCase().includes(q) || p.path.toLowerCase().includes(q)) : list;
    return hit.slice(0, q ? 24 : 9);
  });
  const use = (path: string) => chooseFolder(props.tabKey, path);
  const windows = async () => {
    setError('');
    try {
      const p = await pickFolder(browse() || last || base()?.home || '');
      if (p) use(p);
    } catch (e) {
      setError(t('np.failed', { message: errorText(e) }));
    }
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key !== 'Enter' || e.isComposing) return;
    const first = recent()[0];
    if (first) {
      e.preventDefault();
      use(first.path);
    }
  };

  return (
    <Show when={browse()} keyed fallback={
      <>
        <div class="new-hero">
          <h2>{t('np.folderTitle')}</h2>
          <p>{t('np.folderHint')}</p>
        </div>
        <div class="np-tools">
          <label class="np-search">
            <Icon name="search" size={15} />
            <input ref={search} type="search" value={query()} placeholder={t('np.search')} aria-label={t('np.search')} onInput={(e) => setQuery(e.currentTarget.value)} onKeyDown={onKey} />
          </label>
          <Show when={canReveal()}>
            <button type="button" class="btn" onClick={() => void windows()} title={t('np.pickWindowsHint')}>
              <Icon name="folder" size={15} /> {t('np.pickWindows')}
            </button>
          </Show>
          <button type="button" class="btn" onClick={() => setBrowse(base()?.home || last || '/')}>
            <Icon name="search" size={15} /> {t('np.browse')}
          </button>
        </div>
        <Show when={error()}>
          <p class="menu-note error" role="alert">{error()}</p>
        </Show>
        <h3 class="np-section">{t('np.recent')}</h3>
        <Show when={recent().length} fallback={<p class="muted">{t('np.noRecent')}</p>}>
          <div class="np-grid">
            <For each={recent()}>
              {(p, i) => (
                <button type="button" class="np-card" classList={{ last: p.path === last, first: i() === 0 && !!query().trim() }} onClick={() => use(p.path)} title={p.path}>
                  <Icon name="folder" size={18} />
                  <span class="np-card-text">
                    <strong>
                      {p.name}
                      <CloudMark path={p.path} />
                    </strong>
                    <small class="mono">{p.path}</small>
                    <small>{p.path === last ? t('np.last') : p.lastActivity ? ago(p.lastActivity) : ''}</small>
                  </span>
                </button>
              )}
            </For>
          </div>
          <p class="muted np-hint">{t('np.enterHint')}</p>
        </Show>
        <Show when={base()?.clouds?.length}>
          <h3 class="np-section">{t('cloud.services')}</h3>
          <div class="np-grid">
            <For each={base()?.clouds}>
              {(c) => (
                <button type="button" class={'np-card cloud ' + c.kind} onClick={() => setBrowse(c.path)} title={c.path}>
                  <Icon name="cloud" size={18} />
                  <span class="np-card-text">
                    <strong>{c.name}</strong>
                    <small class="mono">{c.path}</small>
                  </span>
                </button>
              )}
            </For>
          </div>
        </Show>
        <Show when={base()?.roots?.length}>
          <h3 class="np-section">{t('palette.drives')}</h3>
          <div class="np-grid small">
            <For each={base()?.roots}>
              {(r) => (
                <button type="button" class="np-card" onClick={() => setBrowse(r.path)} title={r.path}>
                  <Icon name="folder" size={18} />
                  <span class="np-card-text">
                    <strong>{r.name}</strong>
                  </span>
                </button>
              )}
            </For>
          </div>
        </Show>
      </>
    }>
      {(dir) => <Browser dir={dir} onOpen={setBrowse} onBack={() => setBrowse(undefined)} onUse={use} onWindows={canReveal() ? () => void windows() : undefined} error={error()} />}
    </Show>
  );
}

function Browser(props: { dir: string; onOpen: (p: string) => void; onBack: () => void; onUse: (p: string) => void; onWindows?: () => void; error: string }) {
  const [list, setList] = createSignal<FolderList>();
  const [failed, setFailed] = createSignal('');
  const [filter, setFilter] = createSignal('');
  const [naming, setNaming] = createSignal(false);
  const [name, setName] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const load = () =>
    listFolder(props.dir).then(
      (l) => (setList(l), setFailed('')),
      (e) => setFailed(errorText(e)),
    );
  onMount(() => void load());
  const dirs = () => {
    const q = filter().trim().toLowerCase();
    const all = list()?.dirs ?? [];
    return q ? all.filter((d) => d.name.toLowerCase().includes(q)) : all;
  };
  const create = async () => {
    const n = name().trim();
    if (!n || busy()) return;
    setBusy(true);
    try {
      const made = await makeFolder(props.dir, n);
      setNaming(false);
      setName('');
      props.onOpen(made.path);
    } catch (e) {
      setFailed(t('np.failed', { message: errorText(e) }));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="np-browser">
      <div class="np-browser-head">
        <button type="button" class="link-btn" onClick={props.onBack}>
          ← {t('np.back')}
        </button>
        <nav class="np-crumbs" aria-label={t('np.where')}>
          <For each={crumbs(props.dir)}>
            {(c, i) => (
              <>
                <Show when={i() > 0}>
                  <span class="np-crumb-sep" aria-hidden="true">›</span>
                </Show>
                <button type="button" class="np-crumb" aria-current={c.path === props.dir ? 'page' : undefined} onClick={() => props.onOpen(c.path)}>
                  {c.name}
                </button>
              </>
            )}
          </For>
          <Show when={list()?.branch}>{(b) => <span class="np-branch"><Icon name="branch" size={12} /> {b()}</span>}</Show>
        </nav>
      </div>
      <div class="np-tools">
        <button type="button" class="btn primary" onClick={() => props.onUse(props.dir)}>
          <Icon name="check" size={15} /> {t('np.useThis')}
        </button>
        <button type="button" class="btn" onClick={() => setNaming(!naming())} aria-expanded={naming()}>
          <Icon name="plus" size={15} /> {t('np.newFolder')}
        </button>
        <Show when={props.onWindows}>
          {(w) => (
            <button type="button" class="btn" onClick={w()} title={t('np.pickWindowsHint')}>
              <Icon name="folder" size={15} /> {t('np.pickWindows')}
            </button>
          )}
        </Show>
        <label class="np-search">
          <Icon name="search" size={15} />
          <input type="search" value={filter()} placeholder={t('np.filter')} aria-label={t('np.filter')} onInput={(e) => setFilter(e.currentTarget.value)} />
        </label>
      </div>
      <Show when={naming()}>
        <form class="np-new" onSubmit={(e) => (e.preventDefault(), void create())}>
          <input autofocus value={name()} placeholder={t('np.newFolderName')} aria-label={t('np.newFolderName')} onInput={(e) => setName(e.currentTarget.value)} />
          <button type="submit" class="btn primary" disabled={!name().trim() || busy()}>
            {t('np.create')}
          </button>
          <button type="button" class="btn" onClick={() => setNaming(false)}>
            {t('common.cancel')}
          </button>
        </form>
      </Show>
      <Show when={failed() || props.error}>
        <p class="menu-note error" role="alert">{failed() || props.error}</p>
      </Show>
      <Show when={list()} fallback={<p class="muted">{t('common.loading')}</p>}>
        <Show when={dirs().length} fallback={<p class="muted">{t('np.empty')}</p>}>
          <ul class="np-list">
            <For each={dirs()}>
              {(d) => (
                <li>
                  <button type="button" class="np-row" onClick={() => props.onOpen(d.path)} onDblClick={() => props.onUse(d.path)} title={d.path}>
                    <Icon name="folder" size={16} />
                    <span class="grow">{d.name}</span>
                    <Icon name="chevron" size={13} class="np-row-chev" />
                  </button>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </Show>
    </div>
  );
}
