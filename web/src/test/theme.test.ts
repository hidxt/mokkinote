import { beforeEach, describe, expect, it } from "vitest";
import { useThemeStore } from "@/stores/themeStore";
import { applyThemeEarly, THEME_STORAGE_KEY } from "@/utils/theme";

describe("3D orthogonal theme engine", () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.removeAttribute("data-appearance");
    document.documentElement.removeAttribute("data-material");
    document.documentElement.removeAttribute("data-palette");
    document.documentElement.classList.remove("dark");
    useThemeStore.getState().resetFromStorage();
  });

  it("applies default mokki glass light attributes early", () => {
    applyThemeEarly();
    expect(document.documentElement.getAttribute("data-appearance")).toBe("light");
    expect(document.documentElement.getAttribute("data-material")).toBe("glass");
    expect(document.documentElement.getAttribute("data-palette")).toBe("mokki");
    expect(document.documentElement.classList.contains("dark")).toBe(false);
  });

  it("updates appearance, material, and palette orthogonally and persists to localStorage", () => {
    const store = useThemeStore.getState();
    store.setAppearance("dark");
    store.setMaterial("solid");
    store.setPalette("midnight");

    expect(document.documentElement.getAttribute("data-appearance")).toBe("dark");
    expect(document.documentElement.getAttribute("data-material")).toBe("solid");
    expect(document.documentElement.getAttribute("data-palette")).toBe("midnight");
    expect(document.documentElement.classList.contains("dark")).toBe(true);

    const saved = JSON.parse(localStorage.getItem(THEME_STORAGE_KEY) || "{}");
    expect(saved).toEqual({
      appearance: "dark",
      material: "solid",
      palette: "midnight",
    });
  });

  it("supports all 6 legacy extended palettes alongside mokki", () => {
    const store = useThemeStore.getState();
    for (const palette of ["mokki", "forest", "ocean", "sakura", "sunset", "lavender", "midnight"] as const) {
      store.setPalette(palette);
      expect(document.documentElement.getAttribute("data-palette")).toBe(palette);
    }
  });
});
