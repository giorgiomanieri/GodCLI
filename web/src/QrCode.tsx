import { createMemo } from 'solid-js';
import { encode } from 'uqr';

/**
 * A QR code drawn as SVG, black on white whatever the theme, with the quiet
 * zone around it that phone cameras need.
 */
export function QrCode(props: { value: string; label: string }) {
  const qr = createMemo(() => encode(props.value, { ecc: 'M', border: 4 }));
  /** One path, a rectangle per run of dark modules in a row. */
  const path = createMemo(() => {
    let d = '';
    qr().data.forEach((row, y) => {
      for (let x = 0; x < row.length; x++) {
        if (!row[x]) continue;
        const start = x;
        while (x + 1 < row.length && row[x + 1]) x++;
        d += `M${start} ${y}h${x - start + 1}v1h-${x - start + 1}z`;
      }
    });
    return d;
  });
  return (
    <svg class="qr" viewBox={`0 0 ${qr().size} ${qr().size}`} role="img" aria-label={props.label} shape-rendering="crispEdges">
      <rect width={qr().size} height={qr().size} fill="#fff" />
      <path d={path()} fill="#000" />
    </svg>
  );
}
