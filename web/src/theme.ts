const dark = matchMedia("(prefers-color-scheme: dark)");
export const isDark = () => (localStorage.getItem("theme") ?? (dark.matches ? "dark" : "light")) === "dark";
export function applyTheme() { document.documentElement.dataset.theme = isDark() ? "dark" : "light"; }
export function toggleTheme() { localStorage.setItem("theme", isDark() ? "light" : "dark"); applyTheme(); }
dark.addEventListener("change", applyTheme);
