import { useCallback, useEffect, useState } from "react";
import { api, ApiError, type CredentialResult, type Integration, type Message } from "./api";
import { Attachments } from "./Attachments";
import { freshCredentials } from "./fresh";
import { FieldMapping } from "./FieldMapping";
import { endpointFor, exampleFor, interimExample, protocolInfo } from "./protocols";
import { StyledText } from "./StyledText";
import { CodeBlock, CopyField, errorText, when } from "./ui";

export function IntegrationDetail({ id, onGone }: { id: string; onGone: () => void }) {
  const [integration, setIntegration] = useState<Integration | null>(null);
  const [fresh, setFresh] = useState<CredentialResult | null>(() => {
    const f = freshCredentials.get(id) ?? null;
    freshCredentials.delete(id);
    return f;
  });
  const [messages, setMessages] = useState<Message[]>([]);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [confirm, setConfirm] = useState<"rotate" | "delete" | null>(null);

  const load = useCallback(async () => {
    try {
      const [i, m] = await Promise.all([api.integration(id), api.messages(id)]);
      setIntegration(i.integration);
      setMessages(m.messages);
      setError("");
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) onGone();
      else setError(errorText(e));
    }
  }, [id, onGone]);

  useEffect(() => {
    void load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [load]);

  async function act(fn: () => Promise<void>) {
    setError("");
    setNotice("");
    try {
      await fn();
    } catch (e) {
      setError(errorText(e));
    }
  }

  if (!integration) {
    return error ? (
      <p role="alert" className="error">
        {error}
      </p>
    ) : (
      <p>Loading…</p>
    );
  }

  const info = protocolInfo(integration.protocol);
  const server = window.location.origin;
  const credential = fresh?.credential;
  return (
    <>
      <p>
        <a href="#/">← Integrations</a>
      </p>
      <h1>{integration.name}</h1>
      <p className="muted">
        {info?.label ?? integration.protocol} · {integration.enabled ? "Enabled" : "Disabled"} · last received{" "}
        {when(integration.last_received_at)}
        {integration.rotated_at ? ` · key rotated ${when(integration.rotated_at)}` : ""}
      </p>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      {notice && <p role="status">{notice}</p>}

      {fresh ? (
        <section className="card highlight" aria-label="New credential">
          <h2>Copy this credential now</h2>
          <p>It is shown once. Recapito keeps only a hash, so it cannot show it again. Rotate the key if you lose it.</p>
          <CopyField label="Credential" value={fresh.credential} secret />
          <button type="button" className="secondary" onClick={() => setFresh(null)}>
            I have copied it
          </button>
        </section>
      ) : (
        <p className="muted">
          Credential ending in <code>{integration.credential_hint}</code>. It cannot be shown again; rotate the key for a new one.
        </p>
      )}

      <section className="card" aria-label="How to send">
        <h2>Send to this integration</h2>
        <CopyField label="Address" value={endpointFor(integration.protocol, server, credential, integration.topic)} />
        {info && (
          <>
            <p>{info.summary}</p>
            <p>
              <strong>Request:</strong> {info.endpoint.replace("{server}", server)}
              <br />
              <strong>Credential:</strong> {info.auth}
            </p>
            <CodeBlock label={`${info.label} example`} code={exampleFor(integration.protocol, server, credential, integration.topic)} />
          </>
        )}
        <CodeBlock label="Shared endpoint, works for any integration" code={interimExample(server, credential)} />
        {info && (
          <>
            <h3>Supported fields</h3>
            <table>
              <tbody>
                {info.fields.map((f) => (
                  <tr key={f.name}>
                    <th scope="row">
                      <code>{f.name}</code>
                    </th>
                    <td>{f.note}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="muted">{info.unsupported}</p>
          </>
        )}
      </section>

      {integration.protocol === "webhook" && <FieldMapping integration={integration} />}

      <section className="card" aria-label="Manage">
        <h2>Manage</h2>
        <div className="row">
          <button
            type="button"
            onClick={() =>
              act(async () => {
                await api.test(id);
                setNotice("Test message sent. It appears in the history below.");
                await load();
              })
            }
          >
            Send test message
          </button>
          <button
            type="button"
            className="secondary"
            onClick={() =>
              act(async () => {
                const r = await api.setEnabled(id, !integration.enabled);
                setIntegration(r.integration);
              })
            }
          >
            {integration.enabled ? "Disable" : "Enable"}
          </button>
          <button type="button" className="secondary" onClick={() => setConfirm("rotate")}>
            Rotate key
          </button>
          <button type="button" className="danger" onClick={() => setConfirm("delete")}>
            Revoke and delete
          </button>
        </div>
        {confirm === "rotate" && (
          <div role="alertdialog" aria-label="Confirm rotate" className="confirm">
            <p>The current credential stops working at once. Senders must be updated with the new one.</p>
            <button
              type="button"
              onClick={() =>
                act(async () => {
                  const r = await api.rotate(id);
                  setFresh(r);
                  setConfirm(null);
                  await load();
                })
              }
            >
              Rotate now
            </button>
            <button type="button" className="secondary" onClick={() => setConfirm(null)}>
              Cancel
            </button>
          </div>
        )}
        {confirm === "delete" && (
          <div role="alertdialog" aria-label="Confirm delete" className="confirm">
            <p>The credential is revoked and the integration removed, with its messages here and on every phone. This cannot be undone.</p>
            <button
              type="button"
              className="danger"
              onClick={() =>
                act(async () => {
                  await api.remove(id);
                  onGone();
                })
              }
            >
              Revoke and delete
            </button>
            <button type="button" className="secondary" onClick={() => setConfirm(null)}>
              Cancel
            </button>
          </div>
        )}
      </section>

      <section aria-label="History">
        <h2>History</h2>
        {messages.length === 0 ? (
          <p className="muted">Nothing received yet. Send a test message or use the example above.</p>
        ) : (
          <ul className="messages">
            {messages.map((m) => (
              <MessageRow key={m.id} m={m} />
            ))}
          </ul>
        )}
      </section>
    </>
  );
}

/** Message fields are rendered as React text children, never as markup; StyledText adds the styles and Attachments the files. */
export function MessageRow({ m }: { m: Message }) {
  return (
    <li>
      <time className="msg-time" dateTime={m.received_at}>
        {when(m.received_at)}
      </time>
      <div className="msg-body">
        <strong>{m.title || "(no title)"}</strong>
        <p className="msg-text">
          <StyledText text={m.text} styles={m.styles} />
        </p>
        {m.attachments && m.attachments.length > 0 && <Attachments files={m.attachments} />}
        <p className={m.priority.mapped === "urgent" ? "msg-priority urgent" : "msg-priority"}>priority {m.priority.mapped}</p>
        {m.metadata?.tags && m.metadata.tags.length > 0 && <p className="muted">Tags: {m.metadata.tags.join(", ")}</p>}
        {m.metadata?.click_url && <p className="muted">Link: {m.metadata.click_url}</p>}
        {m.metadata?.fallback_notices?.map((n, i) => (
          <p key={i} className="muted">
            Not applied: {n}
          </p>
        ))}
      </div>
    </li>
  );
}
