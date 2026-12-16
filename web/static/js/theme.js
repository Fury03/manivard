// The light / dark / system switch. System is the default and is stored as no value.
import { h, icon } from "./lib.js";

const KEY = "manivard.theme";
const colours = { light: "#f5f3ee", dark: "#151412" };

export function currentTheme() {
  try { const t = localStorage.getItem(KEY); return t === "light" || t === "dark" ? t : "system"; } catch { return "system"; }
}

export function applyTheme(t) {
  const root = document.documentElement;
  try { if (t === "system") localStorage.removeItem(KEY); else localStorage.setItem(KEY, t); } catch { /* not saved */ }
  if (t === "system") delete root.dataset.theme; else root.dataset.theme = t;
  // The browser bar colour follows the choice; "system" goes back to the two media-keyed tags.
  document.querySelectorAll('meta[name="theme-color"]').forEach((m) => {
    const scheme = /dark/.test(m.media) ? "dark" : "light";
    m.content = t === "system" ? colours[scheme] : colours[t];
  });
  for (const b of document.querySelectorAll("[data-theme-choice]")) b.setAttribute("aria-pressed", String(b.dataset.themeChoice === t));
}

const choices = [["system", "monitor", "System"], ["light", "sun", "Light"], ["dark", "moon", "Dark"]];

// themeSwitch builds one segmented control. There can be several (sidebar, top bar);
// applyTheme keeps them in step.
export function themeSwitch() {
  const now = currentTheme();
  return h("div", { class: "theme-switch", role: "group", "aria-label": "Colour theme" },
    ...choices.map(([value, glyph, label]) => h("button", {
      type: "button", "data-theme-choice": value, "aria-pressed": String(value === now), title: label, "aria-label": label,
      onclick: () => applyTheme(value),
    }, icon(glyph, 16))));
}
