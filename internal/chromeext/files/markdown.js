// A small Markdown for the agents' answers: built with DOM nodes, never as HTML, so nothing an
// answer holds can run or load here.

function inline(into, text) {
  const re = /(`+)([\s\S]+?)\1|\*\*([^*]+)\*\*|\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)|(https?:\/\/[^\s<>)\]]+)/g;
  let at = 0;
  for (const m of text.matchAll(re)) {
    into.append(text.slice(at, m.index));
    at = m.index + m[0].length;
    if (m[2]) into.append(el('code', m[2].trim()));
    else if (m[3]) into.append(el('strong', m[3]));
    else {
      const a = el('a', m[4] || m[6]);
      a.href = m[5] || m[6];
      a.target = '_blank';
      a.rel = 'noreferrer';
      into.append(a);
    }
  }
  into.append(text.slice(at));
  return into;
}

function el(tag, text, cls) {
  const e = document.createElement(tag);
  if (text) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}

function markdown(text) {
  const out = document.createDocumentFragment();
  const lines = text.replace(/\r/g, '').split('\n');
  const isItem = (l) => /^\s*([-*+]|\d+[.)])\s+/.test(l);
  const isRow = (l) => /^\s*\|.*\|\s*$/.test(l);
  for (let i = 0; i < lines.length; ) {
    const line = lines[i];
    const fence = line.match(/^\s*(`{3,}|~{3,})/);
    if (fence) {
      const body = [];
      for (i++; i < lines.length && !lines[i].trim().startsWith(fence[1]); i++) body.push(lines[i]);
      i++;
      out.append(el('pre', body.join('\n')));
    } else if (!line.trim()) i++;
    else if (/^#{1,6}\s/.test(line)) {
      out.append(inline(el('h3'), line.replace(/^#+\s+/, '')));
      i++;
    } else if (isRow(line)) {
      const table = el('table');
      for (let head = true; i < lines.length && isRow(lines[i]); i++) {
        const cells = lines[i].trim().slice(1, -1).split('|');
        if (cells.every((c) => /^\s*:?-+:?\s*$/.test(c))) continue;
        const tr = el('tr');
        for (const c of cells) tr.append(inline(el(head ? 'th' : 'td'), c.trim()));
        table.append(tr);
        head = false;
      }
      out.append(table);
    } else if (isItem(line)) {
      const list = el(/^\s*\d/.test(line) ? 'ol' : 'ul');
      if (list.tagName === 'OL') list.start = parseInt(line.trim(), 10);
      for (; i < lines.length && lines[i].trim() && (isItem(lines[i]) || /^\s+/.test(lines[i])); i++) {
        if (isItem(lines[i])) list.append(inline(el('li'), lines[i].replace(/^\s*([-*+]|\d+[.)])\s+/, '')));
        else inline(list.lastChild, ' ' + lines[i].trim());
      }
      out.append(list);
    } else {
      const p = [];
      for (; i < lines.length && lines[i].trim() && !isItem(lines[i]) && !isRow(lines[i]) && !/^\s*(`{3}|~{3}|#{1,6}\s)/.test(lines[i]); i++) p.push(lines[i]);
      out.append(inline(el('p'), p.join('\n')));
    }
  }
  return out;
}
