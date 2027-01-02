// @vitest-environment jsdom
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import type { Integration, Message, Sample, Settings } from "./api";
import { Snow } from "./Snow";
import { savedTheme } from "./theme";

interface Call {
  method: string;
  path: string;
  csrf: string | null;
  body: unknown;
}

// A stand-in for the server's admin API shapes (docs/private-api.md section 6),
// with the failures the real server produces.
function fakeServer(opts: { loggedIn?: boolean; messages?: Message[]; settings?: Settings; sample?: Sample } = {}) {
  const calls: Call[] = [];
  let loggedIn = opts.loggedIn ?? false;
  const integrations: Integration[] = [];
  const messages = opts.messages ?? [];
  let settings = opts.settings ?? { retention_hours: 168, max_storage_bytes: 268435456, max_attachment_bytes: 10485760 };
  let n = 0;
  let canCreate = false;
  const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  const mk = (name: string, protocol: Integration["protocol"], topic?: string): Integration => ({
    id: `int_${++n}`, name, protocol, topic, enabled: true, credential_hint: "ab12", created_at: "2026-12-21T08:00:00Z",
  });
  const fetchFn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    const method = init?.method ?? "GET";
    const headers = (init?.headers ?? {}) as Record<string, string>;
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, path, csrf: headers["X-CSRF-Token"] ?? null, body });
    if (path === "/api/v1/admin/login") {
      if (body.password !== "correct-horse-battery") return json(401, { error: { code: "invalid_credentials", message: "Username or password is not correct." } });
      loggedIn = true;
      return json(200, { admin: { username: "admin" }, csrf_token: "csrf-1", server_version: "1.2.3" });
    }
    if (!loggedIn) return json(401, { error: { code: "unauthorized", message: "Authentication is required or the credential is not valid." } });
    if (path === "/api/v1/admin/session") return json(200, { admin: { username: "admin" }, csrf_token: "csrf-1", server_version: "1.2.3" });
    if (path === "/api/v1/admin/integrations" && method === "GET") return json(200, { integrations });
    if (path === "/api/v1/admin/integrations" && method === "POST") {
      const i = mk(body.name, body.protocol, body.topic);
      integrations.push(i);
      return json(201, { integration: i, credential: "rcp_src_SECRETVALUE1", ingest_url: "x", example: "x" });
    }
    const w = /^\/api\/v1\/admin\/integrations\/([^/]+)\/(mapping|sample)$/.exec(path);
    if (w) {
      if (w[2] === "sample") return opts.sample ? json(200, opts.sample) : json(404, { error: { code: "not_found", message: "Not found." } });
      const i = integrations.find((x) => x.id === w[1])!;
      i.mapping = body;
      return json(200, { integration: i });
    }
    const m = /^\/api\/v1\/admin\/integrations\/([^/]+)(\/\w+)?$/.exec(path);
    if (m) {
      const i = integrations.find((x) => x.id === m[1]);
      if (!i) return json(404, { error: { code: "not_found", message: "Not found." } });
      if (m[2] === "/rotate") return json(200, { integration: i, credential: "rcp_src_ROTATEDVALUE2", ingest_url: "x", example: "x" });
      if (m[2] === "/test") return json(201, { id: "msg_t", cursor: 1 });
      if (method === "DELETE") return new Response(null, { status: 204 });
      return json(200, { integration: i });
    }
    if (path === "/api/v1/admin/settings") {
      if (method === "PATCH") settings = { ...settings, ...body };
      return json(200, settings);
    }
    if (path.startsWith("/api/v1/messages")) return json(200, { messages, has_more: false });
    if (path === "/api/v1/admin/devices") return json(200, { devices: [{ id: "dev_1", name: "Pixel 9", platform: "android", created_at: "2026-12-21T08:00:00Z", last_seen_at: "2026-12-21T08:05:00Z", connected: true, can_create_integrations: canCreate }] });
    if (path === "/api/v1/admin/devices/pairing-token") return json(201, { server_url: "https://push.example.com", pairing_token: "rcp_pair_CODE", expires_at: "2099-01-01T00:00:00Z", qr_payload: "recapito://pair?server=https%3A%2F%2Fpush.example.com&token=rcp_pair_CODE" });
    if (path === "/api/v1/admin/devices/dev_1" && method === "PATCH") {
      canCreate = body.can_create_integrations;
      return json(200, { device: {} });
    }
    if (path === "/api/v1/admin/devices/dev_1" && method === "DELETE") return new Response(null, { status: 204 });
    return json(404, { error: { code: "not_found", message: "Not found." } });
  });
  vi.stubGlobal("fetch", fetchFn);
  return { calls };
}

beforeEach(() => {
  window.location.hash = "";
  localStorage.clear();
  delete document.documentElement.dataset.theme;
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

async function signIn(user: ReturnType<typeof userEvent.setup>) {
  await user.type(await screen.findByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "correct-horse-battery");
  await user.click(screen.getByRole("button", { name: "Sign in" }));
}

async function createNtfy(user: ReturnType<typeof userEvent.setup>) {
  await user.type(await screen.findByLabelText("Name"), "Kuma");
  await user.type(screen.getByLabelText(/Topic/), "alerts");
  await user.click(screen.getByRole("button", { name: "Create integration" }));
}

describe("sign-in", () => {
  it("shows the server's message for a wrong password and stays signed out", async () => {
    fakeServer();
    const user = userEvent.setup();
    render(<App />);
    await user.type(await screen.findByLabelText("Username"), "admin");
    await user.type(screen.getByLabelText("Password"), "wrong-password-here");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Username or password is not correct.");
    expect(screen.queryByRole("heading", { name: "Integrations" })).toBeNull();
  });

  it("opens the integration list after a correct password", async () => {
    fakeServer();
    const user = userEvent.setup();
    render(<App />);
    await signIn(user);
    expect(await screen.findByRole("heading", { name: "Integrations" })).toBeTruthy();
  });

  it("goes straight to the list when the cookie session is still valid", async () => {
    fakeServer({ loggedIn: true });
    render(<App />);
    expect(await screen.findByRole("heading", { name: "Integrations" })).toBeTruthy();
  });
});

describe("credential shown once", () => {
  it("shows the new credential with Copy, and never again after leaving the page", async () => {
    const { calls } = fakeServer({ loggedIn: true });
    const user = userEvent.setup();
    render(<App />);
    await createNtfy(user);

    const box = await screen.findByLabelText("New credential");
    expect(within(box).getByText("rcp_src_SECRETVALUE1")).toBeTruthy();
    await user.click(within(box).getByRole("button", { name: "Copy credential" }));
    expect(await navigator.clipboard.readText()).toBe("rcp_src_SECRETVALUE1");

    const post = calls.find((c) => c.method === "POST" && c.path === "/api/v1/admin/integrations");
    expect(post?.csrf).toBe("csrf-1");
    expect(post?.body).toEqual({ name: "Kuma", protocol: "ntfy", topic: "alerts" });

    await user.click(screen.getByRole("link", { name: "← Integrations" }));
    await user.click(await screen.findByRole("link", { name: "Kuma" }));
    await screen.findByRole("heading", { name: "Kuma" });
    expect(screen.queryByText("rcp_src_SECRETVALUE1")).toBeNull();
    expect(document.body.textContent).not.toContain("rcp_src_SECRETVALUE1");
  });

  it("rotates only after confirming, then shows the replacement once", async () => {
    const { calls } = fakeServer({ loggedIn: true });
    const user = userEvent.setup();
    render(<App />);
    await createNtfy(user);
    await user.click(await screen.findByRole("button", { name: "I have copied it" }));

    await user.click(screen.getByRole("button", { name: "Rotate key" }));
    expect(calls.some((c) => c.path.endsWith("/rotate"))).toBe(false);
    await user.click(screen.getByRole("button", { name: "Rotate now" }));
    expect(await screen.findByText("rcp_src_ROTATEDVALUE2")).toBeTruthy();
    expect(calls.find((c) => c.path.endsWith("/rotate"))?.csrf).toBe("csrf-1");
  });

  it("shows the protocol's exact fields and an example for the chosen protocol", async () => {
    fakeServer({ loggedIn: true });
    const user = userEvent.setup();
    render(<App />);
    await user.type(await screen.findByLabelText("Name"), "Grafana");
    await user.click(screen.getByRole("radio", { name: /Slack format/ }));
    await user.click(screen.getByRole("button", { name: "Create integration" }));
    await screen.findByRole("heading", { name: "Grafana" });
    expect(screen.getByText("blocks")).toBeTruthy();
    expect(document.body.textContent).toContain("/hooks/slack/rcp_src_SECRETVALUE1");
  });
});

describe("history", () => {
  it("renders received text as text: markup and links stay inert", async () => {
    const evil: Message = {
      id: "msg_1", cursor: 1, received_at: "2026-12-21T08:31:00Z",
      source: { integration_id: "int_1", protocol: "ntfy", name: "Kuma" },
      title: "<img src=x onerror=alert(1)>",
      text: "<script>alert(2)</script> [link](javascript:alert(3))",
      priority: { mapped: "high" },
      metadata: { click_url: "javascript:alert(4)" },
    };
    fakeServer({ loggedIn: true, messages: [evil] });
    const user = userEvent.setup();
    render(<App />);
    await createNtfy(user);
    const text = await screen.findByText(/<script>alert\(2\)<\/script>/);
    expect(text.tagName).toBe("P");
    expect(screen.getByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(document.querySelector("img")).toBeNull();
    expect(document.querySelector("script")).toBeNull();
    expect(Array.from(document.querySelectorAll("a")).some((a) => a.getAttribute("href")?.startsWith("javascript:"))).toBe(false);
  });

  it("shows the sender's styles, and only the known ones", async () => {
    const m: Message = {
      id: "msg_1", cursor: 1, received_at: "2026-12-21T08:31:00Z",
      source: { integration_id: "int_1", protocol: "slack", name: "Komodo" },
      text: "🟢 vencloud is <b>up</b>",
      styles: [
        { style: "bold", start: 3, end: 11 },
        { style: "italic", start: 7, end: 11 },
        { style: "script", start: 0, end: 5 },
        { style: "constructor", start: 0, end: 5 },
        { style: "bold", start: 5, end: 999 },
      ],
      priority: { mapped: "default" },
    };
    fakeServer({ loggedIn: true, messages: [m] });
    const user = userEvent.setup();
    render(<App />);
    await createNtfy(user);
    const text = await screen.findByText(/is <b>up<\/b>/);
    expect(text.textContent).toBe(m.text);
    expect(Array.from(text.querySelectorAll("strong")).map((e) => e.textContent)).toEqual(["venc", "loud"]);
    expect(text.querySelector("em")?.textContent).toBe("loud");
    expect(text.querySelectorAll("*").length).toBe(3);
  });

  it("lists what the server could not apply, as text", async () => {
    const m: Message = {
      id: "msg_1", cursor: 1, received_at: "2026-12-21T08:31:00Z",
      source: { integration_id: "int_1", protocol: "ntfy", name: "Kuma" },
      text: "backup done",
      priority: { mapped: "default" },
      metadata: { fallback_notices: ["ntfy attachment was received and not applied", "<b>x</b>"] },
    };
    fakeServer({ loggedIn: true, messages: [m] });
    const user = userEvent.setup();
    render(<App />);
    await createNtfy(user);
    expect(await screen.findByText("Not applied: ntfy attachment was received and not applied")).toBeTruthy();
    expect(screen.getByText("Not applied: <b>x</b>")).toBeTruthy();
  });

  it("shows a kept image, offers every kept file, and never loads a linked one", async () => {
    fakeServer({
      loggedIn: true,
      messages: [
        {
          id: "msg_1", cursor: 1, source: { integration_id: "int_1", protocol: "ntfy", name: "Kuma" }, received_at: "2026-12-21T08:00:00Z",
          text: "door", priority: { mapped: "normal" },
          attachments: [
            { id: "att_1", name: "door.png", type: "image/png", size: 2048 },
            { id: "att_2", name: "page.svg", type: "application/octet-stream", size: 10 },
            { name: "far.png", url: "https://cam.example.com/far.png" },
            { name: "odd", url: "javascript:alert(1)" },
          ],
        },
      ],
    });
    const user = userEvent.setup();
    render(<App />);
    await createNtfy(user);
    const files = within(await screen.findByRole("list", { name: "Attachments" }));
    expect(new Set([...document.querySelectorAll("img")].map((i) => i.getAttribute("src")))).toEqual(new Set(["/api/v1/attachments/att_1"]));
    expect(files.getAllByRole("link").map((a) => [a.textContent, a.getAttribute("href"), a.getAttribute("download")])).toEqual([
      ["Download door.png", "/api/v1/attachments/att_1", "door.png"],
      ["Download page.svg", "/api/v1/attachments/att_2", "page.svg"],
      ["Open far.png", "https://cam.example.com/far.png", null],
    ]);
    expect(files.getByText("2 KiB")).toBeTruthy();
    expect(files.getByRole("button", { name: "Enlarge door.png" })).toBeTruthy();
  });

  it("sends a test message", async () => {
    const { calls } = fakeServer({ loggedIn: true });
    const user = userEvent.setup();
    render(<App />);
    await createNtfy(user);
    await user.click(await screen.findByRole("button", { name: "Send test message" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path.endsWith("/test"))).toBe(true));
    expect(await screen.findByRole("status")).toBeTruthy();
  });
});

describe("phones", () => {
  it("creates a pairing code with a QR and address, and revokes a phone after confirming", async () => {
    const { calls } = fakeServer({ loggedIn: true });
    const user = userEvent.setup();
    window.location.hash = "/phones";
    render(<App />);
    await user.click(await screen.findByRole("button", { name: "Create pairing code" }));
    expect(await screen.findByRole("img", { name: "QR code for pairing a phone" })).toBeTruthy();
    expect(screen.getByText("https://push.example.com")).toBeTruthy();
    expect(screen.getByText("rcp_pair_CODE")).toBeTruthy();

    // jsdom has no modal dialogs; the browser's own open and close are stood in for by the attribute.
    HTMLDialogElement.prototype.showModal = function () { this.setAttribute("open", ""); };
    HTMLDialogElement.prototype.close = function () { this.removeAttribute("open"); };
    expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Enlarge the QR code" }));
    const large = within(screen.getByRole("dialog", { name: "Enlarged QR code" }));
    await user.click(large.getByRole("img", { name: "QR code for pairing a phone" }));
    expect(screen.queryByRole("dialog")).toBeNull();

    expect(await screen.findByText("Pixel 9")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Revoke" }));
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(screen.getByRole("button", { name: "Confirm revoke Pixel 9" }));
    await waitFor(() => expect(calls.find((c) => c.method === "DELETE")?.path).toBe("/api/v1/admin/devices/dev_1"));
  });

  it("lets a phone manage integrations only once marked", async () => {
    const { calls } = fakeServer({ loggedIn: true });
    const user = userEvent.setup();
    window.location.hash = "/phones";
    render(<App />);
    const box = (await screen.findByRole("checkbox", { name: "Let Pixel 9 create and delete integrations" })) as HTMLInputElement;
    expect(box.checked).toBe(false);
    await user.click(box);
    await waitFor(() => expect(box.checked).toBe(true));
    const patch = calls.find((c) => c.method === "PATCH");
    expect(patch).toMatchObject({ path: "/api/v1/admin/devices/dev_1", csrf: "csrf-1", body: { can_create_integrations: true } });
  });
});

describe("appearance and version", () => {
  it("applies a theme at once and keeps it in this browser", async () => {
    fakeServer({ loggedIn: true });
    const user = userEvent.setup();
    render(<App />);
    await user.click(await screen.findByRole("link", { name: "Settings" }));
    expect((screen.getByRole("radio", { name: /^Register/ }) as HTMLInputElement).checked).toBe(true);
    await user.click(screen.getByRole("radio", { name: /^Airmail/ }));
    expect(document.documentElement.dataset.theme).toBe("airmail");
    expect(savedTheme()).toBe("airmail");
  });

  it("offers snow in season only, and stops it when switched off", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: new Date(2026, 11, 25) });
    try {
      fakeServer({ loggedIn: true });
      const user = userEvent.setup();
      const page = (
        <>
          <Snow />
          <App />
        </>
      );
      const { container, unmount } = render(page);
      await user.click(await screen.findByRole("link", { name: "Settings" }));
      expect(container.querySelector("canvas")).not.toBeNull();
      await user.click(screen.getByRole("checkbox", { name: /^Snow/ }));
      expect(container.querySelector("canvas")).toBeNull();
      await user.click(screen.getByRole("checkbox", { name: /^Snow/ }));
      expect(container.querySelector("canvas")).not.toBeNull();
      unmount();

      vi.setSystemTime(new Date(2027, 0, 7));
      const later = render(page);
      await screen.findByRole("radio", { name: /^Register/ });
      expect(later.container.querySelector("canvas")).toBeNull();
      expect(screen.queryByRole("checkbox", { name: /^Snow/ })).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("falls back to the default when the stored theme is unknown or storage is blocked", () => {
    localStorage.setItem("recapito.theme", "gone");
    expect(savedTheme()).toBe("register");
    const get = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    expect(savedTheme()).toBe("register");
    get.mockRestore();
  });

  it("shows the version of the server, also right after signing in", async () => {
    fakeServer();
    const user = userEvent.setup();
    render(<App />);
    await signIn(user);
    await user.click(await screen.findByRole("link", { name: "Settings" }));
    expect(screen.getByRole("region", { name: "Version" }).textContent).toContain("1.2.3");
  });
});

describe("settings", () => {
  const patches = (calls: Call[]) => calls.filter((c) => c.method === "PATCH" && c.path === "/api/v1/admin/settings");
  async function open(settings?: Settings) {
    const { calls } = fakeServer({ loggedIn: true, settings });
    const user = userEvent.setup();
    render(<App />);
    await user.click(await screen.findByRole("link", { name: "Settings" }));
    const duration = (await screen.findByLabelText("Keep messages for")) as HTMLInputElement;
    const size = screen.getByLabelText("Storage limit (MiB)") as HTMLInputElement;
    const set = async (el: HTMLInputElement, v: string) => {
      await user.clear(el);
      await user.type(el, v);
    };
    return { calls, user, duration, size, set, save: () => user.click(screen.getByRole("button", { name: "Save settings" })) };
  }

  it("shows the policy and sends only what changed", async () => {
    const { calls, duration, size, set, save } = await open();
    expect([duration.value, size.value]).toEqual(["7", "256"]);
    await set(duration, "14");
    await save();
    expect((await screen.findByRole("status")).textContent).toBe("Settings saved.");
    expect(patches(calls).map((c) => c.body)).toEqual([{ retention_hours: 336 }]);
    expect(patches(calls)[0].csrf).toBe("csrf-1");
  });

  it("asks before a change that deletes messages", async () => {
    const { calls, user, size, set, save } = await open();
    await set(size, "64");
    await save();
    expect(patches(calls)).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Save and delete" }));
    await screen.findByRole("status");
    expect(patches(calls).map((c) => c.body)).toEqual([{ max_storage_bytes: 67108864 }]);
  });

  it("asks when the unit makes the time shorter", async () => {
    const { calls, user, save } = await open();
    await user.selectOptions(screen.getByLabelText("Unit"), "hours");
    await save();
    expect(patches(calls)).toEqual([]);
    expect(screen.getByRole("button", { name: "Save and delete" })).toBeTruthy();
  });

  it("refuses values the server would refuse, without sending them", async () => {
    const { calls, duration, size, set, save } = await open();
    for (const v of ["0", "366", "1.5", "x"]) {
      await set(duration, v);
      await save();
      expect(screen.getByRole("alert").textContent).toContain("from 1 hour to 365 days");
    }
    await set(duration, "7");
    await set(size, "0");
    await save();
    expect(screen.getByRole("alert").textContent).toContain("at least 1");
    expect(patches(calls)).toEqual([]);
  });

  it("changes the largest file, down to none, without asking: nothing is deleted", async () => {
    const { calls, set, save } = await open();
    const file = screen.getByLabelText("Largest file (MiB)") as HTMLInputElement;
    expect(file.value).toBe("10");
    await set(file, "26");
    await save();
    expect(screen.getByRole("alert").textContent).toContain("from 0 to 25");
    await set(file, "0");
    await save();
    await screen.findByRole("status");
    expect(patches(calls).map((c) => c.body)).toEqual([{ max_attachment_bytes: 0 }]);
  });

  it("keeps a limit set to the byte through the API when only the time changes", async () => {
    const { calls, duration, size, set, save } = await open({ retention_hours: 12, max_storage_bytes: 1500000, max_attachment_bytes: 1500000 });
    expect([duration.value, size.value]).toEqual(["12", "1.43"]);
    await set(duration, "13");
    await save();
    await screen.findByRole("status");
    expect(patches(calls).map((c) => c.body)).toEqual([{ retention_hours: 13 }]);
  });
});

describe("webhook fields", () => {
  async function createWebhook(sample?: Sample) {
    const { calls } = fakeServer({ loggedIn: true, sample });
    const user = userEvent.setup();
    render(<App />);
    await user.type(await screen.findByLabelText("Name"), "Alerts");
    await user.click(screen.getByRole("radio", { name: /For any service/ }));
    await user.click(screen.getByRole("button", { name: "Create integration" }));
    await screen.findByRole("heading", { name: "Fields" });
    return { calls, user };
  }

  it("saves the Alertmanager preset", async () => {
    const { calls, user } = await createWebhook();
    expect(screen.getByText(/Nothing yet/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Use Alertmanager fields" }));
    await user.click(screen.getByRole("button", { name: "Save fields" }));
    await screen.findByText(/Fields saved/);
    const put = calls.find((c) => c.method === "PUT")!;
    expect(put.csrf).toBe("csrf-1");
    expect(put.body).toMatchObject({ priority: "commonLabels.severity", link: "externalURL" });
  });

  it("shows the last payload as text", async () => {
    await createWebhook({ received_at: "2026-12-21T08:00:00Z", body: '{"a":"<img src=x>"}', fields: [{ path: "a", preview: "<img src=x>" }] });
    expect(await screen.findByRole("rowheader", { name: "a" })).toBeTruthy();
    expect(screen.getByRole("cell", { name: "<img src=x>" })).toBeTruthy();
    expect(document.querySelector("img")).toBeNull();
  });
});
