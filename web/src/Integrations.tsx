import { useEffect, useState, type FormEvent } from "react";
import { api, type Integration, type Protocol } from "./api";
import { freshCredentials } from "./fresh";
import { PROTOCOLS, protocolInfo } from "./protocols";
import { errorText, when } from "./ui";

export function Integrations() {
  const [list, setList] = useState<Integration[] | null>(null);
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [protocol, setProtocol] = useState<Protocol>("ntfy");
  const [topic, setTopic] = useState("");
  const [busy, setBusy] = useState(false);
  const info = protocolInfo(protocol);

  useEffect(() => {
    api
      .integrations()
      .then((r) => setList(r.integrations))
      .catch((e) => setError(errorText(e)));
  }, []);

  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await api.createIntegration(name, protocol, info?.needsTopic ? topic : "");
      // The credential exists only in this response; hand it to the detail view in memory.
      freshCredentials.set(r.integration.id, r);
      window.location.hash = `/integrations/${encodeURIComponent(r.integration.id)}`;
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <h1>Integrations</h1>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      <div className="layout">
        <div>
          {list === null && !error ? (
            <p>Loading…</p>
          ) : list && list.length === 0 ? (
            <p className="muted">No integrations yet. Create one below, then point a sender at its address.</p>
          ) : (
            list && (
              <table>
                <thead>
                  <tr>
                    <th>Name</th>
                    <th>Protocol</th>
                    <th>Status</th>
                    <th>Last received</th>
                  </tr>
                </thead>
                <tbody>
                  {list.map((i) => (
                    <tr key={i.id}>
                      <td>
                        <a href={`#/integrations/${encodeURIComponent(i.id)}`}>{i.name}</a>
                      </td>
                      <td>{protocolInfo(i.protocol)?.label ?? i.protocol}</td>
                      <td>{i.enabled ? "Enabled" : "Disabled"}</td>
                      <td>{when(i.last_received_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )
          )}
        </div>

        <form onSubmit={create} className="card">
          <h2>New integration</h2>
          <label>
            Name
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Uptime Kuma" required maxLength={100} />
          </label>
          <fieldset>
            <legend>Protocol</legend>
            {PROTOCOLS.map((p) => (
              <label key={p.id} className="radio">
                <input type="radio" name="protocol" value={p.id} checked={protocol === p.id} onChange={() => setProtocol(p.id)} />
                <span>
                  <strong>{p.label}</strong>
                  <span className="muted"> {p.summary}</span>
                </span>
              </label>
            ))}
          </fieldset>
          {info?.needsTopic && (
            <label>
              Topic
              <input
                value={topic}
                onChange={(e) => setTopic(e.target.value)}
                placeholder="alerts"
                required
                pattern="[A-Za-z0-9_\-]{1,64}"
              />
              <span className="muted">Letters, digits, underscore and hyphen.</span>
            </label>
          )}
          <button type="submit" disabled={busy}>
            {busy ? "Creating…" : "Create integration"}
          </button>
        </form>
      </div>
    </>
  );
}
