import { useSyncExternalStore } from "react";
import { ApiError, call, join, signedOut, type Conflict } from "./api";

export type UpState = "waiting" | "sending" | "paused" | "conflict" | "failed" | "done" | "skipped";
export interface Upload {
  key: number; file: File; path: string; dir: string; state: UpState; sent: number; conflict: Conflict; error?: string; id?: string;
}
export interface Picked { file: File; rel: string }

const CHUNK = 8 * 1024 * 1024;
const PARALLEL = 2;
let list: Upload[] = [];
let nextKey = 1;
const xhrs = new Map<number, XMLHttpRequest>();
const running = new Set<number>();
const subs = new Set<() => void>();
let onDone: (dir: string) => void = () => {};
export const setUploadDone = (f: (dir: string) => void) => { onDone = f; };

const emit = () => subs.forEach((f) => f());
const get = (key: number) => list.find((u) => u.key === key);
function patch(key: number, p: Partial<Upload>) { list = list.map((u) => (u.key === key ? { ...u, ...p } : u)); emit(); }

export const useUploads = () => useSyncExternalStore((f) => { subs.add(f); return () => { subs.delete(f); }; }, () => list);
export const isActive = (u: Upload) => u.state === "waiting" || u.state === "sending";

export function enqueue(files: Picked[], dir: string) {
  list = [...list, ...files.map(({ file, rel }): Upload => ({ key: nextKey++, file, path: join(dir, rel), dir, state: "waiting", sent: 0, conflict: "" }))];
  emit(); pump();
}

function pump() {
  for (const u of list) {
    if (running.size >= PARALLEL) return;
    if (u.state === "waiting" && !running.has(u.key)) {
      running.add(u.key);
      void run(u.key).finally(() => { running.delete(u.key); pump(); });
    }
  }
}

interface Step { id: string; offset: number; done?: boolean; skipped?: boolean }

async function run(key: number) {
  let misses = 0;
  patch(key, { state: "sending", error: undefined });
  while (get(key)?.state === "sending") {
    try {
      // Asking again after a break tells us how much the server already has.
      const u = get(key)!;
      let s = await call<Step>("POST", "/api/uploads", { path: u.path, size: u.file.size, mtime: u.file.lastModified, conflict: u.conflict });
      patch(key, { id: s.id });
      while (!s.done) {
        if (get(key)?.state !== "sending") return;
        patch(key, { sent: s.offset });
        s = await send(key, u.file, s);
        misses = 0;
      }
      if (!get(key)) return;
      patch(key, { state: s.skipped ? "skipped" : "done", sent: u.file.size });
      onDone(u.dir);
      return;
    } catch (e) {
      if (get(key)?.state !== "sending") return;
      const err = e instanceof ApiError ? e : new ApiError(String(e), "unknown", 0);
      if (err.code === "exists") return patch(key, { state: "conflict" });
      if (err.code === "signed_out") return patch(key, { state: "paused", error: "Signed out. Sign in, then resume." });
      const retry = ["network", "offset", "upload_gone"].includes(err.code) || [502, 503, 504].includes(err.status);
      if (!retry || ++misses > 6) return patch(key, { state: "failed", error: err.message });
      patch(key, { error: "Connection lost. Trying again." });
      await new Promise((r) => setTimeout(r, Math.min(15000, 500 * 2 ** misses)));
      if (get(key)?.state === "sending") patch(key, { error: undefined });
    }
  }
}

function send(key: number, file: File, s: Step): Promise<Step> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    xhrs.set(key, x);
    x.open("PATCH", `/api/uploads/${s.id}?offset=${s.offset}`);
    let last = 0;
    x.upload.onprogress = (e) => {
      const now = performance.now();
      if (now - last > 120 && get(key)?.state === "sending") { last = now; patch(key, { sent: s.offset + e.loaded }); }
    };
    x.onload = () => {
      let d: Record<string, unknown> = {};
      try { d = JSON.parse(x.responseText); } catch { /* a proxy page */ }
      if (x.status === 200) return resolve(d as unknown as Step);
      if (x.status === 401) signedOut();
      reject(new ApiError(String(d.error ?? `The server answered with an error (${x.status}).`), String(d.code ?? "http"), x.status, d));
    };
    x.onerror = () => reject(new ApiError("The server cannot be reached.", "network", 0));
    x.onabort = () => reject(new ApiError("Stopped", "aborted", 0));
    x.onloadend = () => xhrs.delete(key);
    x.send(file.slice(s.offset, s.offset + CHUNK));
  });
}

export function pause(key: number) { patch(key, { state: "paused" }); xhrs.get(key)?.abort(); }
export function resume(key: number, conflict?: Conflict) {
  const u = get(key);
  if (u) patch(key, { state: "waiting", error: undefined, conflict: conflict ?? u.conflict });
  pump();
}
export function resolveAll(conflict: Conflict) {
  list = list.map((u) => (u.state === "conflict" ? { ...u, state: "waiting", conflict } : u));
  emit(); pump();
}
export function cancel(key: number) {
  const u = get(key);
  list = list.filter((x) => x.key !== key);
  emit();
  xhrs.get(key)?.abort();
  if (u?.id && u.state !== "done") void call("DELETE", `/api/uploads/${u.id}`).catch(() => {});
}
export function clearFinished() { list = list.filter((u) => u.state !== "done" && u.state !== "skipped"); emit(); }

export function fromInput(files: FileList): Picked[] {
  return [...files].map((file) => ({ file, rel: file.webkitRelativePath || file.name }));
}

// Entries must be read during the drop event itself; the walk can wait.
export async function fromDrop(dt: DataTransfer): Promise<Picked[]> {
  const roots = [...dt.items].map((i) => i.webkitGetAsEntry?.()).filter((e): e is FileSystemEntry => !!e);
  if (!roots.length) return [...dt.files].map((file) => ({ file, rel: file.name }));
  const out: Picked[] = [];
  const walk = async (e: FileSystemEntry, prefix: string): Promise<void> => {
    if (e.isFile) {
      const file = await new Promise<File>((ok, no) => (e as FileSystemFileEntry).file(ok, no));
      out.push({ file, rel: prefix + e.name });
      return;
    }
    const reader = (e as FileSystemDirectoryEntry).createReader();
    for (;;) { // readEntries hands out at most 100 at a time
      const batch = await new Promise<FileSystemEntry[]>((ok, no) => reader.readEntries(ok, no));
      if (!batch.length) return;
      for (const c of batch) await walk(c, `${prefix}${e.name}/`);
    }
  };
  for (const r of roots) await walk(r, "");
  return out;
}
