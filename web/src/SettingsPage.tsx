import { type FormEvent, useEffect, useState } from "react";
import { api, type Settings } from "./api";
import { chooseSnow, useSnowChoice } from "./Snow";
import { inSnowSeason } from "./snowfall";
import { chooseTheme, savedTheme, THEMES } from "./theme";
import { errorText } from "./ui";

const MIB = 1024 * 1024;
const MAX_HOURS = 24 * 365;
const MAX_FILE_MIB = 25;

interface Form {
  duration: string;
  unit: "days" | "hours";
  size: string;
  file: string;
}

const mibText = (bytes: number) => String(Math.round((bytes / MIB) * 100) / 100);

function formFrom(s: Settings): Form {
  const days = s.retention_hours % 24 === 0;
  return {
    duration: String(days ? s.retention_hours / 24 : s.retention_hours),
    unit: days ? "days" : "hours",
    size: mibText(s.max_storage_bytes),
    file: mibText(s.max_attachment_bytes),
  };
}

/**
 * The fields that differ from what the server holds. A value nobody touched is
 * not sent: storing it would turn a default into a choice, and round a limit
 * that was set to the byte through the API.
 */
function changes(form: Form, saved: Settings): Partial<Settings> | string {
  const was = formFrom(saved);
  const out: Partial<Settings> = {};
  const hours = Number(form.duration) * (form.unit === "days" ? 24 : 1);
  if (!/^\d+$/.test(form.duration.trim()) || hours < 1 || hours > MAX_HOURS) return "Keep messages for a whole number, from 1 hour to 365 days.";
  if (hours !== saved.retention_hours) out.retention_hours = hours;
  if (form.size !== was.size) {
    const mib = Number(form.size);
    if (!/^\d+$/.test(form.size.trim()) || mib < 1 || !Number.isSafeInteger(mib * MIB)) return "The storage limit must be a whole number of MiB, at least 1.";
    out.max_storage_bytes = mib * MIB;
  }
  if (form.file !== was.file) {
    const mib = Number(form.file);
    if (!/^\d+$/.test(form.file.trim()) || mib > MAX_FILE_MIB) return `The largest file must be a whole number of MiB, from 0 to ${MAX_FILE_MIB}.`;
    out.max_attachment_bytes = mib * MIB;
  }
  return out;
}

function Appearance() {
  const [theme, setTheme] = useState(savedTheme);
  const snow = useSnowChoice();
  return (
    <section className="card" aria-label="Appearance">
      <h2>Appearance</h2>
      <p>Kept in this browser only. Light or dark follows your system.</p>
      <fieldset className="themes">
        <legend>Theme</legend>
        {THEMES.map((t) => (
          <label key={t.id} className="radio">
            <input
              type="radio"
              name="theme"
              checked={theme === t.id}
              onChange={() => {
                chooseTheme(t.id);
                setTheme(t.id);
              }}
            />
            <span className="swatch" data-theme={t.id} aria-hidden="true" />
            <span>
              {t.name} <span className="muted">{t.note}</span>
            </span>
          </label>
        ))}
      </fieldset>
      {inSnowSeason(new Date()) && (
        <label className="check">
          <input type="checkbox" checked={snow} onChange={(e) => chooseSnow(e.target.checked)} />
          <span>
            Snow <span className="muted">Falls behind the page until 6 January</span>
          </span>
        </label>
      )}
    </section>
  );
}

export function SettingsPage({ version }: { version: string }) {
  const [saved, setSaved] = useState<Settings | null>(null);
  const [form, setForm] = useState<Form | null>(null);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const [confirm, setConfirm] = useState<Partial<Settings> | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api
      .settings()
      .then((s) => {
        setSaved(s);
        setForm(formFrom(s));
      })
      .catch((e) => setError(errorText(e)));
  }, []);

  function edit(part: Partial<Form>) {
    setForm((f) => f && { ...f, ...part });
    setConfirm(null);
    setStatus("");
    setError("");
  }

  async function save(change: Partial<Settings>) {
    setBusy(true);
    setError("");
    try {
      const s = await api.updateSettings(change);
      setSaved(s);
      setForm(formFrom(s));
      setStatus("Settings saved.");
    } catch (e) {
      setError(errorText(e));
    } finally {
      setConfirm(null);
      setBusy(false);
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!form || !saved) return;
    setStatus("");
    const change = changes(form, saved);
    if (typeof change === "string") return setError(change);
    setError("");
    if (Object.keys(change).length === 0) return setStatus("Nothing to save.");
    const less = (change.retention_hours ?? Infinity) < saved.retention_hours || (change.max_storage_bytes ?? Infinity) < saved.max_storage_bytes;
    if (less) setConfirm(change);
    else void save(change);
  }

  return (
    <>
      <h1>Settings</h1>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      {!form ? (
        !error && <p>Loading…</p>
      ) : (
        <form className="card settings" aria-label="Message storage" onSubmit={submit} noValidate>
          <h2>Message storage</h2>
          <p>The server deletes a message when it reaches this age. A phone that was offline can catch up on anything the server still keeps.</p>
          <div className="row">
            <label>
              Keep messages for
              <input inputMode="numeric" value={form.duration} disabled={busy} onChange={(e) => edit({ duration: e.target.value })} />
            </label>
            <label>
              Unit
              <select value={form.unit} disabled={busy} onChange={(e) => edit({ unit: e.target.value as Form["unit"] })}>
                <option value="days">days</option>
                <option value="hours">hours</option>
              </select>
            </label>
          </div>
          <label>
            Storage limit (MiB)
            <input inputMode="numeric" value={form.size} disabled={busy} onChange={(e) => edit({ size: e.target.value })} />
          </label>
          <p className="muted">When messages reach this size, the oldest are deleted first, even before their time. The database file is somewhat larger than this.</p>
          <label>
            Largest file (MiB)
            <input inputMode="numeric" value={form.file} disabled={busy} onChange={(e) => edit({ file: e.target.value })} />
          </label>
          <p className="muted">
            A larger file is left out and the message says so. 0 keeps no files. Files count towards the storage limit and are deleted with their message; the files of one message can take up to a quarter of the limit.
          </p>
          {confirm ? (
            <div className="confirm">
              <p>Messages beyond the new limits are deleted from the server at once. This cannot be undone.</p>
              <button type="button" className="danger" disabled={busy} onClick={() => save(confirm)}>
                Save and delete
              </button>
              <button type="button" className="secondary" disabled={busy} onClick={() => setConfirm(null)}>
                Cancel
              </button>
            </div>
          ) : (
            <button type="submit" disabled={busy}>
              Save settings
            </button>
          )}
          {status && <p role="status">{status}</p>}
        </form>
      )}
      <Appearance />
      <section className="card" aria-label="Version">
        <h2>Version</h2>
        <p>
          This server runs Recapito <code>{version}</code>.
        </p>
      </section>
    </>
  );
}
