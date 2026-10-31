const fs = require("node:fs");
const vm = require("node:vm");
const assert = require("node:assert/strict");
const context = { console, window: { confirm: () => true, FlowpanPanelUtils: { responseOK: p => { if (p.code !== 200) throw Error(p.msg); return p.data; } } } };
vm.createContext(context);
vm.runInContext(fs.readFileSync("web/assets/vendor/vue.global.prod.js", "utf8"), context);
vm.runInContext(fs.readFileSync("web/assets/features/fuse/panel.js", "utf8"), context);
const panel = context.window.FlowpanFusePanel;
// Compile the actual panel template, not a separate mock template.
const render = context.Vue.compile(panel.sectionTemplate.replace("v-else-if=", "v-if="), { decodeEntities: text => text.replaceAll("&amp;", "&").replaceAll("&lt;", "<").replaceAll("&gt;", ">") });
assert.equal(typeof render, "function");
const state = Object.assign(panel.data(), panel.methods);
const calls = [];
state.showNotice = () => {};
state.requestJSON = async (url, options) => {
  calls.push({ url, options });
  if (url === "/api/config/fuse") return { code: 200, data: { config: panel.data().fuseForm, mounted: true } };
  return { code: 200, msg: "ok", data: { uploads: [{ id: "upload-fixture", name: "song.flac", resumable: true }], health: { offline_snapshot: false } } };
};
(async () => {
  await state.loadFuseConfig();
  assert.equal(calls.length, 2);
  assert.equal(state.fuseUploads.length, 1);
  assert.equal(calls.some(c => c.options?.method === "POST"), false);
  await state.recoverFuseUpload(state.fuseUploads[0], "resume");
  const post = calls.find(c => c.options?.method === "POST");
  assert.deepEqual(JSON.parse(post.options.body), { id: "upload-fixture", action: "resume" });
  assert.equal(state.fuseRecoveryBusy, false);
  console.log("RECOVERY_UI actual_Vue_template=compiled initial_POSTs=0 explicit_resume_POST=1 local_status_refresh=PASS busy_reset=PASS");
})().catch(error => { console.error(error); process.exitCode = 1; });
