const { readSource } = require('../helpers/source');
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const source = readSource(path.join(__dirname, "../../web/assets/features/plugin/framework.js"), "utf8");
const window = {};
vm.runInNewContext(source, { window });
const framework = window.FlowpanPluginFramework;
const definition = { id: "fixture-third", fields: [{ key: "enabled", type: "boolean", label: "启用" }, { key: "accounts", type: "account-list", required: true, label: "账号" }, { key: "cron", type: "cron", required: true, label: "定时" }, { key: "path", type: "path", read_only: true }], actions: [] };
const config = { enabled: true, accounts: ["main"], cron: "0 0 8 * * *", path: "/local" };
const options = { accounts: [{ value: "main", label: "大号" }] };
function card() {
  const component = framework.Card;
  const s = { initial: { definition, config, options, state: { enabled: true } } };
  Object.assign(s, component.data.call(s), component.methods);
  for (const [key, getter] of Object.entries(component.computed)) Object.defineProperty(s, key, { get() { return getter.call(s); } });
  s.$nextTick = () => {};
  s.$emit = () => {};
  return s;
}
test("schema validates account selection and cron ranges before any write", async () => {
  const s = card(); s.draft = { ...config, accounts: [] }; let writes = 0;
  s.requestJson = async () => { writes++; throw Error("unexpected write"); };
  await s.saveConfig(); assert.equal(writes, 0); assert.match(s.errors.accounts, /请选择/);
  s.draft = { ...config, cron: "0 75 8 * * *" }; await s.saveConfig(); assert.equal(writes, 0); assert.ok(s.errors.cron);
  s.draft = { ...config, accounts: ["pool:removed"] }; await s.saveConfig(); assert.equal(writes, 0); assert.ok(s.errors.accounts);
});
test("config submits only declared writable fields through the common API", async () => {
  const s = card(); s.draft = { ...config }; const calls = [];
  s.requestJson = async (url, opts) => { calls.push({ url, opts }); return { code: 200, data: s.plugin }; };
  await s.saveConfig(); assert.equal(calls.length, 1); assert.equal(calls[0].url, "/api/plugins/v1/fixture-third/config");
  assert.deepEqual(JSON.parse(calls[0].opts.body), { config: { enabled: true, accounts: ["main"], cron: "0 0 8 * * *" } });
});
test("danger action waits for app confirmation and a positive inspection result", async () => {
  const s = card(); const action = { id: "repair", danger: true, requires_result: { field: "remaining", greater_than: 0 } }; let calls = 0;
  s.requestJson = async () => { calls++; return { code: 200, data: { plugin: s.plugin } }; };
  s.chooseAction(action); assert.equal(s.pendingAction, null); assert.equal(calls, 0);
  s.plugin.result = { data: { remaining: 1 } }; s.chooseAction(action); assert.equal(s.pendingAction, action); assert.equal(calls, 0);
  await s.runAction(action, true); assert.equal(calls, 1); assert.equal(s.pendingAction, null);
});
test("execution response preserves an open config draft", async () => {
  const s = card(); s.dialog = "config"; s.draft = { ...config, cron: "0 0 10 * * *" };
  s.requestJson = async () => ({ code: 200, data: { plugin: { ...s.plugin, config: { ...config }, result: { message: "完成" } } } });
  await s.runAction({ id: "run" }); assert.equal(s.draft.cron, "0 0 10 * * *"); assert.equal(s.result.message, "完成");
});

test("switching workspace tabs preserves a config draft until it is saved", async () => {
  const s = card(); s.$refs = {}; s.requestJson = async () => ({ code: 200, data: { ...s.plugin, config: { ...config } } });
  await s.openDialog("config");
  s.draft.cron = "0 0 10 * * *";
  await s.openDialog("details");
  await s.openDialog("records");
  await s.openDialog("config");
  assert.equal(s.draft.cron, "0 0 10 * * *");
  assert.equal(s.plugin.config.cron, config.cron);
  await s.saveConfig();
  assert.equal(s.draft.cron, config.cron);
});
test("expired page generation cannot repopulate plugins after logout", async () => {
  const s = { ready: true, ...framework.Grid.data(), ...framework.Grid.methods }; let complete;
  s.requestJson = () => new Promise((resolve) => { complete = resolve; });
  const loading = s.load(); s.ready = false; s.generation++; s.plugins = [];
  complete({ code: 200, data: { api_version: "1", plugins: [{ definition: { id: "fixture-third" } }] } }); await loading;
  assert.equal(s.plugins.length, 0);
});
test("renderer has no plugin-specific IDs, method names or executable schema expressions", () => {
  assert.doesNotMatch(source, /115-sign|strm-url|sign115ConfiguredAccounts|inspectPluginStrmURLs|\beval\s*\(|new Function/);
  assert.match(framework.Grid.template, /v-for="plugin in plugins"/);
});
