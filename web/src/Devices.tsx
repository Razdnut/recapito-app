import { useCallback, useEffect, useState } from "react";
import { api, type Device, type PairingToken } from "./api";
import { CopyField, errorText, QrZoom, when } from "./ui";

export function Devices() {
  const [devices, setDevices] = useState<Device[] | null>(null);
  const [pairing, setPairing] = useState<PairingToken | null>(null);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setDevices((await api.devices()).devices);
    } catch (e) {
      setError(errorText(e));
    }
  }, []);

  useEffect(() => {
    void load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [load]);

  async function pair() {
    setError("");
    try {
      setPairing(await api.pairingToken());
    } catch (e) {
      setError(errorText(e));
    }
  }

  async function revoke(id: string) {
    setError("");
    try {
      await api.revokeDevice(id);
      setConfirm(null);
      await load();
    } catch (e) {
      setError(errorText(e));
    }
  }

  async function allowCreating(id: string, allowed: boolean) {
    setError("");
    try {
      await api.allowCreating(id, allowed);
      await load();
    } catch (e) {
      setError(errorText(e));
    }
  }

  const expired = pairing ? new Date(pairing.expires_at).getTime() <= Date.now() : false;
  return (
    <>
      <h1>Phones</h1>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      <section className="card" aria-label="Pair a phone">
        <h2>Pair a phone</h2>
        <p>Create a pairing code, then scan it in the Recapito Android app or type the address and code. A code works once and expires in minutes.</p>
        <button type="button" onClick={pair}>
          {pairing ? "Create a new code" : "Create pairing code"}
        </button>
        {pairing && (
          <div className="pairing">
            <QrZoom payload={pairing.qr_payload} />
            <div>
              <p className="warn">The QR code and the code below let anyone who sees them pair a phone. Do not share them.</p>
              <CopyField label="Server address" value={pairing.server_url} />
              <CopyField label="Pairing code" value={pairing.pairing_token} secret />
              <p className="muted">{expired ? "This code has expired. Create a new one." : `Expires ${when(pairing.expires_at)}.`}</p>
            </div>
          </div>
        )}
      </section>

      <h2>Paired phones</h2>
      <p className="muted">A phone reads messages. Tick Can manage to let one also create integrations from the app, see their new credentials, and delete any integration.</p>
      {devices === null && !error ? (
        <p>Loading…</p>
      ) : devices && devices.length === 0 ? (
        <p className="muted">No phones are paired.</p>
      ) : (
        devices && (
          <table>
            <thead>
              <tr>
                <th>Name</th>
                <th className="wide-only">Paired</th>
                <th>Last seen</th>
                <th>Connection</th>
                <th>Can manage</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {devices.map((d) => (
                <tr key={d.id}>
                  <td>{d.name}</td>
                  <td className="wide-only">{when(d.created_at)}</td>
                  <td>{when(d.last_seen_at)}</td>
                  <td>{d.connected ? "Connected" : "Offline"}</td>
                  <td>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={d.can_create_integrations}
                        onChange={(e) => allowCreating(d.id, e.target.checked)}
                        aria-label={`Let ${d.name} create and delete integrations`}
                      />
                    </label>
                  </td>
                  <td>
                    {confirm === d.id ? (
                      <>
                        <button type="button" className="danger" onClick={() => revoke(d.id)}>
                          Confirm revoke {d.name}
                        </button>{" "}
                        <button type="button" className="secondary" onClick={() => setConfirm(null)}>
                          Cancel
                        </button>
                      </>
                    ) : (
                      <button type="button" className="danger" onClick={() => setConfirm(d.id)}>
                        Revoke
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )
      )}
    </>
  );
}
