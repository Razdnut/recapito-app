// Runs inside the Uptime Kuma container (it ships socket.io-client): creates the
// admin user, one Discord and one Slack notification pointing at the URLs in
// argv, and an HTTP monitor on a closed port so Kuma sends a real "down" alert
// to both. Usage: node kuma-setup.js <discord url> <slack url>
const { io } = require("/app/node_modules/socket.io-client");

const [discordUrl, slackUrl] = process.argv.slice(2);
const socket = io("http://127.0.0.1:3001", { transports: ["websocket"] });
const call = (event, ...args) =>
  new Promise((resolve, reject) => {
    const t = setTimeout(() => reject(new Error("timeout on " + event)), 20000);
    socket.emit(event, ...args, (res) => {
      clearTimeout(t);
      res && res.ok === false ? reject(new Error(event + ": " + JSON.stringify(res))) : resolve(res);
    });
  });

(async () => {
  await new Promise((r) => socket.on("connect", r));
  // Kuma accepts the connection a moment before its event handlers are registered.
  await new Promise((r) => setTimeout(r, 3000));
  await call("setup", "admin", "e2e-Kuma-pass-1");
  await call("login", { username: "admin", password: "e2e-Kuma-pass-1", token: "" });
  const base = { isDefault: false, applyExisting: false, active: true };
  const d = await call("addNotification", { ...base, name: "recapito-discord", type: "discord", discordWebhookUrl: discordUrl, discordUsername: "Uptime Kuma" }, null);
  const s = await call("addNotification", { ...base, name: "recapito-slack", type: "slack", slackwebhookURL: slackUrl, slackchannel: "#alerts", slackusername: "Uptime Kuma", slackrichmessage: true }, null);
  const monitor = {
    type: "http", name: "Closed port", parent: null, url: "http://127.0.0.1:9/", method: "GET", interval: 20, retryInterval: 20,
    resendInterval: 0, maxretries: 0, timeout: 5, ignoreTls: false, upsideDown: false, expiryNotification: false, maxredirects: 10,
    accepted_statuscodes: ["200-299"], dns_resolve_type: "A", dns_resolve_server: "1.1.1.1", docker_container: "", docker_host: null,
    proxyId: null, mqttUsername: "", mqttPassword: "", mqttTopic: "", mqttSuccessMessage: "", authMethod: null, httpBodyEncoding: "json",
    kafkaProducerBrokers: [], kafkaProducerSaslOptions: { mechanism: "None" }, conditions: [], rabbitmqNodes: [],
    notificationIDList: { [d.id]: true, [s.id]: true },
  };
  const m = await call("add", monitor);
  console.log("monitor", m.monitorID);
  socket.close();
  process.exit(0);
})().catch((e) => { console.error(e.message); process.exit(1); });
