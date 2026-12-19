import { For, Show, type JSX } from 'solid-js';

import type { ModeState, PermissionMode } from '@/composerApi';
import { t } from '@/i18n';
import { Icon, type IconName } from '@/icons';
import { usePopover } from '@/popover';
import { providerLabel, type Provider } from '@/types';

/** One row of the "/" or "@" menu. */
export type SuggestItem = {
  id: string;
  label: string;
  detail?: string;
  /** A short tag on the right (the kind of command, the folder of a file). */
  hint?: string;
  /** Rows of the same group follow each other under its title. */
  group?: string;
  icon: IconName;
};

/**
 * The menu over the message box while "/" or "@" is typed. The box keeps the
 * focus: the arrows, Enter, Tab and Esc are read there (see Composer), the
 * menu only shows the rows and takes clicks.
 */
export function SuggestMenu(props: {
  id: string;
  title: string;
  items: SuggestItem[];
  active: number;
  /** A line instead of the rows: loading, nothing found, an error. */
  note?: string;
  error?: boolean;
  hint?: string;
  onPick: (index: number) => void;
  onHover: (index: number) => void;
}) {
  let list!: HTMLDivElement;
  const scrollActive = () => queueMicrotask(() => list?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }));
  return (
    <div class="cx-suggest" onMouseDown={(e) => e.preventDefault()}>
      <div class="cx-suggest-head">
        <span>{props.title}</span>
        <Show when={props.hint}>
          <span class="cx-suggest-hint">{props.hint}</span>
        </Show>
      </div>
      <Show when={!props.note} fallback={<p class={'menu-note' + (props.error ? ' error' : '')}>{props.note}</p>}>
        <div class="cx-suggest-list" role="listbox" id={props.id} aria-label={props.title} ref={list}>
          <For each={props.items}>
            {(item, i) => {
              if (i() === props.active) scrollActive();
              const head = () => item.group && (i() === 0 || props.items[i() - 1]?.group !== item.group);
              return (
                <>
                  <Show when={head()}>
                    <div class="menu-section" role="presentation">
                      {item.group}
                    </div>
                  </Show>
                  <div
                    role="option"
                    id={`${props.id}-${i()}`}
                    class="cx-option"
                    aria-selected={i() === props.active}
                    onMouseMove={() => i() !== props.active && props.onHover(i())}
                    onClick={() => props.onPick(i())}
                  >
                    <Icon name={item.icon} size={14} class="cx-option-icon" />
                    <span class="cx-option-label">{item.label}</span>
                    <Show when={item.detail}>
                      <span class="cx-option-detail">{item.detail}</span>
                    </Show>
                    <Show when={item.hint}>
                      <span class="menu-hint cx-option-hint">{item.hint}</span>
                    </Show>
                  </div>
                </>
              );
            }}
          </For>
        </div>
      </Show>
    </div>
  );
}

/** The name of a permission mode in the menu and on its button. */
export function modeName(mode: PermissionMode): string {
  switch (mode) {
    case 'auto':
      return t('extras.composer.mode.auto');
    case 'acceptEdits':
      return t('extras.composer.mode.acceptEdits');
    case 'plan':
      return t('extras.composer.mode.plan');
    case 'bypassPermissions':
      return t('extras.composer.mode.bypassPermissions');
  }
  return t('extras.composer.mode.default');
}

function modeDescription(mode: PermissionMode, provider: Provider): string {
  const codex = provider === 'codex';
  switch (mode) {
    case 'auto':
      return t('extras.composer.mode.descAuto');
    case 'acceptEdits':
      return codex ? t('extras.composer.mode.descAcceptEditsCodex') : t('extras.composer.mode.descAcceptEdits');
    case 'plan':
      return t('extras.composer.mode.descPlan');
    case 'bypassPermissions':
      return t('extras.composer.mode.descBypass');
  }
  return codex ? t('extras.composer.mode.descDefaultCodex') : t('extras.composer.mode.descDefault');
}

const modeIcon = (m: PermissionMode): IconName =>
  m === 'bypassPermissions' ? 'alert' : m === 'plan' ? 'list' : m === 'acceptEdits' ? 'edit' : m === 'auto' ? 'sparkle' : 'shield';

/**
 * The permission mode of the session's CLI (CodeCLI's ComposerPermissionMenu).
 * The CLI takes it when it starts: a running session restarts at the end of
 * its turn, a new one keeps it as the choice for new sessions.
 */
export function PermissionMenu(props: {
  provider: Provider;
  state?: ModeState;
  exists: boolean;
  onPick: (mode: PermissionMode) => void;
}) {
  const pop = usePopover();
  const mode = () => props.state?.mode ?? 'default';
  const pick = (m: PermissionMode) => {
    pop.close();
    if (m !== mode()) props.onPick(m);
  };
  return (
    <div class="picker cx-mode" ref={pop.root}>
      <button
        type="button"
        class="picker-btn cx-mode-btn"
        classList={{ danger: mode() === 'bypassPermissions', on: mode() !== 'default' }}
        ref={pop.trigger}
        aria-haspopup="menu"
        aria-expanded={pop.open()}
        aria-label={t('extras.composer.mode.trigger', { mode: modeName(mode()) })}
        title={t('extras.composer.mode.title')}
        disabled={!props.state}
        onClick={pop.toggle}
      >
        <Icon name={modeIcon(mode())} size={14} />
        <span class="picker-label cx-mode-label">{modeName(mode())}</span>
      </button>
      <Show when={pop.open() && props.state}>
        <div class="menu picker-menu cx-mode-menu" role="menu" aria-label={t('extras.composer.mode.label')} onKeyDown={pop.onKeyDown}>
          <div class="menu-section">{t('extras.composer.mode.heading', { agent: providerLabel[props.provider] })}</div>
          <For each={props.state!.modes}>
            {(m) => (
              <button
                type="button"
                role="menuitemradio"
                data-item
                class="menu-item cx-mode-item"
                classList={{ danger: m === 'bypassPermissions' }}
                aria-checked={m === mode()}
                onClick={() => pick(m)}
              >
                <Icon name="check" size={14} class="menu-check" />
                <span class="cx-mode-text">
                  <span class="cx-mode-name">{modeName(m)}</span>
                  <span class="cx-mode-desc">{modeDescription(m, props.provider)}</span>
                </span>
              </button>
            )}
          </For>
          <p class="menu-note">
            {props.exists ? t('extras.composer.mode.whenRunning') : t('extras.composer.mode.newSessions', { agent: providerLabel[props.provider] })}{' '}
            {t('extras.composer.mode.cycleHint')}
          </p>
        </div>
      </Show>
    </div>
  );
}

/**
 * Over the message box while the session's CLI runs without asking (or would
 * start so): what it does may show only in its terminal. Its button goes back
 * to the default mode (CodeCLI's BypassPermissionsNotice).
 */
export function BypassNotice(props: { state?: ModeState; onDisable: () => void }): JSX.Element {
  const runningBypass = () => props.state?.running && props.state.runningMode === 'bypassPermissions';
  const chosen = () => props.state?.mode === 'bypassPermissions';
  const offSoon = () => runningBypass() && !chosen();
  return (
    <Show when={runningBypass() || chosen()}>
      <div class="cx-bypass" role="status">
        <Icon name="alert" size={14} />
        <span>{offSoon() ? t('extras.composer.bypass.offSoon') : t('extras.composer.bypass.text')}</span>
        <Show when={!offSoon()}>
          <button type="button" class="link-btn" onClick={() => props.onDisable()}>
            {t('extras.composer.bypass.disable')}
          </button>
        </Show>
      </div>
    </Show>
  );
}
