/** A numbered item as typed at the start of a line: indent, number, "." or ")", the space after it, and the item's text. */
const NUMBERED_ITEM = /^(\s*)(\d{1,9})([.)])(\s+)(.*)$/;
/** A bulleted item as typed at the start of a line: indent, "-", "*", "+" or "•", the space after it, and the item's text. */
const BULLET_ITEM = /^(\s*)([-*+•])(\s+)(.*)$/;

/**
 * What a new line typed at the cursor becomes inside a numbered or bulleted
 * list, or null where nothing changes. After an item it starts the next one
 * (the next number, or the same bullet) with the same indent and spacing; on
 * an item still empty it ends the list, removing the marker. Used by the
 * Composer for Shift+Enter, and for a new line typed on a phone keyboard.
 */
export function continueList(value: string, selectionStart: number, selectionEnd: number): { value: string; cursor: number } | null {
  if (selectionStart !== selectionEnd) return null;
  const lineStart = value.lastIndexOf('\n', selectionStart - 1) + 1;
  const line = value.slice(lineStart, selectionStart);

  let nextMarker: string;
  let text: string;
  const numbered = NUMBERED_ITEM.exec(line);
  const bullet = numbered ? null : BULLET_ITEM.exec(line);
  if (numbered) {
    const [, indent, number, separator, space, itemText] = numbered;
    nextMarker = `${indent}${Number(number) + 1}${separator}${space}`;
    text = itemText;
  } else if (bullet) {
    const [, indent, symbol, space, itemText] = bullet;
    // A task item ("- [ ] …", "- [x] …") goes on with an empty box.
    const box = /^\[[ xX]\](\s+)/.exec(itemText);
    nextMarker = box ? `${indent}${symbol}${space}[ ]${box[1]}` : `${indent}${symbol}${space}`;
    text = box ? itemText.slice(box[0].length) : itemText;
  } else {
    return null;
  }

  const lineEnd = value.indexOf('\n', selectionStart);
  const restOfLine = value.slice(selectionStart, lineEnd === -1 ? value.length : lineEnd);
  if (!text.trim() && !restOfLine.trim()) {
    return { value: value.slice(0, lineStart) + value.slice(selectionStart), cursor: lineStart };
  }
  const marker = `\n${nextMarker}`;
  return { value: value.slice(0, selectionStart) + marker + value.slice(selectionEnd), cursor: selectionStart + marker.length };
}
