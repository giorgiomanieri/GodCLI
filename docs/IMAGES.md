# Images: editor before sending and viewer

Web interface only: no server route is new or changed. Everything runs in the browser;
nothing is sent anywhere except the saved file, which goes through the upload that
attachments already use (`POST /api/assets`, JSON-less multipart, PNG/JPEG/WebP/GIF up to 10 MB).

## Editor (`web/src/ImageEditor.tsx`, loaded on first use with a dynamic import)

- Opens when an attached image is clicked in the strip above the composer (animated GIFs
  are only shown, since the editor would flatten them).
- The image is brought to at most 4096 px on the longest side and 16 million pixels
  (`imageOps.fitSize`) before work starts; the original file is never touched.
- Tools (key): crop (C, free / 1:1 / 4:3 / 16:9, handles, Enter applies), pen (P), arrow (A),
  rectangle (R), highlighter (H), text (T), blur (B), pixelate (X); rotate left / right (Q / E);
  colours (1-9, a custom one, theme colours then fixed ones); thickness / text size slider;
  undo / redo (Ctrl+Z, Ctrl+Y or Ctrl+Shift+Z); Save (Ctrl+Enter or Ctrl+S); Esc closes
  (asks first when there are edits).
- Blur and pixelate average blocks of pixels, so the hidden detail cannot be recovered
  from the saved file. Mouse, pen and touch all work (pointer events); full screen on phones.
- Save: PNG, or JPEG on white when the PNG is over 10 MB. The attachment is replaced
  (`attachments.replace`: new upload, old thumbnail dropped from the strip). Cancel changes nothing.

## Viewer (the `image` dialog, `web/src/ImageViewer.tsx`)

Full screen. Wheel, pinch and double click / double tap zoom (double click switches fit and 100%),
drag moves, buttons and keys for zoom (+ - 0 = fit, 1 = 100%), Copy image (Clipboard API, PNG;
a message says so when the browser or a plain-http page does not allow it), Download,
Esc closes. Left / right arrows (and the side buttons) move among the images of the same message:
`openImage(src, alt, list?, index?)`.

## Texts and styles

`web/src/i18n/ext/images.ts` (prefix `images.`, five languages), `web/src/images.css`.
Pure logic (crop geometry, drawing steps, zoom maths) is in `web/src/imageOps.ts`.

## Through the tunnel

Nothing to refuse: the block adds no route.
