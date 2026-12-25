// Order and names follow themeCatalog() in internal/app/themes.go.
// Colours live in themes.css.
export const themes = [
  { id: "midnight", name: "Midnight" },
  { id: "dracula", name: "Dracula Night" },
  { id: "light", name: "Light" },
  { id: "solarized", name: "Solarized Light" },
  { id: "nord", name: "Nord" },
  { id: "contrast", name: "High Contrast" },
  { id: "glass", name: "Liquid Glass" },
  { id: "glass-light", name: "Liquid Glass Light" },
  { id: "ember", name: "Ember" },
  { id: "ember-light", name: "Ember Light" },
] as const;

export type ThemeId = (typeof themes)[number]["id"];

// Screenshots other than the hero come in a dark and a light version.
const LIGHT: readonly ThemeId[] = ["light", "solarized", "glass-light", "ember-light"];
export const isLight = (id: ThemeId) => LIGHT.includes(id);

const KEY = "own-code-theme"; // also read by the script in index.html

export function storedTheme(): ThemeId {
  try {
    const id = localStorage.getItem(KEY);
    return themes.find((t) => t.id === id)?.id ?? "midnight";
  } catch {
    return "midnight";
  }
}

export function storeTheme(id: ThemeId) {
  try {
    localStorage.setItem(KEY, id);
  } catch {
    // Storage blocked: the choice lasts until the page is closed.
  }
}
