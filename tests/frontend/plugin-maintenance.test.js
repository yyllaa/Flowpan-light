const { readSource } = require('../helpers/source');
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assetsDir = path.resolve(__dirname, "..", "..", "web", "assets");
const pluginPanelSource = readSource(path.join(assetsDir, "features", "plugin", "panel.js"), "utf8");
const pluginToolsSource = readSource(path.join(assetsDir, "features", "plugin", "tools.js"), "utf8");
const appSource = readSource(path.join(assetsDir, "app.js"), "utf8");
const pluginRegistrySource = readSource(path.join(assetsDir, "..", "..", "app", "service", "plugin_registry.go"), "utf8");

function loadPluginPanel() {
  const window = {
    FlowpanPanelUtils: {
      responseOK: (payload) => payload,
      readLocalJSON: (_key, fallback) => fallback,
      writeLocalJSON() {},
      readLocalState: (_key, fallback) => fallback,
      writeLocalState() {},
      readPluginCardEnabled: (_key, fallback) => fallback,
      writePluginCardEnabled() {},
    },
  };
  const context = vm.createContext({ window });

  vm.runInContext(pluginPanelSource, context, { filename: "plugin-panel.js" });
  vm.runInContext(pluginToolsSource, context, { filename: "plugin-tools.js" });
  return window.FlowpanPluginPanel;
}

test("plugin-panel owns the complete plugin template", () => {
  const window = { FlowpanPanelUtils: {} };
  const context = vm.createContext({ window });

  vm.runInContext(pluginPanelSource, context, { filename: "plugin-panel.js" });
  const template = window.FlowpanPluginPanel.sectionTemplate;
  [
    "plugin115FolderCleanConfigOpen",
    "plugin-host-grid",
  ].forEach((marker) => assert.match(template, new RegExp(marker)));

  vm.runInContext(pluginToolsSource, context, { filename: "plugin-tools.js" });
  assert.equal(window.FlowpanPluginPanel.sectionTemplate, template);
  assert.doesNotMatch(pluginToolsSource, /sectionTemplate/);
});

test("legacy media search plugin surface is removed", () => {
  const panel = loadPluginPanel();
  const template = panel.sectionTemplate;
  const legacyID = ["hd", "hive"].join("");

  assert.equal(template.toLowerCase().includes(legacyID), false);
  assert.equal(pluginToolsSource.toLowerCase().includes(legacyID), false);
  assert.equal(pluginRegistrySource.toLowerCase().includes(legacyID), false);
});

test("sub115 pool rules are hosted by plugin page", async () => {
  const panel = loadPluginPanel();
  const template = panel.sectionTemplate;

  assert.match(template, /data-plugin-id="sub115-pool-rules"/);
  assert.match(template, /115小号池规则/);
  assert.match(template, /pluginSub115PoolRulesOpen/);
  let saves = 0;
  const state = { pluginPageID: "sub115-pool-rules", pluginWorkspaceSaving: false, async saveSub115PoolRulesPlugin() { saves++; } };
  await panel.methods.savePluginWorkspace.call(state);
  assert.equal(saves, 1);
  assert.equal(state.pluginWorkspaceSaving, false);
});

test("plugin status actions use semantic icons", () => {
  const template = loadPluginPanel().sectionTemplate;

  assert.match(template, /plugin-action-icon inspect/);
  assert.match(template, /plugin-action-icon refresh/);
  const buttons = template.match(/<button\b[\s\S]*?<\/button>/g) || [];
  const statusButtons = buttons.filter((button) => /刷新状态|查账号/.test(button));
  assert.ok(statusButtons.length > 0);
  statusButtons.forEach((button) => assert.doesNotMatch(button, /plugin-action-icon list/));
});

test("plugin market board is removed from the plugin page", () => {
  const window = {
    FlowpanPanelUtils: {
      responseOK: (payload) => payload,
      readLocalJSON: (_key, fallback) => fallback,
      writeLocalJSON() {},
      readLocalState: (_key, fallback) => fallback,
      writeLocalState() {},
      readPluginCardEnabled: (_key, fallback) => fallback,
      writePluginCardEnabled() {},
    },
  };
  const context = vm.createContext({ window });
  vm.runInContext(pluginPanelSource, context, { filename: "plugin-panel.js" });
  vm.runInContext(pluginToolsSource, context, { filename: "plugin-tools.js" });

  assert.doesNotMatch(window.FlowpanPluginPanel.sectionTemplate, /data-plugin-id="plugin-market"/);
  assert.doesNotMatch(window.FlowpanPluginPanel.sectionTemplate, /plugin-market-board|plugin-market-card|pluginMarketSourceURL|pluginMarketSourceBranch|添加插件源|已添加来源/);
  assert.equal(typeof window.FlowpanPluginPanel.computed.pluginMarketBuiltinNote, "undefined");
  assert.equal(typeof window.FlowpanPluginPanel.methods.loadPluginMarket, "undefined");
  assert.equal(typeof window.FlowpanPluginPanel.methods.installPluginMarketItem, "undefined");
  assert.equal(typeof window.FlowpanPluginPanel.methods.setPluginMarketInstallationEnabled, "undefined");
});

function loadApp(hostname, firstPanel, secondPanel, extraWindow = {}) {
  let options;
  const window = {
    location: { hostname, pathname: "/", search: "", hash: "" },
    history: { pushState() {}, replaceState() {} },
    addEventListener() {},
    removeEventListener() {},
    FlowpanTransferPanel: firstPanel,
    FlowpanSub115Pool: secondPanel,
    FlowpanPanelUtils: {
      deviceOptions: [],
      normalizeLoginDevice: (value) => value,
      mediaExtOptions: [],
      defaultMediaExts: "",
      normalizeMediaExtToken: (value) => value,
      normalizeMediaExts: (value) => value,
      mediaExtsToArray: () => [],
      readLocalState: (_key, fallback) => fallback,
      writeLocalState() {},
      createQRCodeLoginFlow: () => ({}),
      clonePlain: (value) => JSON.parse(JSON.stringify(value)),
    },
    ...extraWindow,
  };
  const Vue = {
    createApp(appOptions) {
      options = appOptions;
      return { config: {}, mount: () => ({}) };
    },
  };
  const document = {
    hidden: false,
    addEventListener() {},
    removeEventListener() {},
    getElementById: () => null,
  };

  vm.runInNewContext(appSource, { window, document, Vue, console }, { filename: "app.js" });
  return options;
}

test("plugin registry UI actions are implemented", () => {
  const pluginPanel = loadPluginPanel();
  const options = loadApp("flowpan.example", {}, {}, { FlowpanPluginPanel: pluginPanel });
  const actions = Array.from(pluginRegistrySource.matchAll(/(?:ConfigUIAction|UIAction):\s*"([^"]+)"/g))
    .map((match) => match[1])
    .filter(Boolean);
  const uniqueActions = Array.from(new Set(actions));

  assert.ok(uniqueActions.length > 0, "expected plugin registry UI actions");
  uniqueActions.forEach((action) => {
    assert.equal(typeof options.methods[action], "function", `${action} is not implemented`);
  });
});

for (const type of ["data", "computed", "methods"]) {
  test(`development detects duplicate panel ${type}`, () => {
    const key = "duplicatePanelOption";
    const first = type === "data" ? { data: () => ({ [key]: 1 }) } : { [type]: { [key]: 1 } };
    const second = type === "data" ? { data: () => ({ [key]: 2 }) } : { [type]: { [key]: 2 } };
    const run = () => {
      const options = loadApp("localhost", first, second);
      if (type === "data") {
        options.data();
      }
    };

    assert.throws(
      run,
      new RegExp(`duplicate panel ${type} "${key}": sub115Pool and transfer`)
    );
  });
}

test("production keeps the existing last-panel-wins behavior", () => {
  const first = { methods: { duplicatePanelOption: () => 1 } };
  const second = { methods: { duplicatePanelOption: () => 2 } };
  const options = loadApp("flowpan.example", first, second);

  assert.equal(options.methods.duplicatePanelOption(), 1);
});
