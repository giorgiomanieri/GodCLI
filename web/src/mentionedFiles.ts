import { fullPath } from '@/fsStat';

/** Files an answer names that deserve a preview card even when no edit tool wrote them: media and PDFs. */
const MEDIA = /\.(png|jpe?g|gif|webp|bmp|svg|avif|ico|tiff?|mp4|m4v|webm|mov|ogv|mkv|avi|mp3|wav|ogg|oga|m4a|flac|pdf)$/i;
const ABS = /^([a-zA-Z]:[\\/]|\\\\|\/)/;

/** The bits of an answer that may be paths: its inline code and the targets of its links. */
function pieces(text: string): string[] {
  const out: string[] = [];
  const noFences = text.replace(/```[\s\S]*?```/g, '');
  for (const m of noFences.matchAll(/`([^`\n]{1,400})`/g)) out.push(m[1].trim());
  for (const m of noFences.matchAll(/\]\(([^)\s]{1,400})\)/g)) {
    try {
      out.push(decodeURIComponent(m[1]).trim());
    } catch {
      out.push(m[1].trim());
    }
  }
  return out.filter(Boolean);
}

/** The block a Claude answer attaches files with (internal/server/question_images_routes.go). */
const ATTACH = /(^|\n)```allegati[^\S\n]*\n([\s\S]*?)(\n```[^\S\n]*(?=\n|$)|$)/g;

/** An answer without its attachment blocks, and the files they name. A block still streaming is hidden too. */
export function attachedFiles(text: string, cwd: string): { text: string; paths: string[] } {
  const paths: string[] = [];
  const rest = text.replace(ATTACH, (_all, before: string, body: string) => {
    for (const line of body.split('\n')) {
      const p = line.trim().replace(/^[-*]\s+/, '').replace(/^[`"]|[`"]$/g, '');
      if (p) paths.push(ABS.test(p) ? p : fullPath(p, cwd));
    }
    return before;
  });
  return { text: rest.trimEnd(), paths: paths.filter(Boolean) };
}

/**
 * The full paths the media files an answer names may be at: as written when absolute, else in each
 * folder the same answer names (as `D:\\x\\tromba4` above "`Piede.png`"), then in the session's folder.
 * They are only candidates: the cards keep the ones that exist.
 */
export function mentionedMedia(text: string, cwd: string): string[] {
  if (!text) return [];
  const all = pieces(text);
  const folders = all.filter((p) => !MEDIA.test(p) && /[\\/]/.test(p) && !/^[a-z][\w+.-]*:\/\//i.test(p)).map((p) => fullPath(p, cwd)).filter(Boolean);
  const out: string[] = [];
  const add = (p: string) => p && !out.some((x) => x.toLowerCase() === p.toLowerCase()) && out.push(p);
  for (const p of all) {
    if (!MEDIA.test(p) || /^[a-z][\w+.-]*:\/\//i.test(p)) continue;
    if (ABS.test(p)) {
      add(p);
      continue;
    }
    for (const f of folders) add(fullPath(p, f));
    add(fullPath(p, cwd));
  }
  return out.slice(0, 40);
}
