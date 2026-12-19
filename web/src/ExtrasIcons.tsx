import type { JSX } from 'solid-js';

/** Icons of the extras block, drawn like those in icons.tsx (24 px grid, 1.8 stroke). */
const PATHS = {
  clock: 'M12 7v5l3 2M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18Z',
  mic: 'M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3ZM5 11a7 7 0 0 0 14 0M12 18v3',
  queue: 'M4 6h16M4 12h10M4 18h7M17 14v6M14 17h6',
  ask: 'M9.1 9a3 3 0 1 1 4.2 2.7c-.8.4-1.3 1.1-1.3 2V14M12 17.5v.01M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18Z',
  key: 'M15 7a4 4 0 1 1-3.9 4.9L4 19v2h3v-2h2v-2h2l1.1-1.1A4 4 0 0 1 15 7Zm1.5 1.5v.01',
  webhook: 'M10 8a3 3 0 1 1 4.6 2.5L17 15M7 13.5a3 3 0 1 0 4.5 3.5H17M17 15a3 3 0 1 1-2.2 5',
  up: 'M12 19V5M6 11l6-6 6 6',
  down: 'M12 5v14M6 13l6 6 6-6',
  pause: 'M9 5v14M15 5v14',
  play: 'M7 5l12 7-12 7V5Z',
  speaker: 'M4 10v4h4l5 4V6L8 10H4ZM16 9a4 4 0 0 1 0 6M18.5 6.5a8 8 0 0 1 0 11',
} as const;

export type ExtrasIconName = keyof typeof PATHS;

export function ExtrasIcon(props: { name: ExtrasIconName; size?: number; class?: string }): JSX.Element {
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
      <path d={PATHS[props.name]} />
    </svg>
  );
}
