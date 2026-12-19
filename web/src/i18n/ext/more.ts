/** Strings of the providers block (Cursor, OpenCode, plugins, the sessions MCP server). Every language has exactly the keys of `it`. */
import * as plugins from './morePlugins';

export const it = {
  ...plugins.it,
  'more.installPage': 'Come installarlo',
  'more.notInstalledOpen': 'Non installato: apri la pagina ufficiale',
  'more.turnError': '{agent} si è fermato con un errore: {error}',
} as const;

type D = Record<keyof typeof it, string>;

export const en: D = {
  ...plugins.en,
  'more.installPage': 'How to install it',
  'more.notInstalledOpen': 'Not installed: open the official page',
  'more.turnError': '{agent} stopped with an error: {error}',
};
export const fr: D = {
  ...plugins.fr,
  'more.installPage': 'Comment l’installer',
  'more.notInstalledOpen': 'Non installé : ouvrir la page officielle',
  'more.turnError': '{agent} s’est arrêté sur une erreur : {error}',
};
export const es: D = {
  ...plugins.es,
  'more.installPage': 'Cómo instalarlo',
  'more.notInstalledOpen': 'No instalado: abrir la página oficial',
  'more.turnError': '{agent} se detuvo con un error: {error}',
};
export const de: D = {
  ...plugins.de,
  'more.installPage': 'So wird es installiert',
  'more.notInstalledOpen': 'Nicht installiert: offizielle Seite öffnen',
  'more.turnError': '{agent} wurde mit einem Fehler beendet: {error}',
};
