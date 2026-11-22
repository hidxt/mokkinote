import { create } from "zustand";
import {
  type AppearancePreference,
  applyThemeToDom,
  loadStoredThemePreferences,
  type MaterialPreference,
  type PaletteId,
  persistThemePreferences,
  type ResolvedAppearance,
  resolveAppearance,
  type ThemePreferences,
} from "@/utils/theme";

interface ThemeState extends ThemePreferences {
  resolvedAppearance: ResolvedAppearance;
  setAppearance: (appearance: AppearancePreference) => void;
  setMaterial: (material: MaterialPreference) => void;
  setPalette: (palette: PaletteId) => void;
  syncSystemAppearance: () => void;
  resetFromStorage: () => void;
}

const initial = loadStoredThemePreferences();

export const useThemeStore = create<ThemeState>((set, get) => ({
  ...initial,
  resolvedAppearance: resolveAppearance(initial.appearance),

  setAppearance: (appearance) => {
    const next: ThemePreferences = {
      appearance,
      material: get().material,
      palette: get().palette,
    };
    const resolvedAppearance = applyThemeToDom(next);
    persistThemePreferences(next);
    set({ ...next, resolvedAppearance });
  },

  setMaterial: (material) => {
    const next: ThemePreferences = {
      appearance: get().appearance,
      material,
      palette: get().palette,
    };
    const resolvedAppearance = applyThemeToDom(next);
    persistThemePreferences(next);
    set({ ...next, resolvedAppearance });
  },

  setPalette: (palette) => {
    const next: ThemePreferences = {
      appearance: get().appearance,
      material: get().material,
      palette,
    };
    const resolvedAppearance = applyThemeToDom(next);
    persistThemePreferences(next);
    set({ ...next, resolvedAppearance });
  },

  syncSystemAppearance: () => {
    const state = get();
    if (state.appearance !== "system") return;
    const resolvedAppearance = applyThemeToDom({
      appearance: state.appearance,
      material: state.material,
      palette: state.palette,
    });
    set({ resolvedAppearance });
  },

  resetFromStorage: () => {
    const loaded = loadStoredThemePreferences();
    const resolvedAppearance = applyThemeToDom(loaded);
    set({ ...loaded, resolvedAppearance });
  },
}));
