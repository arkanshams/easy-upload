import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronRight, X, type LucideIcon } from "lucide-react";
import { api, join, kindOf, rootName, type Entry, type Kind } from "./api";

/** A file is a small shipping container; its colour is its type. Folders stay folder-shaped. */
export function Crate({ kind }: { kind: Kind }) {
  if (kind === "folder")
    return <svg className="crate k-folder" viewBox="0 0 28 20" aria-hidden><path d="M2 4.500A2.500 2.500 0 0 1 4.500 2h6l2.500 3h10.500A2.500 2.500 0 0 1 26 7.500v8a2.500 2.500 0 0 1-2.500 2.500h-19A2.500 2.500 0 0 1 2 15.500z" /></svg>;
  return <svg className={`crate k-${kind}`} viewBox="0 0 28 20" aria-hidden><rect x="1" y="2.500" width="26" height="15" rx="2" /><path className="ribs" d="M6 6v8M10 6v8M14 6v8M18 6v8M22 6v8" /></svg>;
}

export function IconButton({ icon: I, label, onClick, active, className = "" }: { icon: LucideIcon; label: string; onClick: (e: React.MouseEvent) => void; active?: boolean; className?: string }) {
  return <button type="button" className={`icon-btn ${className}`} aria-label={label} title={label} aria-pressed={active} onClick={onClick}><I size={18} /></button>;
}

export function Modal({ title, onClose, children, wide }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => { const d = ref.current!; if (!d.open) d.showModal(); return () => d.close(); }, []);
  return (
    <dialog ref={ref} className={wide ? "modal wide" : "modal"} aria-label={title}
      onCancel={(e) => { e.preventDefault(); onClose(); }}
      onMouseDown={(e) => { if (e.target === ref.current) onClose(); }}
      onKeyDown={(e) => e.stopPropagation()}>
      <div className="modal-in">
        <header><h2>{title}</h2><IconButton icon={X} label="Close" onClick={onClose} /></header>
        {children}
      </div>
    </dialog>
  );
}

export interface MenuItem { label: string; icon: LucideIcon; run: () => void; hint?: string; danger?: boolean; gap?: boolean }

export function Menu({ x, y, items, onClose }: { x: number; y: number; items: MenuItem[]; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: x, top: y });
  useLayoutEffect(() => {
    const r = ref.current!.getBoundingClientRect();
    setPos({ left: Math.max(8, Math.min(x, innerWidth - r.width - 8)), top: Math.max(8, Math.min(y, innerHeight - r.height - 8)) });
    ref.current!.querySelector("button")?.focus();
  }, [x, y]);
  useEffect(() => {
    const out = (e: Event) => { if (!ref.current?.contains(e.target as Node)) onClose(); };
    addEventListener("pointerdown", out, true); addEventListener("resize", onClose);
    return () => { removeEventListener("pointerdown", out, true); removeEventListener("resize", onClose); };
  }, [onClose]);
  const key = (e: React.KeyboardEvent) => {
    e.stopPropagation();
    const b = [...ref.current!.querySelectorAll("button")], i = b.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); onClose(); }
    if (e.key === "ArrowDown") { e.preventDefault(); b[(i + 1) % b.length].focus(); }
    if (e.key === "ArrowUp") { e.preventDefault(); b[(i - 1 + b.length) % b.length].focus(); }
  };
  return (
    <div ref={ref} className="menu" role="menu" style={pos} onKeyDown={key} onContextMenu={(e) => e.preventDefault()}>
      {items.map((m) => (
        <button key={m.label} role="menuitem" className={`${m.danger ? "danger" : ""} ${m.gap ? "gap" : ""}`} onClick={() => { onClose(); m.run(); }}>
          <m.icon size={16} /><span>{m.label}</span>{m.hint && <kbd>{m.hint}</kbd>}
        </button>
      ))}
    </div>
  );
}

interface TreeProps {
  current: string; onPick: (p: string) => void; stamp?: number;
  onDropOn?: (e: React.DragEvent, path: string) => void; exclude?: string[];
}

export function Tree(p: TreeProps) {
  return <ul className="tree" role="tree"><Branch path="" name={rootName()} depth={0} {...p} /></ul>;
}

function Branch({ path, name, depth, ...p }: TreeProps & { path: string; name: string; depth: number }) {
  const holds = path === "" || p.current === path || p.current.startsWith(path + "/");
  const [open, setOpen] = useState(holds);
  const [kids, setKids] = useState<Entry[] | null>(null);
  const [over, setOver] = useState(false);
  useEffect(() => { if (holds && p.current !== path) setOpen(true); }, [holds, p.current, path]);
  useEffect(() => {
    if (!open) return;
    let live = true;
    api.list(path).then((es) => { if (live) setKids(es.filter((e) => e.dir).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))); }, () => { if (live) setKids([]); });
    return () => { live = false; };
  }, [open, path, p.stamp]);
  if (p.exclude?.includes(path)) return null;
  const empty = kids?.length === 0 && path !== "";
  return (
    <li role="treeitem" aria-expanded={open} aria-selected={p.current === path}>
      <div className={`branch ${p.current === path ? "on" : ""} ${over ? "over" : ""}`} style={{ paddingInlineStart: 4 + depth * 14 }}
        onDragOver={p.onDropOn && ((e) => { e.preventDefault(); e.stopPropagation(); setOver(true); })}
        onDragLeave={() => setOver(false)}
        onDrop={p.onDropOn && ((e) => { setOver(false); p.onDropOn!(e, path); })}>
        <button type="button" className="twist" aria-label={open ? `Collapse ${name}` : `Expand ${name}`} style={{ visibility: empty ? "hidden" : undefined }} onClick={() => setOpen(!open)}><ChevronRight size={14} className={open ? "turned" : ""} /></button>
        <button type="button" className="branch-name" onClick={() => { p.onPick(path); setOpen(true); }}><Crate kind="folder" /><bdi>{name}</bdi></button>
      </div>
      {open && !!kids?.length && <ul role="group">{kids.map((k) => <Branch key={k.path} path={join(path, k.name)} name={k.name} depth={depth + 1} {...p} />)}</ul>}
    </li>
  );
}

export const EntryIcon = ({ e }: { e: { name: string; dir: boolean } }) => <Crate kind={kindOf(e.name, e.dir)} />;
