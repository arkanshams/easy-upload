import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { Copy, FileUp, FolderUp, Star } from "lucide-react";
import { api, baseOf, folderLabel, join, shareURL, size, when, type Conflict, type Share } from "./api";
import { Modal, Tree } from "./ui";
import { fromInput, type Picked } from "./uploads";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

function useSubmit(run: () => Promise<unknown>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async (e?: FormEvent) => {
    e?.preventDefault();
    if (busy) return;
    setBusy(true); setError("");
    try { await run(); } catch (x) { setError(message(x)); setBusy(false); }
  };
  return { busy, error, submit };
}

const Problem = ({ text }: { text: string }) => (text ? <p className="problem" role="alert">{text}</p> : null);

export function NameDialog({ title, action, initial = "", onSubmit, onClose }: { title: string; action: string; initial?: string; onSubmit: (n: string) => Promise<unknown>; onClose: () => void }) {
  const [name, setName] = useState(initial);
  const bad = /[/\\]/.test(name) ? "Names cannot contain / or \\." : "";
  const { busy, error, submit } = useSubmit(async () => { await onSubmit(name.trim()); onClose(); });
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={submit}>
        <label className="field"><span>Name</span>
          <input autoFocus dir="auto" value={name} spellCheck={false} onChange={(e) => setName(e.target.value)}
            onFocus={(e) => { const dot = initial.lastIndexOf("."); e.target.setSelectionRange(0, dot > 0 ? dot : initial.length); }} />
        </label>
        <Problem text={bad || error} />
        <footer><button type="button" className="btn" onClick={onClose}>Cancel</button><button className="btn go" disabled={busy || !name.trim() || !!bad || name === initial}>{action}</button></footer>
      </form>
    </Modal>
  );
}

export function Confirm({ title, children, action, onSubmit, onClose }: { title: string; children: ReactNode; action: string; onSubmit: () => Promise<unknown>; onClose: () => void }) {
  const { busy, error, submit } = useSubmit(async () => { await onSubmit(); onClose(); });
  return (
    <Modal title={title} onClose={onClose}>
      <p>{children}</p><Problem text={error} />
      <footer><button className="btn" autoFocus onClick={onClose}>Cancel</button><button className="btn bad" disabled={busy} onClick={() => submit()}>{action}</button></footer>
    </Modal>
  );
}

/** Used for move and copy. */
export function FolderDialog({ title, action, start, exclude, onSubmit, onClose }: { title: string; action: string; start: string; exclude: string[]; onSubmit: (dest: string) => Promise<unknown>; onClose: () => void }) {
  const [dest, setDest] = useState(start);
  const { busy, error, submit } = useSubmit(async () => { await onSubmit(dest); onClose(); });
  return (
    <Modal title={title} onClose={onClose}>
      <div className="picker"><Tree current={dest} onPick={setDest} exclude={exclude} /></div>
      <Problem text={error} />
      <footer><span className="grow target"><bdi>{folderLabel(dest)}</bdi></span><button className="btn" onClick={onClose}>Cancel</button><button className="btn go" disabled={busy} onClick={() => submit()}>{action}</button></footer>
    </Modal>
  );
}

export function UploadDialog({ start, here, onDefault, onSubmit, onClose }: { start: string; here: string; onDefault: (p: string) => Promise<unknown>; onSubmit: (files: Picked[], dest: string) => void; onClose: () => void }) {
  const [files, setFiles] = useState<Picked[]>([]);
  const [dest, setDest] = useState(start);
  const [folder, setFolder] = useState("");
  const [error, setError] = useState("");
  const pickFiles = useRef<HTMLInputElement>(null), pickFolder = useRef<HTMLInputElement>(null);
  const sub = folder.split("/").map((s) => s.trim()).filter(Boolean).join("/");
  const bad = /\\|(^|\/)\.\.?(\/|$)/.test(sub) ? "Use plain folder names, separated by /." : "";
  const target = sub ? join(dest, sub) : dest;
  const total = files.reduce((n, f) => n + f.file.size, 0);
  const take = (e: React.ChangeEvent<HTMLInputElement>) => { if (e.target.files) { const n = fromInput(e.target.files); setFiles((f) => [...f, ...n]); } e.target.value = ""; };
  return (
    <Modal title="Upload" onClose={onClose} wide>
      <div className="upload-grid">
        <section>
          <h3>From this device</h3>
          <div className="pick-row">
            <button className="btn" onClick={() => pickFiles.current!.click()}><FileUp size={17} />Choose files</button>
            <button className="btn" onClick={() => pickFolder.current!.click()}><FolderUp size={17} />Choose folder</button>
          </div>
          <input ref={pickFiles} type="file" multiple hidden onChange={take} />
          <input ref={pickFolder} type="file" hidden onChange={take} {...{ webkitdirectory: "" }} />
          {files.length > 0 ? (
            <><ul className="picked">{files.slice(0, 200).map((f, i) => <li key={i}><bdi>{f.rel}</bdi><span>{size(f.file.size)}</span></li>)}</ul>
              <p className="soft">{files.length} {files.length === 1 ? "file" : "files"}, {size(total)} <button className="text-btn" onClick={() => setFiles([])}>Clear</button></p></>
          ) : <p className="soft">Nothing chosen yet. You can also drop files anywhere on the file list.</p>}
        </section>
        <section>
          <h3>To this folder</h3>
          <div className="places">
            <button type="button" className={dest === start ? "on" : ""} onClick={() => setDest(start)}><Star size={14} />Default folder</button>
            {here !== start && <button type="button" className={dest === here ? "on" : ""} onClick={() => setDest(here)}>Folder on screen</button>}
            {dest !== start && <button type="button" className="text-btn" onClick={() => onDefault(dest).then(() => setError(""), (e) => setError(message(e)))}>Make this the default</button>}
          </div>
          <div className="picker"><Tree key={dest === start || dest === here ? dest : "picked"} current={dest} onPick={setDest} /></div>
          <label className="field"><span>Create a new folder here (optional)</span><input dir="auto" value={folder} spellCheck={false} placeholder="releases/v2" onChange={(e) => setFolder(e.target.value)} /></label>
          <Problem text={bad || error} />
        </section>
      </div>
      <footer><span className="grow target"><bdi>{folderLabel(target)}</bdi></span><button className="btn" onClick={onClose}>Cancel</button>
        <button className="btn go" disabled={!files.length || !!bad} onClick={() => { onSubmit(files, target); onClose(); }}>Upload</button></footer>
    </Modal>
  );
}

export function ConflictDialog({ onPick, onClose }: { onPick: (c: Conflict) => Promise<unknown>; onClose: () => void }) {
  const [error, setError] = useState("");
  const go = (c: Conflict) => () => { onPick(c).then(onClose, (e) => setError(message(e))); };
  return (
    <Modal title="Some names are already taken" onClose={onClose}>
      <p>The destination already has items with the same names. Replaced items go to the trash.</p><Problem text={error} />
      <footer><button className="btn" onClick={go("skip")}>Skip those</button><button className="btn" onClick={go("replace")}>Replace</button><button className="btn go" onClick={go("keep")}>Keep both</button></footer>
    </Modal>
  );
}

export async function copyText(s: string) {
  try { await navigator.clipboard.writeText(s); return true; } catch { return false; }
}

export function ShareDialog({ path, onClose }: { path: string; onClose: () => void }) {
  const [hours, setHours] = useState(24);
  const [made, setMade] = useState<Share | null>(null);
  const [copied, setCopied] = useState(false);
  const { busy, error, submit } = useSubmit(async () => { const s = await api.share(path, hours); setMade(s); setCopied(await copyText(shareURL(s))); });
  return (
    <Modal title="Share link" onClose={onClose}>
      {made ? (
        <>
          <label className="field"><span>{copied ? "Copied to the clipboard" : "Copy this link"}</span>
            <div className="copy-row"><input readOnly value={shareURL(made)} onFocus={(e) => e.target.select()} /><button className="btn go" onClick={async () => setCopied(await copyText(shareURL(made)))}><Copy size={16} />Copy</button></div></label>
          <p className="soft">{made.expires ? `Stops working ${when(made.expires)}.` : "Works until you remove it under Shared links."}</p>
        </>
      ) : (
        <form onSubmit={submit}>
          <p>Anyone with the link can download <strong><bdi>{baseOf(path)}</bdi></strong> without signing in.</p>
          <label className="field"><span>Link works for</span>
            <select value={hours} onChange={(e) => setHours(+e.target.value)}><option value={1}>1 hour</option><option value={24}>1 day</option><option value={168}>7 days</option><option value={720}>30 days</option><option value={0}>Until I remove it</option></select></label>
          <Problem text={error} />
          <footer><button type="button" className="btn" onClick={onClose}>Cancel</button><button className="btn go" disabled={busy}>Create link</button></footer>
        </form>
      )}
    </Modal>
  );
}
