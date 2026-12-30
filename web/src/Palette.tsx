import { useEffect, useMemo, useRef, useState } from "react";
import type { LucideIcon } from "lucide-react";
import { CornerDownRight } from "lucide-react";
import { api, folderLabel, parentOf, type Entry } from "./api";
import { EntryIcon } from "./ui";

export interface Command { label: string; icon: LucideIcon; run: () => void; hint?: string }

export function Palette({ commands, near, onPath, onOpen, onClose }: { commands: Command[]; near: string; onPath: (p: string) => void; onOpen: (e: Entry) => void; onClose: () => void }) {
  const [text, setText] = useState("");
  const [found, setFound] = useState<{ q: string; entries: Entry[]; partial?: boolean }>({ q: "", entries: [] });
  const [at, setAt] = useState(0);
  const ref = useRef<HTMLDialogElement>(null), listRef = useRef<HTMLUListElement>(null);
  const q = text.trim().toLowerCase();
  useEffect(() => { const d = ref.current!; if (!d.open) d.showModal(); return () => d.close(); }, []);
  useEffect(() => {
    setAt(0);
    if (!q || q.startsWith("/")) { setFound({ q: "", entries: [] }); return; }
    let live = true;
    const id = setTimeout(() => api.search(q, near).then((r) => { if (live) setFound({ q, ...r }); }, () => {}), 160);
    return () => { live = false; clearTimeout(id); };
  }, [q, near]);
  const rows = useMemo(() => [
    ...(q.startsWith("/") ? [{ key: "path", icon: <CornerDownRight size={17} />, label: `Go to ${text.trim()}`, note: "", go: () => onPath(text.trim().replace(/^\/+|\/+$/g, "")) }] : []),
    ...commands.filter((c) => c.label.toLowerCase().includes(q)).map((c) => ({ key: "c" + c.label, icon: <c.icon size={17} />, label: c.label, note: c.hint ?? "", go: c.run })),
    ...found.entries.map((e) => ({ key: "f" + e.path, icon: <EntryIcon e={e} />, label: e.name, note: folderLabel(parentOf(e.path)), go: () => onOpen(e) })),
  ], [commands, found, q, text, onOpen, onPath]);
  useEffect(() => { listRef.current?.children[at]?.scrollIntoView({ block: "nearest" }); }, [at]);
  const pick = (i: number) => { const r = rows[i]; if (r) { onClose(); r.go(); } };
  return (
    <dialog ref={ref} className="palette" aria-label="Search files and commands" onCancel={(e) => { e.preventDefault(); onClose(); }} onMouseDown={(e) => { if (e.target === ref.current) onClose(); }}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.key === "ArrowDown") { e.preventDefault(); setAt((i) => Math.min(i + 1, rows.length - 1)); }
        if (e.key === "ArrowUp") { e.preventDefault(); setAt((i) => Math.max(i - 1, 0)); }
        if (e.key === "Enter") { e.preventDefault(); pick(at); }
      }}>
      <input autoFocus dir="auto" placeholder="Search, run a command, or type a /path" value={text} onChange={(e) => setText(e.target.value)} role="combobox" aria-expanded aria-controls="palette-list" aria-activedescendant={rows[at] ? `p${at}` : undefined} />
      <ul id="palette-list" role="listbox" ref={listRef}>
        {rows.map((r, i) => <li key={r.key} id={`p${i}`} role="option" aria-selected={i === at} onMouseMove={() => setAt(i)} onClick={() => pick(i)}><span className="p-icon">{r.icon}</span><bdi className="p-label">{r.label}</bdi><bdi className="p-note">{r.note}</bdi></li>)}
        {found.partial && found.q === q && <li className="none">There may be more. Open a closer folder and search again.</li>}
        {!rows.length && <li className="none">{found.q === q ? `Nothing is named “${text.trim()}”.` : "Searching"}</li>}
      </ul>
    </dialog>
  );
}
