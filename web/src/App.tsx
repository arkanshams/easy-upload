import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Archive, ArrowDown, ArrowUp, ChevronRight, ClipboardPaste, Copy, CornerUpLeft, Download, EllipsisVertical, FilePlus, FolderInput, FolderPlus,
  Link2, LogOut, Menu as MenuIcon, Moon, PackageOpen, Pencil, RefreshCw, Search, Star, Sun, Trash2, Undo2, Upload as UploadIcon, X,
} from "lucide-react";
import {
  api, ApiError, baseOf, extOf, folderLabel, fullPath, isSystem, join, kindOf, nameLabel, parentOf, rawURL, rootName, setSignedOut, setWhole, shareURL, size, when, zipURL,
  type Conflict, type Entry, type Me, type Share, type TrashItem,
} from "./api";
import { ConflictDialog, Confirm, copyText, FolderDialog, NameDialog, ShareDialog, UploadDialog } from "./dialogs";
import { Login } from "./Login";
import { Palette, type Command } from "./Palette";
import { Preview } from "./Preview";
import { isDark, toggleTheme } from "./theme";
import { Tray } from "./Tray";
import { Crate, EntryIcon, IconButton, Menu, Tree, type MenuItem } from "./ui";
import { enqueue, fromDrop, isActive, setUploadDone, useUploads } from "./uploads";

type View = "files" | "shares" | "trash";
type SortKey = "name" | "size" | "mtime";
type Dialog =
  | { t: "upload" } | { t: "folder" } | { t: "file" } | { t: "rename"; e: Entry } | { t: "move" | "copy"; items: string[] }
  | { t: "share"; path: string } | { t: "clash"; items: string[]; dest: string } | { t: "purge"; ids: string[] | "all" } | { t: "unsaved"; go: () => void } | { t: "system"; what: string; go: () => void };
interface Toast { text: string; act?: { label: string; run: () => void } }

const DRAG = "application/x-barandaz";
const oneColumn = matchMedia("(max-width: 1100px)");
const touchy = matchMedia("(pointer: coarse)");
const readHash = (): { view: View; path: string } => {
  const h = decodeURIComponent(location.hash.replace(/^#\/?/, ""));
  return h === "~shares" ? { view: "shares", path: "" } : h === "~trash" ? { view: "trash", path: "" } : { view: "files", path: h.replace(/\/+$/, "") };
};
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

export function App() {
  const [me, setMe] = useState<Me | null | undefined>(undefined);
  const [down, setDown] = useState("");
  const enter = useCallback((m: Me) => {
    setWhole(m.whole);
    if (!location.hash) history.replaceState(null, "", "#/" + m.start.split("/").map(encodeURIComponent).join("/"));
    setMe(m);
  }, []);
  const load = useCallback(() => { setDown(""); api.me().then(enter, (e) => { if (e.code === "signed_out") setMe(null); else setDown(e.message); }); }, [enter]);
  useEffect(() => { setSignedOut(() => setMe(null)); load(); }, [load]);
  if (down) return <div className="empty full"><p>{down}</p><button className="btn go" onClick={load}>Try again</button></div>;
  if (me === undefined) return null;
  return me ? <Shell me={me} refreshMe={() => api.me().then(setMe, () => {})} onOut={() => setMe(null)} /> : <Login onDone={load} />;
}

function Shell({ me, refreshMe, onOut }: { me: Me; refreshMe: () => void; onOut: () => void }) {
  const [{ view, path }, setPlace] = useState(readHash);
  const [entries, setEntries] = useState<Entry[] | null>(null);
  const [problem, setProblem] = useState("");
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [cursor, setCursor] = useState("");
  const [sort, setSort] = useState<{ key: SortKey; up: boolean }>({ key: "name", up: true });
  const [stamp, setStamp] = useState(0);
  const [open, setOpen] = useState("");
  const [wide, setWide] = useState(false);
  const [side, setSide] = useState(false);
  const [palette, setPalette] = useState(false);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [menu, setMenu] = useState<{ x: number; y: number; items: MenuItem[] } | null>(null);
  const [clip, setClip] = useState<{ cut: boolean; items: string[] } | null>(null);
  const [toast, setToast] = useState<Toast | null>(null);
  const [dropping, setDropping] = useState(false);
  const [over, setOver] = useState("");
  const [, redraw] = useState(0);
  const dirty = useRef(false), anchor = useRef(""), listRef = useRef<HTMLDivElement>(null);
  const ups = useUploads();
  const uploading = ups.some(isActive);

  const say = useCallback((text: string, act?: Toast["act"]) => setToast({ text, act }), []);
  useEffect(() => { if (!toast) return; const id = setTimeout(() => setToast(null), toast.act ? 9000 : 4000); return () => clearTimeout(id); }, [toast]);
  const refresh = useCallback(() => setStamp((s) => s + 1), []);

  // ---- where we are ----
  const guard = useCallback((go: () => void) => { if (dirty.current) setDialog({ t: "unsaved", go }); else go(); }, []);
  const goTo = useCallback((p: string) => {
    setSide(false);
    const go = () => { location.hash = "/" + p.split("/").map(encodeURIComponent).join("/"); };
    // On narrow screens an open file covers the list, so it has to close first.
    if (open && oneColumn.matches) guard(() => { setOpen(""); go(); }); else go();
  }, [guard, open]);
  useEffect(() => { const f = () => { setPlace(readHash()); }; addEventListener("hashchange", f); return () => removeEventListener("hashchange", f); }, []);
  useEffect(() => { setPicked(new Set()); setCursor(""); setEntries(null); setMenu(null); }, [view, path]);
  useEffect(() => { document.title = view === "files" ? `${nameLabel(path)} | Barandaz` : view === "trash" ? "Trash | Barandaz" : "Shared links | Barandaz"; }, [view, path]);
  useEffect(() => {
    if (view !== "files") return;
    let live = true;
    api.list(path).then((es) => { if (live) { setEntries(es); setProblem(""); setPicked((p) => new Set([...p].filter((x) => es.some((e) => e.path === x)))); } }, (e) => { if (live) { setEntries([]); setProblem(e.message); } });
    return () => { live = false; };
  }, [view, path, stamp]);
  useEffect(() => {
    let id = 0;
    setUploadDone(() => { clearTimeout(id); id = window.setTimeout(() => { refresh(); refreshMe(); }, 250); });
  }, [refresh, refreshMe]);
  useEffect(() => {
    const f = (e: BeforeUnloadEvent) => { if (uploading || dirty.current) e.preventDefault(); };
    addEventListener("beforeunload", f); return () => removeEventListener("beforeunload", f);
  }, [uploading]);

  const rows = useMemo(() => {
    const n = sort.up ? 1 : -1;
    return [...(entries ?? [])].sort((a, b) => a.dir !== b.dir ? (a.dir ? -1 : 1) : n * (sort.key === "name" ? collator.compare(a.name, b.name) : a[sort.key] - b[sort.key] || collator.compare(a.name, b.name)));
  }, [entries, sort]);
  const chosen = useMemo(() => rows.filter((r) => picked.has(r.path)), [rows, picked]);

  // ---- actions ----
  const attempt = useCallback(async (run: () => Promise<unknown>, done?: string) => {
    try { await run(); if (done) say(done); return true; } catch (e) { say((e as Error).message); return false; } finally { refresh(); }
  }, [refresh, say]);
  const openEntry = useCallback((e: Entry) => { if (e.dir) goTo(e.path); else if (e.path !== open) guard(() => setOpen(e.path)); }, [goTo, guard, open]);
  const download = (es: Entry[]) => { const a = document.createElement("a"); a.href = es.length === 1 && !es[0].dir ? rawURL(es[0].path, true) : zipURL(es.map((e) => e.path)); a.download = ""; a.click(); };
  const followOpen = (from: string, to: string) => setOpen((o) => (o === from ? to : o.startsWith(from + "/") ? to + o.slice(from.length) : o));
  const careful = (paths: string[], what: string, go: () => void) => { if (paths.some(isSystem)) setDialog({ t: "system", what, go }); else go(); };
  const makeDefault = async (p: string) => { await api.setStart(p); refreshMe(); say(`Default folder is now ${folderLabel(p)}`); };
  const goPath = (p: string) => { api.list(p).then(() => goTo(p), () => { goTo(parentOf(p)); guard(() => setOpen(p)); }); };
  const askMove = (items: string[], dest: string) => careful(items, "move", () => { setDialog(null); doMove(items, dest).catch((e) => say(e.message)); });
  const remove = (es: Entry[]) => {
    const paths = es.map((e) => e.path);
    const go = () => void attempt(async () => {
      const { ids } = await api.remove(paths);
      if (paths.some((p) => open === p || open.startsWith(p + "/"))) setOpen("");
      setDialog(null);
      say(`${es.length === 1 ? es[0].name : `${es.length} items`} moved to trash`, { label: "Undo", run: () => void attempt(() => api.restore(ids), "Restored") });
    });
    if (paths.some((p) => open === p || open.startsWith(p + "/"))) guard(() => careful(paths, "delete", go)); else careful(paths, "delete", go);
  };
  const doMove = async (items: string[], dest: string, conflict: Conflict = "") => {
    try { await api.move(items, dest, conflict); }
    catch (e) { if (e instanceof ApiError && e.code === "exists") { setDialog({ t: "clash", items, dest }); return; } throw e; }
    finally { refresh(); }
    if (items.includes(open)) { if (conflict === "keep") setOpen(""); else followOpen(open, join(dest, baseOf(open))); }
    say(`Moved to ${nameLabel(dest)}`);
  };
  const paste = (dest = path) => {
    if (!clip) return;
    if (clip.cut) { setClip(null); askMove(clip.items, dest); }
    else void attempt(() => api.copy(clip.items, dest), "Pasted");
  };
  const upload = (files: Parameters<typeof enqueue>[0], dest: string) => { if (files.length) enqueue(files, dest); };

  const onDrop = async (e: React.DragEvent, dest: string) => {
    e.preventDefault(); e.stopPropagation(); setDropping(false); setOver("");
    const inner = e.dataTransfer.getData(DRAG);
    if (inner) {
      const items = (JSON.parse(inner) as string[]).filter((p) => parentOf(p) !== dest && p !== dest);
      if (items.length) askMove(items, dest);
      return;
    }
    try { upload(await fromDrop(e.dataTransfer), dest); } catch { say("Those files could not be read from this device."); }
  };

  const askRename = (e: Entry) => careful([e.path], "rename", () => setDialog({ t: "rename", e }));
  const menuFor = (es: Entry[]): MenuItem[] => {
    const one = es.length === 1 ? es[0] : null, paths = es.map((e) => e.path);
    return [
      ...(one ? [{ label: one.dir ? "Open" : "View", icon: one.dir ? FolderInput : Pencil, run: () => openEntry(one), hint: "Enter" }] : []),
      { label: one && !one.dir ? "Download" : "Download as zip", icon: Download, run: () => download(es) },
      ...(one ? [{ label: "Share link", icon: Link2, run: () => setDialog({ t: "share", path: one.path }) }, { label: "Copy path", icon: Copy, run: async () => say((await copyText(fullPath(one.path))) ? "Path copied" : "The browser did not allow copying.") }] : []),
      ...(one?.dir && one.path !== me.start ? [{ label: "Make default folder", icon: Star, run: () => void attempt(() => makeDefault(one.path)) }] : []),
      ...(one ? [{ label: "Rename", icon: Pencil, run: () => askRename(one), hint: "F2", gap: true }] : []),
      { label: "Move to", icon: FolderInput, run: () => setDialog({ t: "move", items: paths }), gap: !one },
      { label: "Copy to", icon: Copy, run: () => setDialog({ t: "copy", items: paths }) },
      { label: "Compress", icon: Archive, run: () => void attempt(async () => { const r = await api.compress(paths, path); say(`Created ${baseOf(r.path)}`); }) },
      ...(one && extOf(one.name) === "zip" ? [{ label: "Extract here", icon: PackageOpen, run: () => void attempt(async () => { const r = await api.extract(one.path); say(`Extracted to ${baseOf(r.path)}`); }) }] : []),
      { label: "Move to trash", icon: Trash2, run: () => remove(es), hint: "Del", danger: true, gap: true },
    ];
  };
  const blankMenu = (): MenuItem[] => [
    { label: "Upload", icon: UploadIcon, run: () => setDialog({ t: "upload" }) },
    { label: "New folder", icon: FolderPlus, run: () => setDialog({ t: "folder" }) },
    { label: "New file", icon: FilePlus, run: () => setDialog({ t: "file" }) },
    ...(clip ? [{ label: "Paste", icon: ClipboardPaste, run: () => paste(), hint: "Ctrl+V" }] : []),
    { label: "Refresh", icon: RefreshCw, run: refresh, gap: true },
  ];
  const signOut = () => guard(() => { api.logout().then(onOut, (e) => say(e.message)); });
  const switchTheme = () => { toggleTheme(); redraw((n) => n + 1); };
  const commands: Command[] = [
    { label: "Upload files", icon: UploadIcon, run: () => setDialog({ t: "upload" }), hint: "U" },
    { label: "New folder", icon: FolderPlus, run: () => { if (view !== "files") goTo(me.start); setDialog({ t: "folder" }); }, hint: "N" },
    { label: "New file", icon: FilePlus, run: () => { if (view !== "files") goTo(me.start); setDialog({ t: "file" }); } },
    { label: `Go to ${rootName().toLowerCase()}`, icon: CornerUpLeft, run: () => goTo("") },
    { label: "Go to default folder", icon: Star, run: () => goTo(me.start) },
    { label: "Shared links", icon: Link2, run: () => goTo("~shares") },
    { label: "Trash", icon: Trash2, run: () => goTo("~trash") },
    { label: isDark() ? "Use light theme" : "Use dark theme", icon: isDark() ? Sun : Moon, run: switchTheme },
    { label: "Sign out", icon: LogOut, run: signOut },
  ];

  // ---- selection and keys ----
  const pick = (e: { ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }, r: Entry, add = false) => {
    setCursor(r.path);
    if (e.shiftKey && anchor.current) {
      const a = rows.findIndex((x) => x.path === anchor.current), b = rows.indexOf(r);
      if (a >= 0) return setPicked(new Set(rows.slice(Math.min(a, b), Math.max(a, b) + 1).map((x) => x.path)));
    }
    anchor.current = r.path;
    if (e.ctrlKey || e.metaKey || add) setPicked((p) => { const n = new Set(p); if (!n.delete(r.path)) n.add(r.path); return n; });
    else setPicked(new Set([r.path]));
  };
  const busy = !!(dialog || palette || menu);
  const keys = (e: KeyboardEvent) => {
    const mod = e.ctrlKey || e.metaKey;
    if (mod && e.code === "KeyK") { e.preventDefault(); if (!dialog) setPalette((p) => !p); return; }
    const el = e.target as HTMLElement;
    if (busy || view !== "files" || el.closest("input,textarea,select,.cm-editor,.preview,.tray,.side")) return;
    const i = rows.findIndex((r) => r.path === cursor), at = rows[i];
    const step = (n: number) => { e.preventDefault(); const r = rows[Math.max(0, Math.min(rows.length - 1, n))]; if (r) { pick({ ctrlKey: false, metaKey: false, shiftKey: e.shiftKey }, r); document.getElementById("row-" + r.path)?.scrollIntoView({ block: "nearest" }); } };
    if (mod) {
      if (getSelection()?.toString() && e.code === "KeyC") return;
      if (e.code === "KeyA") { e.preventDefault(); setPicked(new Set(rows.map((r) => r.path))); }
      if ((e.code === "KeyC" || e.code === "KeyX") && chosen.length) { setClip({ cut: e.code === "KeyX", items: chosen.map((c) => c.path) }); say(`${chosen.length === 1 ? chosen[0].name : `${chosen.length} items`} ready to paste`); }
      if (e.code === "KeyV" && clip) paste();
      return;
    }
    if (e.altKey) return;
    if (e.key === "ArrowDown") step(i + 1);
    else if (e.key === "ArrowUp") step(i < 0 ? 0 : i - 1);
    else if (e.key === "Home") step(0);
    else if (e.key === "End") step(rows.length - 1);
    else if (e.key === "Enter" && at && !el.closest("button,a")) openEntry(at);
    else if (e.key === "Backspace" && path) goTo(parentOf(path));
    else if (e.key === "F2" && chosen.length === 1) { e.preventDefault(); askRename(chosen[0]); }
    else if (e.key === "Delete" && chosen.length) remove(chosen);
    else if (e.key === "Escape") setPicked(new Set());
    else if (e.key === "/") { e.preventDefault(); setPalette(true); }
    else if (e.code === "KeyU") { e.preventDefault(); setDialog({ t: "upload" }); }
    else if (e.code === "KeyN") { e.preventDefault(); setDialog({ t: "folder" }); }
  };
  const keysRef = useRef(keys);
  keysRef.current = keys;
  useEffect(() => { const f = (e: KeyboardEvent) => keysRef.current(e); addEventListener("keydown", f); return () => removeEventListener("keydown", f); }, []);

  const context = (e: React.MouseEvent, r?: Entry) => {
    e.preventDefault(); e.stopPropagation();
    if (r && !picked.has(r.path)) { setPicked(new Set([r.path])); setCursor(r.path); anchor.current = r.path; }
    setMenu({ x: e.clientX, y: e.clientY, items: r ? menuFor(picked.has(r.path) ? chosen : [r]) : blankMenu() });
  };
  const head = (key: SortKey, label: string) => (
    <button className={`h-${key}`} aria-label={`Sort by ${label.toLowerCase()}`} onClick={() => setSort((s) => ({ key, up: s.key === key ? !s.up : key === "name" }))}>{label}{sort.key === key && (sort.up ? <ArrowUp size={13} /> : <ArrowDown size={13} />)}</button>
  );
  const setDirty = useCallback((d: boolean) => { dirty.current = d; }, []);
  const used = me.total ? (me.total - me.free) / me.total : 0;
  const crumbs = path ? path.split("/") : [];

  return (
    <div className={`shell ${open ? "has-preview" : ""} ${open && wide ? "wide-preview" : ""}`}>
      <header className="top">
        <IconButton icon={MenuIcon} label="Folders" onClick={() => setSide(!side)} className="only-narrow" />
        <button className="brand" onClick={() => goTo(me.start)}><img src="/icon.svg" alt="" width="26" height="26" /><span>Barandaz</span></button>
        <button className="find" onClick={() => setPalette(true)} aria-label="Search files and commands"><Search size={16} /><span>Search files and commands</span><kbd>Ctrl K</kbd></button>
        <button className="btn go" onClick={() => setDialog({ t: "upload" })} aria-label="Upload"><UploadIcon size={17} /><span>Upload</span></button>
      </header>

      {side && <div className="veil" onClick={() => setSide(false)} />}
      <nav className={`side ${side ? "open" : ""}`} aria-label="Folders">
        <div className="side-tree"><Tree current={view === "files" ? path : "~"} onPick={goTo} stamp={stamp} onDropOn={onDrop} /></div>
        <div className="side-links">
          <button className={view === "files" && path === me.start ? "on" : ""} onClick={() => goTo(me.start)} title={folderLabel(me.start)}><Star size={17} /><span>Default folder<small><bdi>{folderLabel(me.start)}</bdi></small></span></button>
          <button className={view === "shares" ? "on" : ""} onClick={() => goTo("~shares")}><Link2 size={17} />Shared links</button>
          <button className={view === "trash" ? "on" : ""} onClick={() => goTo("~trash")}><Trash2 size={17} />Trash</button>
        </div>
        {me.total > 0 && <div className="disk"><div className="gauge" role="meter" aria-label="Disk used" aria-valuenow={Math.round(used * 100)}><i style={{ width: `${used * 100}%` }} className={used > 0.9 ? "hot" : ""} /></div><p>{size(me.free)} free of {size(me.total)}</p></div>}
        <div className="who"><bdi>{me.username}</bdi><IconButton icon={isDark() ? Sun : Moon} label={isDark() ? "Use light theme" : "Use dark theme"} onClick={switchTheme} /><IconButton icon={LogOut} label="Sign out" onClick={signOut} /></div>
      </nav>

      <main className="files">
        {view === "shares" ? <Shares say={say} /> : view === "trash" ? <TrashView say={say} stamp={stamp} changed={refresh} purge={(ids) => setDialog({ t: "purge", ids })} /> : (
          <>
            <div className="bar">
              {picked.size > 0 ? (
                <div className="acts"><IconButton icon={X} label="Clear selection" onClick={() => setPicked(new Set())} /><strong>{picked.size} selected</strong><span className="grow" />
                  <IconButton icon={Download} label="Download" onClick={() => download(chosen)} />
                  {chosen.length === 1 && <IconButton icon={Pencil} label="Rename" onClick={() => askRename(chosen[0])} />}
                  <IconButton icon={FolderInput} label="Move to" onClick={() => setDialog({ t: "move", items: chosen.map((c) => c.path) })} />
                  {chosen.length === 1 && <IconButton icon={Link2} label="Share link" onClick={() => setDialog({ t: "share", path: chosen[0].path })} />}
                  <IconButton icon={Trash2} label="Move to trash" onClick={() => remove(chosen)} />
                  <IconButton icon={EllipsisVertical} label="More actions" onClick={(e) => { const b = e.currentTarget.getBoundingClientRect(); setMenu({ x: b.right, y: b.bottom + 4, items: menuFor(chosen) }); }} /></div>
              ) : (
                <><nav className="crumbs" aria-label="Path">
                  <button onClick={() => goTo("")} aria-current={!path ? "page" : undefined}>{rootName()}</button>
                  {crumbs.map((c, i) => <span key={i}><ChevronRight size={14} /><button onClick={() => goTo(crumbs.slice(0, i + 1).join("/"))} aria-current={i === crumbs.length - 1 ? "page" : undefined}><bdi>{c}</bdi></button></span>)}
                </nav><IconButton icon={RefreshCw} label="Refresh" onClick={() => { refresh(); refreshMe(); }} /><IconButton icon={FilePlus} label="New file" onClick={() => setDialog({ t: "file" })} /><IconButton icon={FolderPlus} label="New folder" onClick={() => setDialog({ t: "folder" })} /></>
              )}
            </div>
            <div className="row head"><input type="checkbox" aria-label="Select all" checked={rows.length > 0 && picked.size === rows.length} ref={(el) => { if (el) el.indeterminate = picked.size > 0 && picked.size < rows.length; }} onChange={() => setPicked(picked.size === rows.length ? new Set() : new Set(rows.map((r) => r.path)))} /><span />{head("name", "Name")}{head("size", "Size")}{head("mtime", "Changed")}<span /></div>
            <div ref={listRef} className={`list ${dropping ? "dropping" : ""}`} onContextMenu={(e) => context(e)}
              onClick={(e) => { if (e.target === listRef.current) setPicked(new Set()); }}
              onDragOver={(e) => { e.preventDefault(); if (e.dataTransfer.types.includes("Files")) setDropping(true); }}
              onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropping(false); }}
              onDrop={(e) => onDrop(e, path)}>
              {rows.map((r) => (
                <div key={r.path} id={"row-" + r.path} className={`row ${picked.has(r.path) ? "on" : ""} ${cursor === r.path ? "at" : ""} ${over === r.path ? "over" : ""} ${clip?.cut && clip.items.includes(r.path) ? "cut" : ""} ${open === r.path ? "opened" : ""}`}
                  draggable={!touchy.matches} onDragStart={(e) => { const items = picked.has(r.path) ? chosen.map((c) => c.path) : [r.path]; e.dataTransfer.setData(DRAG, JSON.stringify(items)); e.dataTransfer.effectAllowed = "move"; }}
                  onDragOver={r.dir ? (e) => { e.preventDefault(); e.stopPropagation(); setOver(r.path); } : undefined} onDragLeave={r.dir ? () => setOver("") : undefined} onDrop={r.dir ? (e) => onDrop(e, r.path) : undefined}
                  onClick={(e) => { if (touchy.matches) { if (picked.size) pick(e, r, true); else openEntry(r); } else pick(e, r); }} onDoubleClick={() => openEntry(r)} onContextMenu={(e) => context(e, r)}>
                  <input type="checkbox" aria-label={`Select ${r.name}`} checked={picked.has(r.path)} onClick={(e) => e.stopPropagation()} onChange={() => pick({ ctrlKey: true, metaKey: false, shiftKey: false }, r)} />
                  <EntryIcon e={r} />
                  <button className="name" onClick={(e) => { if (e.ctrlKey || e.metaKey || e.shiftKey || (touchy.matches && picked.size)) return; e.stopPropagation(); pick(e, r); openEntry(r); }}><bdi>{r.name}</bdi>{r.link && <Link2 size={13} aria-label="Linked item" />}</button>
                  <span className="c-size">{r.dir ? "" : size(r.size)}</span><span className="c-time" title={new Date(r.mtime).toLocaleString("en")}>{when(r.mtime)}</span>
                  <IconButton icon={EllipsisVertical} label={`Actions for ${r.name}`} onClick={(e) => { e.stopPropagation(); const b = e.currentTarget.getBoundingClientRect(); setPicked(new Set([r.path])); setCursor(r.path); setMenu({ x: b.right, y: b.bottom + 4, items: menuFor([r]) }); }} />
                </div>
              ))}
              {entries && !rows.length && <div className="empty">{problem ? <><p>{problem}</p><button className="btn" onClick={() => goTo(me.start)}>Go to default folder</button></> : <><Crate kind="folder" /><p>This folder is empty. Drop files here to send them to the server.</p><button className="btn go" onClick={() => setDialog({ t: "upload" })}>Upload</button></>}</div>}
              {dropping && <div className="drop-note"><span>Drop to upload to <bdi>{nameLabel(path)}</bdi></span></div>}
            </div>
          </>
        )}
      </main>

      {open && <Preview key={open} path={open} stamp={stamp} wide={wide} onWide={() => setWide(!wide)} onClose={() => guard(() => setOpen(""))} onDirty={setDirty} onSaved={refresh} toast={say} />}
      <Tray />

      {menu && <Menu {...menu} onClose={() => setMenu(null)} />}
      {palette && <Palette commands={commands} near={view === "files" ? path : me.start} onPath={goPath} onOpen={(e) => { if (!e.dir) { goTo(parentOf(e.path)); } openEntry(e); }} onClose={() => setPalette(false)} />}
      {dialog?.t === "upload" && <UploadDialog start={me.start} here={view === "files" ? path : me.start} onDefault={makeDefault} onSubmit={upload} onClose={() => setDialog(null)} />}
      {dialog?.t === "folder" && <NameDialog title="New folder" action="Create folder" onSubmit={async (n) => { await api.mkdir(join(path, n)); refresh(); }} onClose={() => setDialog(null)} />}
      {dialog?.t === "file" && <NameDialog title="New file" action="Create file" onSubmit={async (n) => { const p = join(path, n); await api.create(p); refresh(); guard(() => setOpen(p)); }} onClose={() => setDialog((d) => (d?.t === "file" ? null : d))} />}
      {dialog?.t === "rename" && <NameDialog title="Rename" action="Rename" initial={dialog.e.name} onSubmit={async (n) => { const from = dialog.e.path; if (open === from && dirty.current) throw new Error("Save or close this file before renaming it."); const r = await api.rename(from, n); followOpen(from, r.path); refresh(); }} onClose={() => setDialog(null)} />}
      {(dialog?.t === "move" || dialog?.t === "copy") && <FolderDialog title={dialog.t === "move" ? "Move to" : "Copy to"} action={dialog.t === "move" ? "Move" : "Copy"} start={path} exclude={dialog.items}
        onSubmit={async (d) => { if (dialog.t === "move") { if (dialog.items.some(isSystem)) askMove(dialog.items, d); else await doMove(dialog.items, d); } else { await api.copy(dialog.items, d); refresh(); say(`Copied to ${nameLabel(d)}`); } }} onClose={() => setDialog((d) => (d?.t === "clash" || d?.t === "system" ? d : null))} />}
      {dialog?.t === "clash" && <ConflictDialog onPick={(c) => doMove(dialog.items, dialog.dest, c)} onClose={() => setDialog(null)} />}
      {dialog?.t === "share" && <ShareDialog path={dialog.path} onClose={() => setDialog(null)} />}
      {dialog?.t === "purge" && <Confirm title={dialog.ids === "all" ? "Empty the trash?" : "Delete forever?"} action={dialog.ids === "all" ? "Empty trash" : "Delete forever"} onSubmit={async () => { if (dialog.ids === "all") await api.purgeAll(); else await api.purge(dialog.ids); refresh(); refreshMe(); }} onClose={() => setDialog(null)}>This cannot be undone.</Confirm>}
      {dialog?.t === "system" && <Confirm title={`${dialog.what[0].toUpperCase()}${dialog.what.slice(1)} a system item?`} action={`Yes, ${dialog.what} it`} onSubmit={async () => { const { go } = dialog; setTimeout(go); }} onClose={() => setDialog(null)}>This is outside your sites and home folders. The server, or a program on it, may stop working without it.</Confirm>}
      {dialog?.t === "unsaved" && <Confirm title="Leave without saving?" action="Discard changes" onSubmit={async () => { dirty.current = false; dialog.go(); }} onClose={() => setDialog(null)}>Your changes to <bdi>{baseOf(open)}</bdi> are not saved.</Confirm>}
      {toast && <div className="toast" role="status"><bdi>{toast.text}</bdi>{toast.act && <button className="text-btn" onClick={() => { toast.act!.run(); setToast(null); }}>{toast.act.label}</button>}</div>}
    </div>
  );
}

function Shares({ say }: { say: (s: string) => void }) {
  const [list, setList] = useState<Share[] | null>(null);
  const load = useCallback(() => { api.shares().then(setList, (e) => say(e.message)); }, [say]);
  useEffect(load, [load]);
  return <>
    <div className="bar"><h1>Shared links</h1></div>
    <div className="list">{list?.map((s) => <div key={s.token} className="row item"><Crate kind={kindOf(s.path, s.dir)} /><div className="two"><bdi title={folderLabel(s.path)}>{baseOf(s.path)}</bdi><small>{s.expires ? `Stops ${when(s.expires)}` : "Works until removed"}</small></div>
      <button className="btn small" onClick={async () => say((await copyText(shareURL(s))) ? "Link copied" : "The browser did not allow copying.")}><Copy size={15} />Copy link</button>
      <button className="btn small" onClick={() => api.unshare(s.token).then(() => { say("Link removed"); load(); }, (e) => say(e.message))}>Remove link</button></div>)}
      {list?.length === 0 && <div className="empty"><p>No links yet. Open the menu of a file and choose Share link.</p></div>}</div>
  </>;
}

function TrashView({ say, stamp, changed, purge }: { say: (s: string) => void; stamp: number; changed: () => void; purge: (ids: string[] | "all") => void }) {
  const [list, setList] = useState<TrashItem[] | null>(null);
  useEffect(() => { api.trash().then(setList, (e) => say(e.message)); }, [stamp, say]);
  return <>
    <div className="bar"><h1>Trash</h1><span className="grow" />{!!list?.length && <button className="btn small" onClick={() => purge("all")}>Empty trash</button>}</div>
    <div className="list">{list?.map((t) => <div key={t.id} className="row item"><EntryIcon e={t} /><div className="two"><bdi>{t.name}</bdi><small>From <bdi>{folderLabel(parentOf(t.path))}</bdi>, {when(t.deleted)}</small></div>
      <button className="btn small" onClick={() => api.restore([t.id]).then(() => { say("Restored"); changed(); }, (e) => say(e.message))}><Undo2 size={15} />Restore</button>
      <IconButton icon={Trash2} label={`Delete ${t.name} forever`} onClick={() => purge([t.id])} /></div>)}
      {list?.length === 0 && <div className="empty"><p>The trash is empty. Deleted items stay here for 30 days.</p></div>}</div>
  </>;
}
