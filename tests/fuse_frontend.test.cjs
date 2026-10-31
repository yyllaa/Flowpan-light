const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const root = path.resolve(__dirname, "..");
let options;
const window = {
  location: { hostname: "127.0.0.1", pathname: "/fuse", search: "", hash: "" },
  localStorage: { getItem: () => null, setItem() {} },
  addEventListener() {}, console,
};
const context = vm.createContext({
  window, console, URLSearchParams, Set, navigator: {}, document: { getElementById: () => null },
  Vue: { createApp(value) { options = value; return { config: {}, mount: () => ({}) }; } },
});
function load(name) { vm.runInContext(fs.readFileSync(path.join(root, "web", name), "utf8"), context, { filename: name }); }
const index = fs.readFileSync(path.join(root, "web/index.html"), "utf8");
for (const match of index.matchAll(/<script src="\/(assets\/[^"]+?)\?.*?"><\/script>/g)) load(match[1]);
assert(window.FlowpanNavigation.navNames.includes("fuse"));
assert.equal(window.FlowpanNavigation.navPathByName.fuse, "/fuse");
assert.equal(window.FlowpanNavigation.moduleLabels.fuse, "挂载配置");
assert(options.template.includes("FUSE 文件挂载"));
assert(options.template.includes("跟随项目事件增量"));
assert(!options.template.includes('id="fuse-poll"'));
assert(options.template.includes("nav-icon fuse"));
assert(options.methods.loadFuseConfig);
assert(options.computed.fuseDirty);
const data = options.data();
assert.equal(data.activeNav, "fuse");
assert.equal(data.fuseForm.enabled, false);
assert.equal(data.fuseForm.writable, false);
assert.equal(data.fuseForm.cache_bytes, 1073741824);
assert.equal(data.fuseForm.disk_cache_bytes, 8589934592);
assert.equal(data.fuseForm.disk_cache_disabled, false);
assert(options.template.includes('id="fuse-disk-cache"'));
assert(options.template.includes("不混用 STRM 播放器直链"));
const panel = window.FlowpanFusePanel;
const state = Object.assign(panel.data(), panel.methods, { showNotice() {} });
const config = { ...state.fuseForm, pan_path: "/测试", enabled: true };
const info = { config, platform: "windows", supported: false, mounted: false, restart_required: true };
state.requestJSON = async (url, opts) => {
  if (url === "/api/fuse/uploads") return { code: 200, data: { uploads: [], health: null } };
  assert.equal(url, "/api/config/fuse");
  if (opts.method === "POST") { assert.equal(JSON.parse(opts.body).pan_path, "/测试"); }
  return { code: 200, data: info, msg: "挂载配置已保存并立即生效" };
};
(async () => {
  await state.loadFuseConfig();
  assert.equal(state.fuseLoaded, true);
  assert.equal(state.fuseBusy, false);
  assert.equal(panel.computed.fuseDirty.call(state), false);
  assert.equal(panel.computed.fuseStatusLabel.call(state), "当前平台未挂载");
  state.fuseForm.pan_path = "/暂存";
  assert.equal(panel.computed.fuseDirty.call(state), true);
  state.resetFuseConfig(); assert.equal(state.fuseForm.pan_path, "/测试");
  await state.saveFuseConfig(); assert.equal(state.fuseMessage, "");
  panel.computed.fuseCacheMiB.set.call(state, 128);
  assert.equal(state.fuseForm.cache_bytes, 128 * 1048576);
  assert.equal(panel.computed.fuseCacheMiB.get.call(state), 128);
  panel.computed.fuseDiskCacheGiB.set.call(state, 4);
  assert.equal(state.fuseForm.disk_cache_bytes, 4294967296);
  assert.equal(panel.computed.fuseDiskCacheGiB.get.call(state), 4);
  const picker = { fuseForm: { pan_path: "/" }, strmForm: { pan_path: "/STRM保持" }, dirPicker: { scope: "fuse", field: "pan_path" }, closeDirPicker() {} };
  options.methods.useDirPickerPath.call(picker, "/FUSE独立");
  assert.equal(picker.fuseForm.pan_path, "/FUSE独立"); assert.equal(picker.strmForm.pan_path, "/STRM保持");
  state.requestJSON = async () => { throw new Error("测试失败提示"); };
  await state.saveFuseConfig(); assert.equal(state.fuseMessage, "测试失败提示"); assert.equal(state.fuseBusy, false);
  const original = state.fuseForm.pan_path;
  await state.loadFuseConfig(); assert.equal(state.fuseForm.pan_path, original);
  console.log("FUSE_FRONTEND PASS: module integration, /fuse route, load/save/error, dirty/reset, cache units, picker STRM isolation, truthful platform status");
})().catch(error => { console.error(error); process.exitCode = 1; });
