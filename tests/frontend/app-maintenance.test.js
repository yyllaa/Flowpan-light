const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assetsDir = path.resolve(__dirname, "..", "..", "web", "assets");

test("navigation module is complete and loaded before app", () => {
  const window = {};
  vm.runInNewContext(
    fs.readFileSync(path.join(assetsDir, "navigation.js"), "utf8"),
    { window },
    { filename: "navigation.js" }
  );

  const navigation = window.FlowpanNavigation;
  assert.ok(navigation);
  assert.ok(Array.isArray(navigation.navNames));
  assert.equal(new Set(navigation.navNames).size, navigation.navNames.length);

  for (const name of navigation.navNames) {
    assert.ok(navigation.navPathByName[name], `missing path for ${name}`);
    if (name === 'files') assert.equal(navigation.moduleDescriptions[name], '');
    else assert.ok(navigation.moduleDescriptions[name], `missing description for ${name}`);
  }
  assert.equal(navigation.navPathByName.sub115Pool, "/accounts");

  const index = fs.readFileSync(path.join(assetsDir, "..", "index.html"), "utf8");
  const navigationScript = index.indexOf('/assets/navigation.js?v=');
  const appScript = index.indexOf('/assets/app.js?v=');
  assert.ok(navigationScript >= 0, "index.html does not load navigation.js");
  assert.ok(appScript >= 0, "index.html does not load app.js");
  assert.ok(navigationScript < appScript, "navigation.js must load before app.js");
});

test("transfer offline quota uses backend endpoint", () => {
  const panelText = fs.readFileSync(path.join(assetsDir, "features", "transfer", "panel.js"), "utf8");

  assert.match(panelText, /\/api\/plugins\/115\/offline\/quota/);
  assert.doesNotMatch(panelText, /clouddownload\.115\.com/);
  assert.match(panelText, /离线配额/);
});

test("dir picker supports file display, metadata, mkdir and rename", () => {
  const app = fs.readFileSync(path.join(assetsDir, "app.js"), "utf8");
  const appCSS = fs.readFileSync(path.join(assetsDir, "app.css"), "utf8");

  assert.match(app, /dirPickerItemMeta\(item\)/);
  assert.match(app, /dirPickerItemKind\(item\)/);
  assert.match(app, /createDirPickerFolder\(\)/);
  assert.match(app, /renameDirPickerItem\(item\)/);
  assert.match(app, /dirPickerNameDialog/);
  assert.match(app, /data-dir-picker-name-input/);
  assert.match(app, /\/api\/dir-picker\/mkdir/);
  assert.match(app, /\/api\/dir-picker\/rename/);
  assert.match(app, /item\.is_dir === false/);
  assert.match(app, /当前目录为空。/);
  assert.doesNotMatch(app, /window\.prompt/);
  assert.match(appCSS, /\.dir-meta\s*\{/);
  assert.match(appCSS, /\.dir-rename\s*\{/);
  assert.match(appCSS, /\.dir-name-dialog\s*\{/);
});

test("accounts page only shows account login entry points", () => {
  const sub115Pool = fs.readFileSync(path.join(assetsDir, "features", "accounts", "sub115-pool.js"), "utf8");

  assert.match(sub115Pool, /账号中心/);
  assert.match(sub115Pool, /openAccountDialog\(\)/);
  assert.doesNotMatch(sub115Pool, /sub115-pool-manager/);
  assert.doesNotMatch(sub115Pool, /115 小号池规则/);
});

test("account center is not shown as a standalone sidebar item", () => {
  const app = fs.readFileSync(path.join(assetsDir, "app.js"), "utf8");
  const navigation = fs.readFileSync(path.join(assetsDir, "navigation.js"), "utf8");

  assert.doesNotMatch(app, /nav-icon pool[\s\S]{0,160}nav-label">账号/);
  assert.match(app, /账号中心/);
  assert.match(navigation, /sub115Pool:\s*"\/accounts"/);
});

test("account center opens the account modal instead of navigating to accounts page", () => {
  const app = fs.readFileSync(path.join(assetsDir, "app.js"), "utf8");

  assert.match(app, /function isAccountRoutePath\(\)/);
  assert.match(app, /accountRouteModalPending:\s*isAccountRoutePath\(\)/);
  assert.match(app, /if \(this\.accountRouteModalPending\) \{/);
  assert.match(app, /openAccountFromUserMenu\(\) \{[\s\S]{0,120}this\.openAccountDialog\(\);/);
  assert.doesNotMatch(app, /openAccountFromUserMenu\(\) \{[\s\S]{0,160}setActiveNav\("sub115Pool"\)/);
  assert.match(app, /if \(normalizeNavName\(name\) === "sub115Pool"\) \{/);
});

test("main 115 account status restores from persistent config", () => {
  const app = fs.readFileSync(path.join(assetsDir, "app.js"), "utf8");

  assert.match(app, /this\.loginInfo && \(this\.loginInfo\.configured \|\| this\.loginInfo\.user_id\)/);
  assert.match(app, /payload\.data\.main_account_configured/);
  assert.match(app, /const persistedLoginInfo = this\.loginInfo && this\.loginInfo\.configured/);
  assert.match(app, /this\.loginInfo = payload\.data \|\| persistedLoginInfo/);
});

test("global notices wrap long messages inside the viewport", () => {
  const appCSS = fs.readFileSync(path.join(assetsDir, "app.css"), "utf8");
  const mobileCSS = fs.readFileSync(path.join(assetsDir, "app.css"), "utf8");

  assert.match(appCSS, /\.toast-stack\s*\{[\s\S]*?width:\s*calc\(100vw - 32px\);[\s\S]*?max-width:\s*560px;/);
  assert.match(appCSS, /\.toast-card\s*\{[\s\S]*?width:\s*fit-content;[\s\S]*?max-width:\s*100%;/);
  assert.match(appCSS, /\.toast-text\s*\{[\s\S]*?white-space:\s*normal;[\s\S]*?overflow-wrap:\s*anywhere;/);
  assert.match(mobileCSS, /\.toast-stack\s*\{[\s\S]*?width:\s*calc\(100vw - 24px\);[\s\S]*?max-width:\s*none;/);
});
