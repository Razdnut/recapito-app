/** The looks of the admin web app. Colours and shapes are in styles.css (register) and themes.css. */
export const THEMES = [
  { id: "register", name: "Register", note: "Pine and warm paper, ruled like a receipt book" },
  { id: "airmail", name: "Airmail", note: "Cobalt, striped edge, one card per message" },
  { id: "ink", name: "Ink", note: "Black and white; colour only for what is urgent" },
  { id: "telegraph", name: "Telegraph", note: "Yellow form, typewriter letters" },
  { id: "postbox", name: "Postbox", note: "Letterbox red on top, neutral below" },
] as const;

export type ThemeId = (typeof THEMES)[number]["id"];

const KEY = "recapito.theme";

/** The theme chosen in this browser; the default when none was, or its name is no longer known. */
export function savedTheme(): ThemeId {
  let id: string | null = null;
  try {
    id = localStorage.getItem(KEY);
  } catch {
    // Storage can be blocked; the default look needs none.
  }
  return THEMES.find((t) => t.id === id)?.id ?? "register";
}

export function showTheme(id: ThemeId) {
  document.documentElement.dataset.theme = id;
}

export function chooseTheme(id: ThemeId) {
  showTheme(id);
  try {
    localStorage.setItem(KEY, id);
  } catch {
    // The choice then lasts until the page is reloaded.
  }
}
