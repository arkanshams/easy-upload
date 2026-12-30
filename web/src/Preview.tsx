import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { Download, Eye, Maximize2, Minimize2, Pencil, Save, X } from "lucide-react";
import { api, ApiError, baseOf, kindOf, rawURL } from "./api";
import { Crate, IconButton, Modal } from "./ui";

const Editor = lazy(() => import("./Editor"));
const Markdown = lazy(() => import("./Markdown"));

interface Props { path: string; stamp: number; wide: boolean; onWide: () => void; onClose: () => void; onDirty: (d: boolean) => void; onSaved: () => void; toast: (s: string) => void }

export function Preview({ path, stamp, wide, onWide, onClose, onDirty, onSaved, toast }: Props) {
  const name = baseOf(path), kind = kindOf(name);
  const media = ["image", "video", "audio", "pdf"].includes(kind);
  const [doc, setDoc] = useState<{ content: string; version: string } | null>(null);
  const [problem, setProblem] = useState("");
  const [reading, setReading] = useState(kind === "markdown");
  const [dirty, setDirty] = useState(false);
  const [clash, setClash] = useState(false);
  const [round, setRound] = useState(0);
  const text = useRef(""), version = useRef(""), saving = useRef(false);
  const mark = useCallback((d: boolean) => { setDirty(d); onDirty(d); }, [onDirty]);

  useEffect(() => {
    if (media) return;
    let live = true;
    api.text(path).then((d) => { if (!live) return; text.current = d.content; version.current = d.version; setDoc(d); setProblem(""); mark(false); }, (e) => { if (live) setProblem(e.message); });
    return () => { live = false; };
  }, [path, media, round, mark]);
  useEffect(() => () => onDirty(false), [onDirty]);

  const save = async (force = false) => {
    if (saving.current) return;
    saving.current = true;
    const sending = text.current;
    try {
      const r = await api.save(path, sending, force ? "" : version.current);
      version.current = r.version; setClash(false);
      mark(text.current !== sending); // typing during the save stays unsaved
      toast("Saved"); onSaved();
    } catch (e) {
      if (e instanceof ApiError && e.code === "changed") setClash(true); else toast((e as Error).message);
    }
    saving.current = false;
  };
  const toggleReading = () => { if (!reading) setDoc((d) => d && { ...d, content: text.current }); setReading(!reading); };

  return (
    <aside className="preview" aria-label={`Preview of ${name}`}>
      <header>
        <Crate kind={kind} /><h2 title={path}><bdi>{name}</bdi></h2>{dirty && <span className="unsaved">Unsaved</span>}
        {doc && kind === "markdown" && <IconButton icon={reading ? Pencil : Eye} label={reading ? "Edit" : "Read"} onClick={toggleReading} />}
        {doc && <button className="btn go small" disabled={!dirty} onClick={() => save()} title="Save (Ctrl+S)"><Save size={15} />Save</button>}
        <a className="icon-btn" href={rawURL(path, true)} aria-label="Download" title="Download"><Download size={18} /></a>
        <IconButton icon={wide ? Minimize2 : Maximize2} label={wide ? "Show file list" : "Fill window"} onClick={onWide} className="only-wide" />
        <IconButton icon={X} label="Close preview" onClick={onClose} />
      </header>
      <div className="preview-body">
        {kind === "image" && <div className="stage"><img src={`${rawURL(path)}&v=${stamp}`} alt={name} /></div>}
        {kind === "video" && <div className="stage"><video src={rawURL(path)} controls /></div>}
        {kind === "audio" && <div className="stage"><audio src={rawURL(path)} controls /></div>}
        {kind === "pdf" && <iframe src={rawURL(path)} title={name} />}
        {problem && <div className="empty"><Crate kind={kind} /><p>{problem}</p><a className="btn go" href={rawURL(path, true)}>Download</a></div>}
        {!media && !problem && <Suspense fallback={<p className="empty soft">Opening</p>}>
          {doc && (reading ? <Markdown source={doc.content} /> : <Editor key={round} name={name} initial={doc.content} onChange={(s) => { text.current = s; if (!dirty) mark(true); }} onSave={() => save()} />)}
        </Suspense>}
      </div>
      {clash && <Modal title="This file changed on the server" onClose={() => setClash(false)}>
        <p>Someone or something saved <bdi>{name}</bdi> after you opened it. Saving now would overwrite that version.</p>
        <footer><button className="btn" onClick={() => { setClash(false); setDoc(null); setRound(round + 1); }}>Discard mine and reload</button><button className="btn bad" onClick={() => save(true)}>Overwrite it</button></footer>
      </Modal>}
    </aside>
  );
}
