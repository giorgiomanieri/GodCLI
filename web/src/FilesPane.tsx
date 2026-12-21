import { createEffect, createSignal, on, Show } from 'solid-js';

import { FileTree, canReveal, revealInExplorer } from '@/FileTree';
import { FileView, type FileViewApi } from '@/FileView';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { QuickOpen } from '@/QuickOpen';
import { SearchPanel } from '@/SearchPanel';
import { askUnsaved } from '@/WorkspaceDialogs';
import { request } from '@/workspaceState';

type Current = { path: string; goto?: { line: number; col?: number; n: number } };

/** The Files view of a session: the project's tree (or the search) and the open file. */
export function FilesPane(props: { root: string; tabKey: string; visible: boolean }) {
  const [side, setSide] = createSignal<'tree' | 'search'>('tree');
  const [current, setCurrent] = createSignal<Current>();
  const [quick, setQuick] = createSignal(false);
  const [searchFocus, setSearchFocus] = createSignal(0);
  const [error, setError] = createSignal('');
  let viewApi: FileViewApi | undefined;
  let gotoN = 0;

  /** Leaves the open file: asks first when it has unsaved changes. */
  const leave = async (): Promise<boolean> => {
    if (!viewApi?.dirty()) return true;
    const choice = await askUnsaved(current()?.path ?? '');
    if (choice === 'cancel') return false;
    if (choice === 'save') return viewApi.save();
    return true;
  };

  const open = async (path: string, line?: number, col?: number) => {
    const cur = current();
    const goto = line ? { line, col, n: ++gotoN } : undefined;
    if (cur && cur.path === path) {
      if (goto) setCurrent({ path, goto });
      return;
    }
    if (!(await leave())) return;
    viewApi = undefined;
    setCurrent({ path, goto });
  };

  const close = async () => {
    if (!(await leave())) return;
    viewApi = undefined;
    setCurrent(undefined);
  };

  createEffect(
    on(request, (r) => {
      if (!r || r.tabKey !== props.tabKey) return;
      const req = r.req;
      if (req.kind === 'open') void open(req.path, req.line, req.col);
      else if (req.kind === 'quickOpen') setQuick(true);
      else if (req.kind === 'search') {
        setSide('search');
        setSearchFocus(searchFocus() + 1);
      }
    }),
  );

  const renamed = (from: string, to: string) => {
    const cur = current();
    if (!cur) return;
    if (cur.path === from) setCurrent({ path: to });
    else if (cur.path.startsWith(from + '/')) setCurrent({ path: to + cur.path.slice(from.length) });
  };
  const deleted = (path: string) => {
    const cur = current();
    if (cur && (cur.path === path || cur.path.startsWith(path + '/'))) {
      viewApi = undefined;
      setCurrent(undefined);
    }
  };

  return (
    <div class="ws-files" classList={{ 'has-file': !!current() }}>
      <aside class="ws-side">
        <div class="seg small ws-side-switch" role="group" aria-label={t('ws.sideAria')}>
          <button type="button" aria-pressed={side() === 'tree'} onClick={() => setSide('tree')}>
            <Icon name="folder" size={13} />
            {t('ws.files')}
          </button>
          <button
            type="button"
            aria-pressed={side() === 'search'}
            onClick={() => {
              setSide('search');
              setSearchFocus(searchFocus() + 1);
            }}
            title={t('ws.searchTitle')}
          >
            <Icon name="search" size={13} />
            {t('ws.search')}
          </button>
        </div>
        <Show when={error()}>
          <div class="banner error ws-banner" role="alert">
            <Icon name="alert" size={16} />
            <span class="banner-text">{error()}</span>
            <button type="button" class="icon-btn sm" aria-label={t('common.close')} onClick={() => setError('')}>
              <Icon name="close" size={12} />
            </button>
          </div>
        </Show>
        <div class="ws-side-body" classList={{ hidden: side() !== 'tree' }}>
          <FileTree root={props.root} selected={current()?.path} onOpen={(p) => void open(p)} onRenamed={renamed} onDeleted={deleted} onError={setError} />
        </div>
        <Show when={side() === 'search'}>
          <div class="ws-side-body">
            <SearchPanel root={props.root} focus={searchFocus()} onOpen={(p, l, c) => void open(p, l, c)} />
          </div>
        </Show>
      </aside>
      <section class="ws-main">
        <Show
          when={current()?.path}
          keyed
          fallback={
            <div class="ws-placeholder ws-welcome">
              <Icon name="file" size={28} />
              <p>{t('ws.pickFile')}</p>
              <p class="muted">{t('ws.pickFileHint')}</p>
            </div>
          }
        >
          {(path) => (
            <FileView
              root={props.root}
              path={path}
              goto={current()?.path === path ? current()?.goto : undefined}
              visible={props.visible}
              onClose={() => void close()}
              onDirty={() => undefined}
              ref={(a) => (viewApi = a)}
              tabKey={props.tabKey}
              onReveal={canReveal() ? (abs) => void revealInExplorer(abs).catch((e) => setError(errorText(e))) : undefined}
            />
          )}
        </Show>
      </section>
      <Show when={quick()}>
        <QuickOpen root={props.root} onOpen={(p) => void open(p)} onClose={() => setQuick(false)} />
      </Show>
    </div>
  );
}
