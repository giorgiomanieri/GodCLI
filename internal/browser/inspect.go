package browser

import (
	"context"
	"net/http"
	"strings"
)

// Element is what the design mode picks on a page: enough for an agent to find
// the element in the sources and to see how it looks, without a screenshot.
type Element struct {
	Selector string            `json:"selector"`
	Tag      string            `json:"tag"`
	Text     string            `json:"text"`
	HTML     string            `json:"html"`
	Styles   map[string]string `json:"styles"`
	X        float64           `json:"x"`
	Y        float64           `json:"y"`
	Width    float64           `json:"width"`
	Height   float64           `json:"height"`
	URL      string            `json:"url"`
}

// MaxElementHTML bounds the HTML of a picked element (its children are cut first).
const MaxElementHTML = 4000

// inspectJS finds the element under a viewport point (inside open shadow roots
// too) and describes it: a selector unique in the page, its HTML, the computed
// styles that differ from the defaults, its box.
const inspectJS = `(() => {
const X = __X__, Y = __Y__, MAX = __MAX__;
let el = document.elementFromPoint(X, Y);
while (el && el.shadowRoot) { const inner = el.shadowRoot.elementFromPoint(X, Y); if (!inner || inner === el) break; el = inner; }
if (!el) return null;
const esc = (s) => (window.CSS && CSS.escape ? CSS.escape(s) : s.replace(/[^\w-]/g, '\\$&'));
const root = el.getRootNode();
const unique = (sel) => { try { return root.querySelectorAll(sel).length === 1; } catch (e) { return false; } };
const part = (n) => {
  if (n.id && !/^\d/.test(n.id) && unique('#' + esc(n.id))) return { s: '#' + esc(n.id), done: true };
  let s = n.localName;
  const cls = Array.from(n.classList).filter((c) => !/^(is-|has-|active|hover|focus|ng-|css-|sc-|jsx-)/.test(c) && !/\d{3,}/.test(c)).slice(0, 2);
  if (cls.length) s += '.' + cls.map(esc).join('.');
  const p = n.parentElement;
  if (p) {
    const same = Array.from(p.children).filter((c) => c.localName === n.localName);
    if (same.length > 1) s += ':nth-of-type(' + (same.indexOf(n) + 1) + ')';
  }
  return { s, done: false };
};
const parts = [];
for (let n = el; n && n.nodeType === 1; n = n.parentElement) {
  const p = part(n);
  parts.unshift(p.s);
  if (p.done || unique(parts.join(' > '))) break;
  if (n.localName === 'body' || parts.length >= 8) break;
}
const clean = (h) => h.replace(/ data-godcli-[\w-]+="[^"]*"/g, '');
let html = clean(el.outerHTML);
if (html.length > MAX) {
  const c = el.cloneNode(true);
  c.querySelectorAll('*').forEach((n) => Array.from(n.attributes).forEach((a) => a.name.startsWith('data-godcli-') && n.removeAttribute(a.name)));
  Array.from(c.attributes).forEach((a) => a.name.startsWith('data-godcli-') && c.removeAttribute(a.name));
  const kids = c.children.length;
  while (c.lastElementChild && c.outerHTML.length > MAX) c.lastElementChild.remove();
  html = c.outerHTML;
  if (c.children.length < kids) html = html.replace(/(<\/[^>]+>)$/, '<!-- ' + (kids - c.children.length) + ' more -->$1');
  if (html.length > MAX) html = html.slice(0, MAX) + '…';
}
const cs = getComputedStyle(el);
const PROPS = ['display','position','top','right','bottom','left','z-index','width','height','min-width','max-width','margin','padding','box-sizing','flex-direction','flex','align-items','justify-content','gap','grid-template-columns','color','background-color','background-image','border','border-radius','box-shadow','opacity','overflow','font-family','font-size','font-weight','line-height','letter-spacing','text-align','text-transform','text-decoration','white-space','cursor','transition','transform'];
const SKIP = new Set(['none','normal','auto','0px','static','visible','rgba(0, 0, 0, 0)','0px none rgb(0, 0, 0)','start','stretch','1','0','all 0s ease 0s','all','nowrap normal','content-box','row','0 1 auto','left']);
const styles = {};
for (const p of PROPS) { const v = cs.getPropertyValue(p); if (v && !SKIP.has(v) && !(p === 'border' && /^0px/.test(v))) styles[p] = v.length > 200 ? v.slice(0, 200) + '…' : v; }
const r = el.getBoundingClientRect();
const text = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim();
return { selector: parts.join(' > '), tag: el.localName, text: text.length > 200 ? text.slice(0, 200) + '…' : text, html, styles,
  x: Math.round(r.left), y: Math.round(r.top), width: Math.round(r.width), height: Math.round(r.height), url: location.href };
})()`

// Inspect describes the element at a point of the viewport, in CSS pixels. Nothing is clicked.
func (s *Session) Inspect(ctx context.Context, x, y float64) (Element, error) {
	if x < 0 || y < 0 || x > 10000 || y > 10000 {
		return Element{}, errf(http.StatusBadRequest, "INVALID_INPUT", "the point is outside the page")
	}
	var el *Element
	err := s.do(ctx, func(sid string) error {
		expr := strings.NewReplacer("__X__", jsonText(x), "__Y__", jsonText(y), "__MAX__", itoa(MaxElementHTML)).Replace(inspectJS)
		return s.eval(ctx, sid, expr, &el)
	})
	if err != nil {
		return Element{}, err
	}
	if el == nil {
		return Element{}, errf(http.StatusNotFound, "NO_ELEMENT", "there is no element at that point")
	}
	return *el, nil
}
