/** Strings of the import block (data from CodeCLI and CloudCLI). Every language has exactly the keys of `it`. */
export const it = {} as const;

type D = Record<keyof typeof it, string>;

export const en: D = {};
export const fr: D = {};
export const es: D = {};
export const de: D = {};
