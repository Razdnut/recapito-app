import type { Protocol } from "./api";

export interface ProtocolInfo {
  id: Protocol;
  label: string;
  summary: string;
  endpoint: string;
  auth: string;
  fields: { name: string; note: string }[];
  unsupported: string;
  needsTopic: boolean;
}

// Fields and limits mirror docs/compatibility-matrix.md, the v1 target for
// each receiver. The server's interim endpoint is what works today; see
// interimExample.
export const PROTOCOLS: ProtocolInfo[] = [
  {
    id: "ntfy",
    label: "ntfy",
    summary: "Publish to a topic with POST or PUT, as ntfy clients and senders do.",
    endpoint: "POST or PUT {server}/{topic}",
    auth: "Authorization: Bearer <credential> (Basic also accepted)",
    fields: [
      { name: "body", note: "The message text." },
      { name: "Title / X-Title / T", note: "Notification title." },
      { name: "Priority / X-Priority / P", note: "1 to 5, or min, low, default, high, urgent." },
      { name: "Tags / X-Tags / Ta", note: "Comma-separated tags." },
      { name: "Click / X-Click", note: "A link, shown as text." },
      { name: "Filename / X-Filename", note: "The body is a file with this name; Message then carries the text." },
      { name: "Attach / X-Attach", note: "The address of a file, shown as a link. The server does not fetch it." },
    ],
    unsupported: "The message always arrives. A delayed message is delivered at once, and email, call and action buttons are not carried out; each message lists what was not applied. Markdown is shown when the sender turns it on; the icon is not kept.",
    needsTopic: true,
  },
  {
    id: "gotify",
    label: "Gotify",
    summary: "Send to POST /message with an application token, as Gotify senders do.",
    endpoint: "POST {server}/message",
    auth: "X-Gotify-Key header, token query parameter, or Authorization: Bearer <credential>",
    fields: [
      { name: "message", note: "Required. The message text." },
      { name: "title", note: "Notification title." },
      { name: "priority", note: "0 to 10; the original value is kept and mapped to five levels." },
    ],
    unsupported: "extras other than Markdown are not stored; the message lists what was not applied. A priority outside 0 to 10 counts as the nearest end. Gotify's own management API is not supported.",
    needsTopic: false,
  },
  {
    id: "discord",
    label: "Discord format",
    summary: "Accepts part of the Discord webhook format. It does not talk to Discord.",
    endpoint: "POST {server}/hooks/discord/{credential}",
    auth: "The credential is the last part of the address.",
    fields: [
      { name: "content", note: "Message text, up to 2,000 characters." },
      { name: "embeds", note: "title, description, url, color and fields." },
      { name: "payload_json", note: "For multipart bodies, which can carry files." },
      { name: "?wait=true", note: "Answers 200 with a message id instead of 204." },
    ],
    unsupported: "Components, polls and threads are not shown; the message still arrives and lists what was not applied.",
    needsTopic: false,
  },
  {
    id: "slack",
    label: "Slack format",
    summary: "Accepts part of the Slack incoming webhook format, which Mattermost and Rocket.Chat senders also use. It does not talk to any of them.",
    endpoint: "POST {server}/hooks/slack/{credential}",
    auth: "The credential is the last part of the address.",
    fields: [
      { name: "text", note: "Message text." },
      { name: "blocks", note: "header, section, context and divider; other blocks get a readable fallback." },
    ],
    unsupported: "Interactive actions, modals and file uploads are not supported. Errors use Slack's plain-text words.",
    needsTopic: false,
  },
  {
    id: "webhook",
    label: "Webhook",
    summary: "For any service that can POST to an address: JSON, a form or plain text.",
    endpoint: "POST {server}/hooks/webhook/{credential}",
    auth: "The credential is the last part of the address.",
    fields: [
      { name: "title / subject", note: "Notification title, unless you choose another field." },
      { name: "message / text / body", note: "Message text. Without one, the whole payload is shown." },
    ],
    unsupported: "There is no template language: you choose fields from the last payload.",
    needsTopic: false,
  },
  {
    id: "apprise",
    label: "Apprise",
    summary: "For tools that send through Apprise: they use an apprise:// address.",
    endpoint: "POST {server}/notify/{credential}",
    auth: "The credential is the Apprise key, in the address or in X-Apprise-Config-ID.",
    fields: [
      { name: "body", note: "Message text." },
      { name: "title", note: "Notification title." },
      { name: "type", note: "info, success, warning or failure." },
    ],
    unsupported: "Messages are kept here, not forwarded to other services. The message lists what was not applied.",
    needsTopic: false,
  },
  {
    id: "telegram",
    label: "Telegram format",
    summary: "For tools that let you change the Telegram Bot API address. It does not talk to Telegram.",
    endpoint: "POST {server}/bot{credential}/sendMessage",
    auth: "The credential is the bot token. Any chat ID is accepted.",
    fields: [
      { name: "text", note: "Message text." },
      { name: "parse_mode", note: "HTML tags and MarkdownV2 escapes are removed." },
      { name: "disable_notification", note: "Delivers with low priority." },
    ],
    unsupported: "Only sendMessage, sendPhoto, sendDocument and getMe. Buttons are not stored, nor files named only by a Telegram file ID; the message says so.",
    needsTopic: false,
  },
];

export function protocolInfo(id: string): ProtocolInfo | undefined {
  return PROTOCOLS.find((p) => p.id === id);
}

/** The address a sender uses, with the credential only when it is known. */
export function endpointFor(p: Protocol, server: string, credential: string | undefined, topic?: string): string {
  const cred = credential ?? "<credential>";
  switch (p) {
    case "ntfy":
      return `${server}/${topic || "<topic>"}`;
    case "gotify":
      return `${server}/message`;
    case "discord":
      return `${server}/hooks/discord/${cred}`;
    case "slack":
      return `${server}/hooks/slack/${cred}`;
    case "webhook":
      return `${server}/hooks/webhook/${cred}`;
    case "apprise":
      return `${server}/notify/${cred}`;
    case "telegram":
      return `${server}/bot${cred}/sendMessage`;
  }
}

/** One curl line per protocol, written with the exact fields the receiver reads. */
export function exampleFor(p: Protocol, server: string, credential: string | undefined, topic?: string): string {
  const cred = credential ?? "<credential>";
  const url = endpointFor(p, server, credential, topic);
  switch (p) {
    case "ntfy":
      return `curl -H 'Authorization: Bearer ${cred}' -H 'Title: Backup finished' -H 'Priority: high' -d 'Nightly backup completed' ${url}`;
    case "gotify":
      return `curl -H 'X-Gotify-Key: ${cred}' -H 'Content-Type: application/json' -d '{"title":"Backup finished","message":"Nightly backup completed","priority":7}' ${url}`;
    case "discord":
      return `curl -H 'Content-Type: application/json' -d '{"content":"Nightly backup completed"}' ${url}`;
    case "slack":
      return `curl -H 'Content-Type: application/json' -d '{"text":"Nightly backup completed"}' ${url}`;
    case "webhook":
      return `curl -H 'Content-Type: application/json' -d '{"title":"Backup finished","message":"Nightly backup completed"}' ${url}`;
    case "apprise":
      return `apprise -t 'Backup finished' -b 'Nightly backup completed' '${server.replace(/^http/, "apprise")}/${cred}'`;
    case "telegram":
      return `curl -H 'Content-Type: application/json' -d '{"chat_id":1,"text":"Nightly backup completed"}' ${url}`;
  }
}

/** Works on every server version: the shared endpoint that stores a message today. */
export function interimExample(server: string, credential: string | undefined): string {
  return `curl -H 'Authorization: Bearer ${credential ?? "<credential>"}' -H 'Content-Type: application/json' -d '{"title":"Hello","text":"It works"}' ${server}/api/v1/ingest`;
}
