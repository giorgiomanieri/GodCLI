/** Strings of the extras block (scheduled and queued messages, side questions, voice, work queue, API keys, more agents). Every language has exactly the keys of `it`. */
export const it = {} as const;

type D = Record<keyof typeof it, string>;

export const en: D = {};
export const fr: D = {};
export const es: D = {};
export const de: D = {};
