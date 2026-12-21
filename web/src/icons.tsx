import { createUniqueId, type JSX } from 'solid-js';

export type IconName =
  | 'plus' | 'search' | 'folder' | 'cloud' | 'chevron' | 'terminal' | 'chat' | 'edit' | 'file' | 'globe' | 'list' | 'bot'
  | 'tool' | 'stop' | 'send' | 'menu' | 'close' | 'keyboard' | 'logout' | 'sparkle' | 'alert' | 'command'
  | 'sidebar' | 'arrowDown' | 'refresh' | 'home' | 'check' | 'settings' | 'more' | 'image' | 'paperclip' | 'swap'
  | 'eraser' | 'link' | 'arrowLeft' | 'panel' | 'download' | 'phone' | 'bell' | 'copy' | 'pin' | 'archive' | 'trash'
  | 'palette' | 'info' | 'monitor'
  | 'star' | 'nest' | 'checkSquare' | 'gauge'
  | 'sort' | 'clock' | 'sortAZ'
  | 'shield'
  | 'branch' | 'cpu' | 'pick' | 'note' | 'external';

const shapes: Record<IconName, () => JSX.Element> = {
  plus: () => <path d="M12 5v14M5 12h14" />,
  external: () => <path d="M13.5 4.5h6v6M19.5 4.5l-8 8M17 13.5v5a1 1 0 0 1-1 1H5.5a1 1 0 0 1-1-1V8a1 1 0 0 1 1-1h5" />,
  note: () => (
    <>
      <path d="M5 4.5h14v11h-8l-4.5 4v-4H5z" />
      <path d="M8.5 8.5h7M8.5 11.5h4.5" />
    </>
  ),
  pick: () => <path d="M5.5 4.5 18 10l-5.4 1.7L10.4 17zM13 12.5l4.5 4.5" />,
  palette: () => (
    <>
      <path d="M12 3.5a8.5 8.5 0 0 0 0 17c1.2 0 1.8-.8 1.8-1.7 0-1.1-.9-1.5-.9-2.5 0-.9.7-1.6 1.6-1.6h2.1a3.9 3.9 0 0 0 3.9-3.9c0-4-3.8-7.3-8.5-7.3z" />
      <path d="M7.8 11.5h.01M10 7.6h.01M14.3 7.6h.01M16.6 11h.01" stroke-width="2.6" />
    </>
  ),
  info: () => (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 11v5.5M12 7.8h.01" />
    </>
  ),
  monitor: () => (
    <>
      <rect x="3.5" y="4.5" width="17" height="11.5" rx="2" />
      <path d="M9 20h6M12 16v4" />
    </>
  ),
  search: () => (
    <>
      <circle cx="11" cy="11" r="6.5" />
      <path d="m20 20-4.2-4.2" />
    </>
  ),
  folder: () => <path d="M3.5 7.5a2 2 0 0 1 2-2h3.6l2 2h7.4a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />,
  chevron: () => <path d="m9 6 6 6-6 6" />,
  terminal: () => (
    <>
      <rect x="3" y="4.5" width="18" height="15" rx="2.5" />
      <path d="m7.5 9.5 3 2.5-3 2.5M13 15h4" />
    </>
  ),
  chat: () => <path d="M5 5.5h14A1.5 1.5 0 0 1 20.5 7v8.5A1.5 1.5 0 0 1 19 17h-8l-4.5 3.5V17H5a1.5 1.5 0 0 1-1.5-1.5V7A1.5 1.5 0 0 1 5 5.5z" />,
  edit: () => <path d="M4 20h4L19 9a2.1 2.1 0 0 0-3-3L5 17zM14.5 7.5l3 3" />,
  file: () => (
    <>
      <path d="M7 3.5h6.5l5 5V19a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5z" />
      <path d="M13 3.5V9h5.5" />
    </>
  ),
  cloud: () => <path d="M7 18.5h10.5a4 4 0 0 0 .6-7.95A6 6 0 0 0 6.6 9.1 4.75 4.75 0 0 0 7 18.5z" />,
  globe: () => (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M3.5 12h17M12 3.5c2.4 2.6 3.5 5.4 3.5 8.5s-1.1 5.9-3.5 8.5c-2.4-2.6-3.5-5.4-3.5-8.5s1.1-5.9 3.5-8.5z" />
    </>
  ),
  list: () => <path d="M9 6.5h11M9 12h11M9 17.5h11M4.5 6.5h.01M4.5 12h.01M4.5 17.5h.01" />,
  bot: () => (
    <>
      <rect x="4.5" y="8" width="15" height="11" rx="3" />
      <path d="M12 4.5V8M9.5 13h.01M14.5 13h.01" />
    </>
  ),
  tool: () => <path d="M14.7 6.3a4 4 0 0 0 5 5l-8.9 8.9a2.1 2.1 0 0 1-3-3zM14.7 6.3 17.5 3.5" />,
  stop: () => <rect x="7" y="7" width="10" height="10" rx="1.5" fill="currentColor" stroke="none" />,
  send: () => <path d="M12 19V5M6 11l6-6 6 6" />,
  menu: () => <path d="M4 7h16M4 12h16M4 17h16" />,
  close: () => <path d="M6 6l12 12M18 6 6 18" />,
  keyboard: () => (
    <>
      <rect x="3" y="6" width="18" height="12" rx="2" />
      <path d="M7 10h.01M11 10h.01M15 10h.01M7 14h10" />
    </>
  ),
  logout: () => <path d="M14 4.5h3.5A1.5 1.5 0 0 1 19 6v12a1.5 1.5 0 0 1-1.5 1.5H14M10 16l-4-4 4-4M6 12h9" />,
  sparkle: () => <path d="M12 4l1.8 4.7 4.7 1.8-4.7 1.8L12 17l-1.8-4.7-4.7-1.8 4.7-1.8z" />,
  alert: () => (
    <>
      <path d="M12 4 21 19.5H3z" />
      <path d="M12 10v4M12 17h.01" />
    </>
  ),
  command: () => (
    <path d="M9 9V6.5A2.5 2.5 0 1 0 6.5 9H9zm0 0h6m-6 0v6m6-6V6.5A2.5 2.5 0 1 1 17.5 9H15zm0 0v6m0 0H9m6 0v2.5a2.5 2.5 0 1 0 2.5-2.5H15zm-6 0v2.5A2.5 2.5 0 1 1 6.5 15H9z" />
  ),
  sidebar: () => (
    <>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
      <path d="M9.5 4.5v15" />
    </>
  ),
  arrowDown: () => <path d="M12 5v14M6 13l6 6 6-6" />,
  refresh: () => <path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3M19.5 4.5v4h-4" />,
  home: () => <path d="M4 11 12 4.5l8 6.5V19a1 1 0 0 1-1 1h-4.5v-5h-5v5H5a1 1 0 0 1-1-1z" />,
  check: () => <path d="m5 12.5 4.5 4.5L19 7.5" />,
  settings: () => (
    <>
      <path d="M10.3 3.6a1.7 1.7 0 0 1 3.4 0l.2 1.2a7.2 7.2 0 0 1 1.9 1.1l1.1-.5a1.7 1.7 0 0 1 2.2.7 1.7 1.7 0 0 1-.5 2.2l-1 .7a7.3 7.3 0 0 1 0 2.2l1 .7a1.7 1.7 0 0 1 .5 2.2 1.7 1.7 0 0 1-2.2.7l-1.1-.5a7.2 7.2 0 0 1-1.9 1.1l-.2 1.2a1.7 1.7 0 0 1-3.4 0l-.2-1.2a7.2 7.2 0 0 1-1.9-1.1l-1.1.5a1.7 1.7 0 0 1-2.2-.7 1.7 1.7 0 0 1 .5-2.2l1-.7a7.3 7.3 0 0 1 0-2.2l-1-.7a1.7 1.7 0 0 1-.5-2.2 1.7 1.7 0 0 1 2.2-.7l1.1.5a7.2 7.2 0 0 1 1.9-1.1z" />
      <circle cx="12" cy="12" r="2.8" />
    </>
  ),
  more: () => <path d="M6 12h.01M12 12h.01M18 12h.01" stroke-width="3" />,
  image: () => (
    <>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
      <circle cx="9" cy="10" r="1.6" />
      <path d="m20.5 16-5-5-8.5 8.5" />
    </>
  ),
  paperclip: () => <path d="m20 11.5-7.8 7.8a5 5 0 0 1-7.1-7.1l8.5-8.5a3.3 3.3 0 0 1 4.7 4.7l-8.5 8.5a1.7 1.7 0 0 1-2.4-2.4L15 6.9" />,
  swap: () => <path d="M7 4.5 3.5 8 7 11.5M3.5 8h13M17 12.5l3.5 3.5-3.5 3.5M20.5 16h-13" />,
  eraser: () => <path d="m8.5 19.5-4-4a1.5 1.5 0 0 1 0-2.1l9-9a1.5 1.5 0 0 1 2.1 0l4 4a1.5 1.5 0 0 1 0 2.1l-8 9zM8.5 19.5H20M9 9l6 6" />,
  link: () => <path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" />,
  arrowLeft: () => <path d="M19 12H5M11 6l-6 6 6 6" />,
  panel: () => (
    <>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
      <path d="M14.5 4.5v15" />
    </>
  ),
  download: () => <path d="M12 4v11M7 10.5l5 5 5-5M5 19.5h14" />,
  phone: () => (
    <>
      <rect x="6.5" y="3" width="11" height="18" rx="2.5" />
      <path d="M10.5 17.5h3" />
    </>
  ),
  bell: () => <path d="M6 16.5V11a6 6 0 0 1 12 0v5.5l1.5 2h-15zM10 20.5a2 2 0 0 0 4 0" />,
  pin: () => <path d="M9 4.5h6l-1 5.2 3 3.3H7l3-3.3zM12 13v7" />,
  archive: () => (
    <>
      <rect x="3.5" y="5" width="17" height="4" rx="1" />
      <path d="M5 9v9a1.5 1.5 0 0 0 1.5 1.5h11A1.5 1.5 0 0 0 19 18V9M10 13h4" />
    </>
  ),
  trash: () => <path d="M4.5 7h15M9.5 7V4.5h5V7M6.5 7l.8 12a1.5 1.5 0 0 0 1.5 1.4h6.4a1.5 1.5 0 0 0 1.5-1.4L17.5 7M10 11v6M14 11v6" />,
  copy: () => (
    <>
      <rect x="8.5" y="8.5" width="11" height="11" rx="2" />
      <path d="M15.5 8.5V6A1.5 1.5 0 0 0 14 4.5H6A1.5 1.5 0 0 0 4.5 6v8A1.5 1.5 0 0 0 6 15.5h2.5" />
    </>
  ),
  star: () => <path d="m12 3.8 2.5 5.1 5.6.8-4 4 .9 5.6-5-2.7-5 2.7.9-5.6-4-4 5.6-.8z" />,
  nest: () => <path d="M6 4.5v8a3 3 0 0 0 3 3h10M15.5 12l3.5 3.5-3.5 3.5" />,
  checkSquare: () => (
    <>
      <rect x="4.5" y="4.5" width="15" height="15" rx="3" />
      <path d="m8.5 12 2.5 2.5 4.5-5" />
    </>
  ),
  cpu: () => (
    <>
      <rect x="7" y="7" width="10" height="10" rx="1.5" />
      <path d="M10 10h4v4h-4zM10 3.5V7M14 3.5V7M10 17v3.5M14 17v3.5M3.5 10H7M3.5 14H7M17 10h3.5M17 14h3.5" />
    </>
  ),
  gauge: () => <path d="M4.5 17a7.5 7.5 0 1 1 15 0M12 17l3.5-4.5M12 17h.01" />,
  sort: () => <path d="M7 5v14M4 16l3 3 3-3M17 19V5M14 8l3-3 3 3" />,
  clock: () => (
    <>
      <circle cx="12" cy="12" r="7.5" />
      <path d="M12 8v4l2.5 2" />
    </>
  ),
  sortAZ: () => <path d="M4 10l2.75-6 2.75 6M4.9 8h3.7M4 14h5.5L4 20h5.5M17 5v14M14 16l3 3 3-3" />,
  shield: () => <path d="M12 3.5 5 6.2v5.3c0 4.3 2.9 7.6 7 9 4.1-1.4 7-4.7 7-9V6.2z" />,
  branch: () => (
    <>
      <circle cx="7" cy="5.5" r="2" />
      <circle cx="7" cy="18.5" r="2" />
      <circle cx="17" cy="7.5" r="2" />
      <path d="M7 7.5v9M17 9.5c0 4-4 4.5-8.5 7.5" />
    </>
  ),
};

/** A 24-unit line icon drawn in the current text colour. */
export function Icon(props: { name: IconName; size?: number; class?: string }) {
  return (
    <svg
      class={'icon ' + (props.class ?? '')}
      width={props.size ?? 16}
      height={props.size ?? 16}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="1.8"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      {shapes[props.name]()}
    </svg>
  );
}

/** The GodCLI mark: a halo over a terminal prompt, on a violet tile (docs/logo.svg). */
export function Logo(props: { size?: number }) {
  const id = createUniqueId();
  return (
    <svg class="logo" width={props.size ?? 24} height={props.size ?? 24} viewBox="0 0 512 512" aria-hidden="true">
      <defs>
        <linearGradient id={`lg-bg-${id}`} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stop-color="#7C6CFF" />
          <stop offset="1" stop-color="#4B3BD6" />
        </linearGradient>
        <linearGradient id={`lg-halo-${id}`} gradientUnits="userSpaceOnUse" x1="140" y1="0" x2="372" y2="0">
          <stop offset="0" stop-color="#FFE08A" />
          <stop offset="1" stop-color="#FFB938" />
        </linearGradient>
      </defs>
      <rect width="512" height="512" rx="116" fill={`url(#lg-bg-${id})`} />
      <ellipse cx="256" cy="132" rx="116" ry="30" fill="none" stroke={`url(#lg-halo-${id})`} stroke-width="22" />
      <path d="M142 222 L242 296 L142 370" fill="none" stroke="#fff" stroke-width="46" stroke-linecap="round" stroke-linejoin="round" />
      <path d="M282 370 H370" fill="none" stroke={`url(#lg-halo-${id})`} stroke-width="46" stroke-linecap="round" />
    </svg>
  );
}
