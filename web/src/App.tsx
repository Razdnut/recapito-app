import { useCallback, useEffect, useState } from "react";
import { api, ApiError, type SessionInfo } from "./api";
import { Brand } from "./Brand";
import { Devices } from "./Devices";
import { IntegrationDetail } from "./IntegrationDetail";
import { Integrations } from "./Integrations";
import { Login } from "./Login";
import { SettingsPage } from "./SettingsPage";

function useHash(): [string, (h: string) => void] {
  const [hash, setHash] = useState(() => window.location.hash.replace(/^#/, "") || "/");
  useEffect(() => {
    const on = () => setHash(window.location.hash.replace(/^#/, "") || "/");
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return [hash, (h) => (window.location.hash = h)];
}

export function App() {
  const [session, setSession] = useState<SessionInfo | null | undefined>(undefined);
  const [hash, go] = useHash();

  useEffect(() => {
    api
      .session()
      .then(setSession)
      .catch((e) => {
        if (e instanceof ApiError && e.status === 429) setSession(null);
        else setSession(null);
      });
  }, []);

  const signOut = useCallback(async () => {
    try {
      await api.logout();
    } finally {
      setSession(null);
      go("/");
    }
  }, [go]);

  if (session === undefined) return <p className="center">Loading…</p>;
  if (session === null) return <Login onSignedIn={setSession} />;

  const integrationId = /^\/integrations\/(.+)$/.exec(hash)?.[1];
  const onPhones = hash === "/phones";
  const onSettings = hash === "/settings";
  return (
    <>
      <header className="top">
        <strong>
          <Brand />
        </strong>
        <nav aria-label="Main">
          <a href="#/" aria-current={!onPhones && !onSettings ? "page" : undefined}>
            Integrations
          </a>
          <a href="#/phones" aria-current={onPhones ? "page" : undefined}>
            Phones
          </a>
          <a href="#/settings" aria-current={onSettings ? "page" : undefined}>
            Settings
          </a>
        </nav>
        <span className="who">{session.admin.username}</span>
        <button type="button" className="secondary" onClick={signOut}>
          Sign out
        </button>
      </header>
      <main>
        {onPhones ? (
          <Devices />
        ) : onSettings ? (
          <SettingsPage version={session.server_version} />
        ) : integrationId ? (
          <IntegrationDetail key={integrationId} id={decodeURIComponent(integrationId)} onGone={() => go("/")} />
        ) : (
          <Integrations />
        )}
      </main>
    </>
  );
}
