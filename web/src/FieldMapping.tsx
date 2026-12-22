import { type FormEvent, useEffect, useState } from "react";
import { api, ApiError, type Integration, type Mapping, type Sample } from "./api";
import { errorText, when } from "./ui";

const FIELDS: { key: keyof Mapping; label: string; auto: string }[] = [
  { key: "title", label: "Title field", auto: "title or subject" },
  { key: "text", label: "Text field", auto: "message, text or body" },
  { key: "priority", label: "Priority field", auto: "default priority" },
  { key: "link", label: "Link field", auto: "no link" },
];

// Alertmanager groups alerts; what the group has in common is not always there,
// so each field has a fallback.
export const ALERTMANAGER: Mapping = {
  title: "commonAnnotations.summary|commonLabels.alertname|groupLabels.alertname",
  text: "commonAnnotations.description|commonAnnotations.summary|status",
  priority: "commonLabels.severity",
  link: "externalURL",
};

export function FieldMapping({ integration }: { integration: Integration }) {
  const [form, setForm] = useState<Mapping>(integration.mapping ?? {});
  const [sample, setSample] = useState<Sample | null>(null);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);
  const id = integration.id;

  useEffect(() => {
    let live = true;
    async function load() {
      try {
        const s = await api.sample(id);
        if (live) setSample(s);
      } catch (e) {
        if (!live) return;
        if (e instanceof ApiError && e.status === 404) setSample(null);
        else setError(errorText(e));
      }
    }
    void load();
    const t = setInterval(load, 5000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [id]);

  function set(next: Mapping) {
    setForm(next);
    setStatus("");
    setError("");
  }

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await api.setMapping(id, form);
      setForm(r.integration.mapping ?? {});
      setStatus("Fields saved. They apply to the messages received from now on.");
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="card" aria-label="Fields">
      <h2>Fields</h2>
      <p>
        Leave a field empty to have it detected, or write the path of a value in the payload, such as <code>alerts.0.labels.alertname</code>. Several
        paths separated by <code>|</code> are tried in order.
      </p>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      <form onSubmit={save} className="mapping">
        {FIELDS.map((f) => (
          <label key={f.key}>
            {f.label}
            <input
              list="payload-paths"
              value={form[f.key] ?? ""}
              placeholder={f.auto}
              maxLength={200}
              disabled={busy}
              onChange={(e) => set({ ...form, [f.key]: e.target.value })}
            />
          </label>
        ))}
        <datalist id="payload-paths">
          {sample?.fields.map((f) => (
            <option key={f.path} value={f.path}>
              {f.preview}
            </option>
          ))}
        </datalist>
        <div className="row">
          <button type="submit" disabled={busy}>
            Save fields
          </button>
          <button type="button" className="secondary" disabled={busy} onClick={() => set(ALERTMANAGER)}>
            Use Alertmanager fields
          </button>
        </div>
      </form>
      {status && <p role="status">{status}</p>}

      <h3>Last payload received</h3>
      {sample ? (
        <>
          <p className="muted">{when(sample.received_at)}. Kept as long as a message, and shown only here.</p>
          {sample.fields.length > 0 && (
            <table aria-label="Values in the last payload">
              <tbody>
                {sample.fields.map((f) => (
                  <tr key={f.path}>
                    <th scope="row">{f.path}</th>
                    <td>{f.preview}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <details>
            <summary>Show it as received</summary>
            <pre>{sample.body}</pre>
          </details>
        </>
      ) : (
        <p className="muted">Nothing yet. Send one message from your service, then choose the fields here.</p>
      )}
    </section>
  );
}
