export type AppearancePreference = "system" | "light" | "dark";
export type ResolvedAppearance = "light" | "dark";
export type MaterialPreference = "glass" | "solid";
export type PaletteId = "mokki" | "forest" | "ocean" | "sakura" | "sunset" | "lavender" | "midnight";

export interface ThemePreferences {
  appearance: AppearancePreference;
  material: MaterialPreference;
  palette: PaletteId;
}

export const THEME_STORAGE_KEY = "mokki:theme";

export const VALID_APPEARANCES: readonly AppearancePreference[] = ["system", "light", "dark"] as const;
export const VALID_MATERIALS: readonly MaterialPreference[] = ["glass", "solid"] as const;
export const VALID_PALETTES: readonly PaletteId[] = [
  "mokki",
  "forest",
  "ocean",
  "sakura",
  "sunset",
  "lavender",
  "midnight",
] as const;

export const DEFAULT_THEME_PREFERENCES: ThemePreferences = {
  appearance: "system",
  material: "glass",
  palette: "mokki",
};

const THEME_META_COLORS: Record<ResolvedAppearance, Record<PaletteId, string>> = {
  light: {
    mokki: "#F5F2EE",
    forest: "#F1F5F2",
    ocean: "#F1F4F8",
    sakura: "#F8F2F4",
    sunset: "#F7F3EC",
    lavender: "#F5F2F8",
    midnight: "#EFF2F7",
  },
  dark: {
    mokki: "#18191B",
    forest: "#181D1A",
    ocean: "#181B20",
    sakura: "#1D191B",
    sunset: "#1D1B18",
    lavender: "#1B1920",
    midnight: "#161922",
  },
};

export function getSystemAppearance(): ResolvedAppearance {
  if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
    return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  return "light";
}

export function resolveAppearance(appearance: AppearancePreference): ResolvedAppearance {
  return appearance === "system" ? getSystemAppearance() : appearance;
}

export function loadStoredThemePreferences(): ThemePreferences {
  try {
    const raw = localStorage.getItem(THEME_STORAGE_KEY);
    if (!raw) return { ...DEFAULT_THEME_PREFERENCES };
    const parsed = JSON.parse(raw) as Partial<ThemePreferences>;
    return {
      appearance: VALID_APPEARANCES.includes(parsed.appearance as AppearancePreference)
        ? (parsed.appearance as AppearancePreference)
        : DEFAULT_THEME_PREFERENCES.appearance,
      material: VALID_MATERIALS.includes(parsed.material as MaterialPreference)
        ? (parsed.material as MaterialPreference)
        : DEFAULT_THEME_PREFERENCES.material,
      palette: VALID_PALETTES.includes(parsed.palette as PaletteId)
        ? (parsed.palette as PaletteId)
        : DEFAULT_THEME_PREFERENCES.palette,
    };
  } catch {
    return { ...DEFAULT_THEME_PREFERENCES };
  }
}

export function persistThemePreferences(prefs: ThemePreferences): void {
  try {
    localStorage.setItem(THEME_STORAGE_KEY, JSON.stringify(prefs));
  } catch {
    // Ignore storage unavailability (private browsing)
  }
}

export function applyThemeToDom(prefs: ThemePreferences): ResolvedAppearance {
  const resolved = resolveAppearance(prefs.appearance);
  if (typeof document === "undefined") {
    return resolved;
  }

  const root = document.documentElement;
  root.setAttribute("data-appearance", resolved);
  root.setAttribute("data-material", prefs.material);
  root.setAttribute("data-palette", prefs.palette);
  root.classList.toggle("dark", resolved === "dark");
  root.style.colorScheme = resolved;

  const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (meta) {
    meta.content = THEME_META_COLORS[resolved][prefs.palette];
  }

  return resolved;
}

export function applyThemeEarly(): ThemePreferences {
  const prefs = loadStoredThemePreferences();
  applyThemeToDom(prefs);
  return prefs;
}

export function subscribeSystemAppearanceChange(onChange: () => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return () => {};
  }
  const mq = window.matchMedia("(prefers-color-scheme: dark)");
  if (typeof mq.addEventListener === "function") {
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }
  return () => {};
}
