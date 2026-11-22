import { useCallback } from "react";
import { create } from "zustand";
import { en } from "./en";
import { type TranslationKey, zhHans } from "./zh-Hans";

export type Locale = "zh-Hans" | "en";

const LOCALE_STORAGE_KEY = "mokki:locale";

const dictionaries: Record<Locale, Record<TranslationKey, string>> = {
  "zh-Hans": zhHans,
  en,
};

export function normalizeLocale(input: unknown): Locale {
  if (typeof input === "string") {
    const lower = input.trim().toLowerCase().replaceAll("_", "-");
    if (lower === "zh" || lower.startsWith("zh-")) return "zh-Hans";
    if (lower === "en" || lower.startsWith("en-")) return "en";
  }
  return "zh-Hans";
}

function detectInitialLocale(): Locale {
  try {
    const stored = localStorage.getItem(LOCALE_STORAGE_KEY);
    if (stored) return normalizeLocale(stored);
  } catch {
    // Ignore storage errors
  }
  if (typeof navigator !== "undefined" && navigator.language) {
    return normalizeLocale(navigator.language);
  }
  return "zh-Hans";
}

function applyLocaleToDom(locale: Locale): void {
  if (typeof document !== "undefined") {
    document.documentElement.lang = locale;
  }
}

interface LocaleState {
  locale: Locale;
  setLocale: (locale: Locale) => void;
}

const initialLocale = detectInitialLocale();
applyLocaleToDom(initialLocale);

export const useLocaleStore = create<LocaleState>((set) => ({
  locale: initialLocale,
  setLocale: (locale) => {
    const normalized = normalizeLocale(locale);
    applyLocaleToDom(normalized);
    try {
      localStorage.setItem(LOCALE_STORAGE_KEY, normalized);
    } catch {
      // Ignore storage errors
    }
    set({ locale: normalized });
  },
}));

export function translate(
  locale: Locale,
  key: TranslationKey,
  params?: Record<string, string | number>,
): string {
  const template = dictionaries[locale][key] ?? dictionaries["zh-Hans"][key] ?? key;
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (_, token: string) =>
    params[token] !== undefined ? String(params[token]) : `{${token}}`,
  );
}

export function useT() {
  const locale = useLocaleStore((s) => s.locale);
  return useCallback(
    (key: TranslationKey, params?: Record<string, string | number>) => translate(locale, key, params),
    [locale],
  );
}

export type { TranslationKey };
