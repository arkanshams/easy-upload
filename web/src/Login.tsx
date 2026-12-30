import { useState, type FormEvent } from "react";
import { api } from "./api";

export function Login({ onDone }: { onDone: () => void }) {
  const [f, setF] = useState({ user: "", pass: "", code: "" });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value });
  const submit = async (e: FormEvent) => {
    e.preventDefault(); setBusy(true); setError("");
    try { await api.login(f.user, f.pass, f.code); onDone(); }
    catch (x) { setError(x instanceof Error ? x.message : String(x)); setF((v) => ({ ...v, code: "" })); }
    setBusy(false);
  };
  return (
    <main className="login">
      <div className="stack" aria-hidden>{Array.from({ length: 18 }, (_, i) => <i key={i} />)}</div>
      <form onSubmit={submit}>
        <h1>Barandaz</h1>
        <p className="soft">Sign in to reach your files.</p>
        <label className="field"><span>Username</span><input autoFocus required autoComplete="username" autoCapitalize="none" spellCheck={false} value={f.user} onChange={set("user")} /></label>
        <label className="field"><span>Password</span><input required type="password" autoComplete="current-password" value={f.pass} onChange={set("pass")} /></label>
        <label className="field"><span>6-digit code</span><input inputMode="numeric" autoComplete="one-time-code" maxLength={7} value={f.code} onChange={set("code")} /></label>
        {error && <p className="problem" role="alert">{error}</p>}
        <button className="btn go" disabled={busy}>{busy ? "Signing in" : "Sign in"}</button>
      </form>
    </main>
  );
}
