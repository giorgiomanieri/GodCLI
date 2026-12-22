const VERSION = '1.2.0';
const $ = (id) => document.getElementById(id);
const t = (k, ...a) => chrome.i18n.getMessage(k, a);
const ask = (m) => chrome.runtime.sendMessage(m);

async function show() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  const s = await ask({ type: 'state', tabId: tab?.id });
  // An older worker behind this page: the extension starts again, once per version.
  if (s.version !== VERSION && (await chrome.storage.local.get('healedFor')).healedFor !== VERSION) {
    await chrome.storage.local.set({ healedFor: VERSION });
    return chrome.runtime.reload();
  }
  $('dot').classList.toggle('on', s.connected);
  $('status').textContent = !s.connected ? t('off') : s.sessions ? t('working', String(s.sessions)) : t('on');
  const web = /^https?:/.test(tab?.url || '');
  $('give').hidden = !s.connected || (!web && !s.shared) || (s.given && !s.shared);
  $('give').textContent = s.shared ? t('take') : t('give');
  $('give').onclick = () => ask({ type: s.shared ? 'take' : 'give', tabId: tab.id }).then(show);
  $('stop').hidden = !s.sessions;
  $('stop').textContent = t('stop');
  $('stop').onclick = () => ask({ type: 'stop' }).then(show);
  $('all').checked = s.all;
  $('sitesTitle').hidden = !s.sites.length;
  rows('sites', s.sites, 'forget');
  rows('askFor', s.askFor, 'dontAskFor');
}

function rows(id, sites, type) {
  // Drawn again only when it changed: the focus stays where it is.
  const key = sites.join('\n');
  if ($(id).dataset.key === key) return;
  $(id).dataset.key = key;
  $(id).replaceChildren(
    ...sites.map((site) => {
      const li = document.createElement('li');
      const name = document.createElement('span');
      name.textContent = site;
      const b = document.createElement('button');
      b.textContent = '✕';
      b.title = t('forget', site);
      b.setAttribute('aria-label', b.title);
      b.onclick = () => ask({ type, site }).then(show);
      li.append(name, b);
      return li;
    }),
  );
}

$('chat').textContent = t('openChat');
// The window is asked for beforehand: Chrome opens the panel only right at the click.
void chrome.windows.getCurrent().then((w) => ($('chat').onclick = () => chrome.sidePanel.open({ windowId: w.id }).then(() => window.close())));
$('sitesTitle').textContent = t('sites');
$('allLabel').textContent = t('all');
$('allHint').textContent = t('allHint');
$('askTitle').textContent = t('askFor');
$('askAdd').textContent = t('add');
$('askSite').placeholder = t('askExample');
$('askSite').setAttribute('aria-label', t('askFor'));
$('all').onchange = () => ask({ type: 'all', on: $('all').checked }).then(show);
$('askForm').onsubmit = (e) => {
  e.preventDefault();
  void ask({ type: 'askFor', site: $('askSite').value }).then((r) => {
    if (r.ok) $('askSite').value = '';
    return show();
  });
};
document.documentElement.lang = chrome.i18n.getUILanguage();
void ask({ type: 'connect' }).then(show);
setInterval(show, 1500);
