const $ = (id) => document.getElementById(id);
const t = (k, ...a) => chrome.i18n.getMessage(k, a);
const id = new URLSearchParams(location.search).get('id');
const NAMES = { claude: 'Claude', codex: 'Codex' };
document.documentElement.lang = chrome.i18n.getUILanguage();
chrome.runtime.sendMessage({ type: 'prompt', id }).then((p) => {
  if (!p?.site) return window.close();
  $('title').textContent = t('asks', NAMES[p.owner.split(' ')[0]] || t('agent'));
  $('site').textContent = p.site;
  $('hint').textContent = t('hint');
  $('always').hidden = p.strict;
  for (const v of ['no', 'always', 'once']) {
    $(v).textContent = t(v);
    // The window may open under the pointer: a click already on its way is not an answer.
    $(v).disabled = true;
    $(v).onclick = () => chrome.runtime.sendMessage({ type: 'answer', id, value: v });
  }
  setTimeout(() => ['no', 'always', 'once'].forEach((v) => ($(v).disabled = false)), 600);
});
