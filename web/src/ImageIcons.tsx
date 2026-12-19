import type { JSX } from 'solid-js';

/** Icons of the images block, drawn like those in icons.tsx (24 px grid, 1.8 stroke). */
const PATHS = {
  crop: 'M6 3v14a1 1 0 0 0 1 1h14M3 6h14a1 1 0 0 1 1 1v14',
  pen: 'M3.5 16c3-8 5-9 6.5-4s3.5 4 5.5-2 3-6 5-4',
  arrow: 'M5 19 19 5M10 5h9v9',
  rect: 'M4.5 6.5h15v11h-15z',
  hl: 'M4 20h6M14.5 4.5l5 5L10 19l-5-.5-.5-5zM12 7l5 5',
  text: 'M5 6V4.5h14V6M12 4.5v15M9 19.5h6',
  blur: 'M12 3.5c3 3.5 5.5 6.2 5.5 9a5.5 5.5 0 0 1-11 0c0-2.8 2.5-5.5 5.5-9z',
  pixel: 'M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z',
  rotateLeft: 'M4.5 12a7.5 7.5 0 1 0 2.2-5.3M4.5 4.5v4h4',
  rotateRight: 'M19.5 12a7.5 7.5 0 1 1-2.2-5.3M19.5 4.5v4h-4',
  undo: 'M9 14 4 9l5-5M4 9h10.5a5.5 5.5 0 0 1 0 11H11',
  redo: 'M15 14l5-5-5-5M20 9H9.5a5.5 5.5 0 0 0 0 11H13',
  zoomIn: 'M11 4.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13zM20 20l-4.4-4.4M11 8v6M8 11h6',
  zoomOut: 'M11 4.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13zM20 20l-4.4-4.4M8 11h6',
  fit: 'M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5',
  prev: 'm15 6-6 6 6 6',
  next: 'm9 6 6 6-6 6',
} as const;

export type ImgIconName = keyof typeof PATHS;

export function ImgIcon(props: { name: ImgIconName; size?: number }): JSX.Element {
  return (
    <svg class="icon" width={props.size ?? 18} height={props.size ?? 18} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d={PATHS[props.name]} />
    </svg>
  );
}
