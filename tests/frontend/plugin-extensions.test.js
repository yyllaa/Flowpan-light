const { readSource } = require('../helpers/source');
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const window = {};
for (const name of ["framework", "extensions"]) vm.runInNewContext(readSource(path.join(__dirname, "../../web/assets/features/plugin/" + name + ".js"), "utf8"), { window, setTimeout, clearTimeout });
const { backgroundRequest, Jobs } = window.FlowpanPluginExtensions;

test("closing a legacy editor stops status polling without cancelling its queued job", async () => {
  const calls = [];
  const result = await backgroundRequest(async (url, options) => {
    calls.push({ url, options });
    return { code: 200, data: { task_id: "persisted" } };
  }, "/api/plugins/orphan/scan", { method: "POST", body: "{}" }, () => false);
  assert.equal(result.code, 200);
  assert.equal(result.data.background, true);
  assert.equal(result.data.task_id, "persisted");
  assert.equal(calls.length, 1);
  assert.match(calls[0].url, /actions\/scan$/);
  assert.ok(!calls.some(c => /cancel/.test(c.url)));
});

test("late task responses cannot restart polling after the task view unmounts", async () => {
  let complete;
  const state = { ...Jobs.data(), ...Jobs.methods, pluginId: "fixture", requestJson: () => new Promise(resolve => { complete = resolve; }) };
  const loading = state.load();
  Jobs.beforeUnmount.call(state);
  complete({ code: 200, data: { total: 1, items: [{ id: "active", status: "running" }] } });
  await loading;
  assert.equal(state.jobs.length, 0);
  assert.equal(state.timer, null);
});

test("typed config keeps secret references and converts multi-directory input", () => {
  const framework = window.FlowpanPluginFramework;
  const definition = { fields: [{ key: "token", type: "secret" }, { key: "paths", type: "directory-list", required: true }] };
  const draft = { token: null, paths: [] };
  framework.ConfigForm.methods.updateDirectories.call({ draft }, { key: "paths" }, " /one \n\n /two ");
  assert.deepEqual(JSON.parse(JSON.stringify(draft.paths)), ["/one", "/two"]);
  assert.equal(framework.editableConfig(definition, draft).token, null);
  assert.equal(Object.keys(framework.validateConfig(definition, draft, {})).length, 0);
  draft.paths = [""];
  assert.ok(framework.validateConfig(definition, draft, {}).paths);
});

test("file-menu contributions accept the host directory row shape", () => {
  const visible = window.FlowpanPluginExtensions.Contributions.computed.visibleItems;
  const items = [{id:"folder",file_types:["directory"]},{id:"file",file_types:["file"]},{id:"both"}];
  assert.deepEqual(JSON.parse(JSON.stringify(visible.call({items,context:{type:"dir"}}))).map(x=>x.id),["folder","both"]);
  assert.deepEqual(JSON.parse(JSON.stringify(visible.call({items,context:{type:"file"}}))).map(x=>x.id),["file","both"]);
});
