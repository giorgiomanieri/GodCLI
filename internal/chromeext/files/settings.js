// The panel's settings: this tab for the agents, the sites they may use. $ and t are panel.js's.
const VERSION = '1.12.0';
{
  const ask = (m) => chrome.runtime.sendMessage(m);

  async function show() {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    const s = await ask({ type: 'state', tabId: tab?.id });
    // An older worker behind this page: the extension starts again, once per version.
    if (s.version !== VERSION && (await chrome.storage.local.get('healedFor')).healedFor !== VERSION) {
      await chrome.storage.local.set({ healedFor: VERSION });
      return chrome.runtime.reload();
    }
    $('status').textContent = !s.connected ? t('off') : s.sessions ? t('working', String(s.sessions)) : t('on');
    const web = /^https?:/.test(tab?.url || '');
    $('give').hidden = !s.connected || !web || (s.given && !s.shared);
    $('give').textContent = s.shared ? t('take') : t('give');
    $('give').onclick = () => ask({ type: s.shared ? 'take' : 'give', tabId: tab.id }).then(show);
    $('stop').hidden = !s.sessions;
    $('stop').textContent = t('stop');
    $('stop').onclick = () => ask({ type: 'stop' }).then(show);
    $('share').checked = s.share;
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

  $('gear').title = t('settings');
  $('gear').setAttribute('aria-label', t('settings'));
  $('gear').onclick = () => {
    if (pane('settings')) void show();
  };
  $('sitesTitle').textContent = t('sites');
  $('shareLabel').textContent = t('share');
  $('shareHint').textContent = t('shareHint');
  $('share').onchange = () => ask({ type: 'share', on: $('share').checked }).then(show);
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
  void ask({ type: 'connect' }).then(show);
  setInterval(() => !$('settings').hidden && void show(), 1500);
}
