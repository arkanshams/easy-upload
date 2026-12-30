export interface Entry { name: string; path: string; dir: boolean; size: number; mtime: number; link?: boolean }
export interface TrashItem { id: string; path: string; name: string; dir: boolean; size: number; deleted: number }
export interface Share { token: string; path: string; dir: boolean; expires: number; created: number }
export interface Me { username: string; free: number; total: number; whole: boolean; start: string }

export class ApiError extends Error {
  constructor(message: string, public code: string, public status: number, public data: Record<string, unknown> = {}) { super(message); }
}

let onSignedOut = () => {};
export const setSignedOut = (f: () => void) => { onSignedOut = f; };
export const signedOut = () => onSignedOut();

export async function call<T>(method: string, url: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(url, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("The server cannot be reached. Check your connection.", "network", 0);
  }
  const data = await res.json().catch(() => null);
  if (!res.ok || data === null) {
    if (res.status === 401 && data?.code === "signed_out") onSignedOut();
    throw new ApiError(data?.error ?? `The server answered with an error (${res.status}).`, data?.code ?? "http", res.status, data ?? {});
  }
  return data as T;
}

const q = encodeURIComponent;
const post = <T = unknown>(url: string, body: unknown) => call<T>("POST", url, body);
export type Conflict = "" | "replace" | "keep" | "skip";

export const api = {
  me: () => call<Me>("GET", "/api/me"),
  login: (username: string, password: string, code: string) => post("/api/login", { username, password, code }),
  logout: () => post("/api/logout", {}),
  list: (path: string) => call<{ entries: Entry[] }>("GET", `/api/list?path=${q(path)}`).then((r) => r.entries),
  search: (s: string, near: string) => call<{ entries: Entry[]; partial: boolean }>("GET", `/api/search?q=${q(s)}&path=${q(near)}`),
  setStart: (path: string) => call("PUT", "/api/start", { path }),
  text: (path: string) => call<{ content: string; version: string }>("GET", `/api/text?path=${q(path)}`),
  save: (path: string, content: string, version: string) => call<{ version: string }>("PUT", "/api/text", { path, content, version }),
  create: (path: string) => call<{ version: string }>("PUT", "/api/text", { path, content: "", create: true }),
  mkdir: (path: string, parents = false) => post("/api/mkdir", { path, parents }),
  rename: (path: string, name: string) => post<{ path: string }>("/api/rename", { path, name }),
  move: (items: string[], dest: string, conflict: Conflict = "") => post("/api/move", { items, dest, conflict }),
  copy: (items: string[], dest: string) => post("/api/copy", { items, dest }),
  remove: (items: string[]) => post<{ ids: string[] }>("/api/delete", { items }),
  compress: (items: string[], dest: string) => post<{ path: string }>("/api/compress", { items, dest }),
  extract: (path: string) => post<{ path: string }>("/api/extract", { path }),
  trash: () => call<{ items: TrashItem[] }>("GET", "/api/trash").then((r) => r.items),
  restore: (ids: string[]) => post("/api/trash/restore", { ids }),
  purge: (ids: string[]) => post("/api/trash/purge", { ids }),
  purgeAll: () => post("/api/trash/purge", { all: true }),
  shares: () => call<{ shares: Share[] }>("GET", "/api/shares").then((r) => r.shares),
  share: (path: string, hours: number) => post<Share>("/api/shares", { path, hours }),
  unshare: (token: string) => call("DELETE", `/api/shares/${token}`),
};

export const rawURL = (path: string, download = false) => `/api/raw?path=${q(path)}${download ? "&download=1" : ""}`;
export const zipURL = (paths: string[]) => "/api/zip?" + paths.map((p) => `path=${q(p)}`).join("&");
export const shareURL = (s: Share) => `${location.origin}/s/${s.token}`;

export const join = (dir: string, name: string) => (dir ? `${dir}/${name}` : name);
export const parentOf = (p: string) => (p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "");
export const baseOf = (p: string) => p.slice(p.lastIndexOf("/") + 1);

let whole = false;
/** With the whole server open, paths read as they do in a terminal: /var/www. */
export const setWhole = (w: boolean) => { whole = w; };
export const rootName = () => (whole ? "Server" : "All files");
export const fullPath = (p: string) => (whole ? "/" + p : p);
export const folderLabel = (p: string) => (whole ? "/" + p : p || "All files");
export const nameLabel = (p: string) => baseOf(p) || rootName();
/** Folders the operating system or its services depend on. */
export const isSystem = (p: string) => whole && !/^(var\/www|home|srv|opt|root|tmp|mnt|media)\/./.test(p);

export function size(n: number) {
  if (n < 1000) return `${n} B`;
  const u = ["KB", "MB", "GB", "TB"];
  let i = -1;
  do { n /= 1000; i++; } while (n >= 1000 && i < u.length - 1);
  return `${n < 10 ? n.toFixed(1) : Math.round(n)} ${u[i]}`;
}

const rel = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
export function when(ms: number) {
  const s = (ms - Date.now()) / 1000, a = Math.abs(s);
  if (a < 60) return s > 0 ? "in a moment" : "just now";
  if (a < 3600) return rel.format(Math.round(s / 60), "minute");
  if (a < 86400) return rel.format(Math.round(s / 3600), "hour");
  if (a < 7 * 86400) return rel.format(Math.round(s / 86400), "day");
  return new Date(ms).toLocaleDateString("en", { day: "numeric", month: "short", year: "numeric" });
}

export type Kind = "folder" | "image" | "video" | "audio" | "pdf" | "archive" | "code" | "data" | "markdown" | "text" | "other";
const kinds: [Kind, string][] = [
  ["image", "png jpg jpeg gif webp avif bmp ico svg"], ["video", "mp4 webm mov m4v"], ["audio", "mp3 wav ogg m4a flac"],
  ["pdf", "pdf"], ["archive", "zip gz tar tgz rar 7z xz bz2"], ["markdown", "md markdown mdx"],
  ["code", "js jsx ts tsx mjs cjs go py rb php java kt c h cpp hpp cs rs swift sh bash ps1 sql html htm css scss vue svelte lua dart"],
  ["data", "json yaml yml toml xml csv ini env conf lock"], ["text", "txt log"],
];
const byExt = new Map(kinds.flatMap(([k, s]) => s.split(" ").map((e) => [e, k] as const)));
export const extOf = (n: string) => (n.includes(".") ? n.slice(n.lastIndexOf(".") + 1).toLowerCase() : "");
export const kindOf = (n: string, dir = false): Kind => (dir ? "folder" : byExt.get(extOf(n)) ?? "other");
