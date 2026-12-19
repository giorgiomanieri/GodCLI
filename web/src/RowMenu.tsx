import { createSignal, For, onMount, Show } from 'solid-js';

import { Icon, type IconName } from '@/icons';
import { usePopover } from '@/popover';

/** One line of a row menu; checked (true or false) makes it one choice of a group, ticked when chosen. */
export type MenuEntry = { icon: IconName; label: string; run: () => void; danger?: boolean; separator?: boolean; checked?: boolean };

const MENU_W = 208;

/** The menu of a row: opened by its "⋯" button (under it) or by a right click (at the pointer). */
export function createRowMenu() {
  const pop = usePopover();
  const [pos, setPos] = createSignal({ x: 0, y: 0 });
  const fromButton = (e: MouseEvent) => {
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    setPos({ x: r.right - MENU_W, y: r.bottom + 4 });
    pop.toggle();
  };
  const atPointer = (e: MouseEvent) => {
    e.preventDefault();
    setPos({ x: e.clientX, y: e.clientY });
    if (!pop.open()) pop.toggle();
  };
  return { pop, pos, fromButton, atPointer };
}
export type RowMenu = ReturnType<typeof createRowMenu>;

/** The open menu, fixed on screen so the list's scrolling does not cut it. */
export function RowMenuList(props: { menu: RowMenu; entries: MenuEntry[]; label: string }) {
  const style = () => {
    const { x, y } = props.menu.pos();
    const maxTop = window.innerHeight - props.entries.length * 34 - 24;
    return { left: Math.max(8, Math.min(x, window.innerWidth - MENU_W - 8)) + 'px', top: Math.max(8, Math.min(y, maxTop)) + 'px' };
  };
  return (
    <Show when={props.menu.pop.open()}>
      <div class="menu row-menu" role="menu" aria-label={props.label} style={style()} onKeyDown={props.menu.pop.onKeyDown}>
        <For each={props.entries}>
          {(e) => (
            <>
              <Show when={e.separator}>
                <div class="menu-sep" role="separator" />
              </Show>
              <button
                type="button"
                role={e.checked === undefined ? 'menuitem' : 'menuitemradio'}
                aria-checked={e.checked}
                data-item
                class="menu-item"
                classList={{ danger: !!e.danger }}
                onClick={() => {
                  props.menu.pop.close(false);
                  e.run();
                }}
              >
                <Icon name={e.icon} size={15} />
                <span class="grow">{e.label}</span>
                <Show when={e.checked}>
                  <Icon name="check" size={14} class="menu-check" />
                </Show>
              </button>
            </>
          )}
        </For>
      </div>
    </Show>
  );
}

/** A field that renames in place: Enter saves, Esc cancels, leaving the field saves. */
export function InlineEdit(props: { value: string; label: string; class?: string; onCommit: (value: string) => void; onCancel: () => void }) {
  let input!: HTMLInputElement;
  let done = false;
  onMount(() => {
    input.focus();
    input.select();
  });
  const finish = (save: boolean) => {
    if (done) return;
    done = true;
    if (save) props.onCommit(input.value);
    else props.onCancel();
  };
  return (
    <input
      ref={input}
      type="text"
      class={'inline-edit ' + (props.class ?? '')}
      value={props.value}
      maxLength={200}
      aria-label={props.label}
      spellcheck={false}
      onClick={(e) => e.stopPropagation()}
      onDblClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          e.stopPropagation();
          finish(true);
        } else if (e.key === 'Escape') {
          e.preventDefault();
          e.stopPropagation();
          finish(false);
        }
      }}
      onBlur={() => finish(true)}
    />
  );
}
