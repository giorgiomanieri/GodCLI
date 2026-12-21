const $ = (id) => document.getElementById(id);
const t = (k, ...a) => chrome.i18n.getMessage(k, a);
const ask = (m) => chrome.runtime.sendMessage(m);

async function show() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  const s = await ask({ type: 'state', tabId: tab?.id });
  $('dot').classList.toggle('on', s.connected);
  $('status').textContent = !s.connected ? t('off') : s.sessions ? t('working', String(s.sessions)) : t('on');
  const web = /^https?:/.test(tab?.url || '');
  $('give').hidden = !s.connected || (!web && !s.shared) || (s.given && !s.shared);
  $('give').textContent = s.shared ? t('take') : t('give');
  $('give').onclick = () => ask({ type: s.shared ? 'take' : 'give', tabId: tab.id }).then(show);
  $('stop').hidden = !s.sessions;
  $('stop').textContent = t('stop');
  $('stop').onclick = () => ask({ type: 'stop' }).then(show);
  $('sitesTitle').hidden = !s.sites.length;
  $('sitesTitle').textContent = t('sites');
  $('sites').replaceChildren(
    ...s.sites.map((site) => {
      const li = document.createElement('li');
      const name = document.createElement('span');
      name.textContent = site;
      const b = document.createElement('button');
      b.textContent = '✕';
      b.title = t('forget', site);
      b.setAttribute('aria-label', b.title);
      b.onclick = () => ask({ type: 'forget', site }).then(show);
      li.append(name, b);
      return li;
    }),
  );
}
document.documentElement.lang = chrome.i18n.getUILanguage();
void ask({ type: 'connect' }).then(show);
setInterval(show, 1500);
