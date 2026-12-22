import { type FormEvent, useEffect, useState } from "react";
import { api, type Settings } from "./api";
import { errorText } from "./ui";

const MIB = 1024 * 1024;
const MAX_HOURS = 24 * 365;

interface Form {
  duration: string;
  unit: "days" | "hours";
  size: string;
}

function formFrom(s: Settings): Form {
  const days = s.retention_hours % 24 === 0;
  return {
    duration: String(days ? s.retention_hours / 24 : s.retention_hours),
    unit: days ? "days" : "hours",
    size: String(Math.round((s.max_storage_bytes / MIB) * 100) / 100),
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
  return out;
}

export function SettingsPage() {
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
    </>
  );
}
