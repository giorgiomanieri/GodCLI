/* Paints GodCLI's theme before the interface loads, from the copy src/settings.ts keeps. No dependencies. */
(function () {
  var a = {};
  try {
    a = JSON.parse(localStorage.getItem('godcli.appearance') || '{}') || {};
  } catch (e) {
    a = {};
  }
  var root = document.documentElement;
  var dark = a.theme === 'dark' || (a.theme !== 'light' && window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
  root.setAttribute('data-scheme', dark ? 'dark' : 'light');
  root.setAttribute('data-palette', /^(violet|ivory|graphite|sage|night)$/.test(a.palette) ? a.palette : 'violet');
  root.setAttribute('data-chat-width', /^(narrow|normal|wide)$/.test(a.chatWidth) ? a.chatWidth : 'normal');
  var size = Number(a.textSize);
  root.style.fontSize = ((size >= 13 && size <= 18 ? size : 14) / 14) * 100 + '%';
  if (/^#[0-9a-f]{6}$/i.test(a.accent)) {
    root.setAttribute('data-accent', 'custom');
    root.style.setProperty('--accent-custom', a.accent);
    root.style.setProperty('--accent-custom-text', a.accentText || '#ffffff');
  }
})();
