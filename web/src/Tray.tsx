import { useEffect, useState } from "react";
import { ChevronDown, ChevronUp, Pause, Play, RotateCw, X } from "lucide-react";
import { baseOf, folderLabel, parentOf, size, type Conflict } from "./api";
import { IconButton } from "./ui";
import { cancel, clearFinished, isActive, pause, resolveAll, resume, useUploads, type Upload } from "./uploads";

const CELLS = 24;
/** Each block is 1/24 of the file. The one being filled right now pulses. */
function Load({ u }: { u: Upload }) {
  const part = u.file.size ? u.sent / u.file.size : u.state === "done" ? 1 : 0;
  const full = Math.floor(part * CELLS + 1e-6);
  return <div className={`load s-${u.state}`} role="progressbar" aria-valuenow={Math.round(part * 100)} aria-label={baseOf(u.path)}>{Array.from({ length: CELLS }, (_, i) => <i key={i} className={i < full ? "full" : i === full && u.state === "sending" ? "now" : ""} />)}</div>;
}

const said: Record<Upload["state"], string> = { waiting: "Waiting", sending: "", paused: "Paused", conflict: "Name is taken", failed: "Failed", done: "Uploaded", skipped: "Skipped" };

export function Tray() {
  const ups = useUploads();
  const [open, setOpen] = useState(true);
  const settled = ups.length > 0 && ups.every((u) => u.state === "done" || u.state === "skipped");
  useEffect(() => { if (!settled) return; const id = setTimeout(clearFinished, 6000); return () => clearTimeout(id); }, [settled, ups.length]);
  if (!ups.length) return null;
  const active = ups.filter(isActive).length, clash = ups.filter((u) => u.state === "conflict"), failed = ups.filter((u) => u.state === "failed").length;
  const paused = ups.filter((u) => u.state === "paused").length;
  const finished = ups.filter((u) => u.state === "done").length;
  const title = active ? `Uploading ${active} ${active === 1 ? "file" : "files"}` : clash.length ? "Choose what to do" : failed ? `${failed} failed` : paused ? `${paused} paused` : `${finished} uploaded`;
  const order = [...ups].sort((a, b) => rank(a) - rank(b));
  const all: [Conflict, string][] = [["keep", "Keep both"], ["replace", "Replace"], ["skip", "Skip"]];
  return (
    <section className="tray" aria-label="Uploads">
      <header><h2 aria-live="polite">{title}</h2>
        {!active && finished > 0 && <button className="text-btn" onClick={clearFinished}>Clear finished</button>}
        <IconButton icon={open ? ChevronDown : ChevronUp} label={open ? "Collapse uploads" : "Expand uploads"} onClick={() => setOpen(!open)} /></header>
      {open && <>
        {clash.length > 1 && <div className="clash-all"><span>{clash.length} names are taken.</span>{all.map(([c, l]) => <button key={c} className="text-btn" onClick={() => resolveAll(c)}>{l} for all</button>)}</div>}
        <ul>{order.slice(0, 100).map((u) => (
          <li key={u.key}>
            <div className="up-top"><bdi className="up-name" title={u.path}>{baseOf(u.path)}</bdi>
              {u.state === "sending" && <IconButton icon={Pause} label="Pause" onClick={() => pause(u.key)} />}
              {u.state === "paused" && <IconButton icon={Play} label="Resume" onClick={() => resume(u.key)} />}
              {u.state === "failed" && <IconButton icon={RotateCw} label="Try again" onClick={() => resume(u.key)} />}
              {u.state !== "done" && u.state !== "skipped" && <IconButton icon={X} label="Cancel upload" onClick={() => cancel(u.key)} />}</div>
            <Load u={u} />
            <div className="up-note"><span>{u.error || said[u.state] || `${size(u.sent)} of ${size(u.file.size)}`}</span>
              {u.state === "conflict" ? <span className="choices">{all.map(([c, l]) => <button key={c} className="text-btn" onClick={() => resume(u.key, c)}>{l}</button>)}</span> : <bdi className="soft">{folderLabel(parentOf(u.path))}</bdi>}</div>
          </li>))}</ul>
      </>}
    </section>
  );
}
const rank = (u: Upload) => ({ conflict: 0, failed: 1, sending: 2, paused: 3, waiting: 4, skipped: 5, done: 6 })[u.state];
