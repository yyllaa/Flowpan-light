const { readSource } = require('../helpers/source');
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const files = ["app.css"];
const groupingRules = new Set(["@media", "@keyframes", "@supports", "@container"]);

function stripComments(source) {
  return source.replace(/\/\*[\s\S]*?\*\//g, (comment) => comment.replace(/[^\n]/g, " "));
}

function closingBrace(source, open, end) {
  let depth = 1;
  let quote = "";
  let escaped = false;

  for (let index = open + 1; index < end; index += 1) {
    const char = source[index];
    if (quote) {
      if (escaped) escaped = false;
      else if (char === "\\") escaped = true;
      else if (char === quote) quote = "";
      continue;
    }
    if (char === '"' || char === "'") quote = char;
    else if (char === "{") depth += 1;
    else if (char === "}" && --depth === 0) return index;
  }
  throw new Error(`unclosed block at offset ${open}`);
}

function collectRules(source, start = 0, end = source.length, context = [], rules = []) {
  let index = start;
  while (index < end) {
    while (index < end && /[\s;]/.test(source[index])) index += 1;
    if (index >= end) break;

    const headerStart = index;
    let quote = "";
    let escaped = false;
    let parentheses = 0;
    for (; index < end; index += 1) {
      const char = source[index];
      if (quote) {
        if (escaped) escaped = false;
        else if (char === "\\") escaped = true;
        else if (char === quote) quote = "";
        continue;
      }
      if (char === '"' || char === "'") quote = char;
      else if (char === "(") parentheses += 1;
      else if (char === ")") parentheses -= 1;
      else if (parentheses === 0 && (char === "{" || char === ";")) break;
    }
    if (index >= end) break;
    if (source[index] === ";") {
      index += 1;
      continue;
    }

    const header = source.slice(headerStart, index).trim().replace(/\s+/g, " ");
    const close = closingBrace(source, index, end);
    const atRule = header.split(/[\s(]/, 1)[0];
    if (header.startsWith("@") && groupingRules.has(atRule)) {
      collectRules(source, index + 1, close, [...context, header], rules);
    } else {
      rules.push({
        selector: header,
        body: source.slice(index + 1, close),
        context: context.join(" > "),
        line: source.slice(0, headerStart).split("\n").length,
      });
    }
    index = close + 1;
  }
  return rules;
}

function normalizeBody(body) {
  return body.replace(/\s+/g, " ").trim();
}

test("CSS blocks are balanced and exact duplicate rules are absent", () => {
  const findings = [];
  for (const file of files) {
    const source = stripComments(readSource(path.join(__dirname, "..", "..", "web", "assets", file), "utf8"));
    const groups = new Map();
    for (const rule of collectRules(source)) {
      const key = `${rule.context}\n${rule.selector}`;
      const body = normalizeBody(rule.body);
      const bodies = groups.get(key) || new Map();
      const previousLine = bodies.get(body);
      if (previousLine && rule.selector !== "to") {
        findings.push(`${file}:${rule.line} duplicates ${rule.selector} from line ${previousLine}`);
      }
      bodies.set(body, rule.line);
      groups.set(key, bodies);
    }
  }
  assert.deepEqual(findings, []);
});

test("mobile plugin modals keep safe-area spacing outside the modal", () => {
  const source = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  assert.match(
    source,
    /\.modal-mask:not\(\.auth-mask\)\s*>\s*\.plugin-rule-modal\s*\{[^}]*overflow:\s*hidden;/,
  );
  assert.match(source, /\.modal-mask:not\(\.auth-mask\) > :is\(\.plugin-rule-modal, \.confirm-dialog, \.modal-card\)\s*\{\s*padding-bottom:\s*0 !important;/);
  assert.match(source, /\.plugin-rule-modal-body\s*\{[\s\S]*?min-height:\s*0;[\s\S]*?flex:\s*1 1 auto;/);
  assert.match(source, /\.plugin-rule-modal-footer\s*\{[\s\S]*?flex:\s*0 0 auto;[\s\S]*?padding:\s*10px 12px;/);
});

test("proxy configuration keeps test, reset and confirmation in one action row", () => {
  const source = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.js"), "utf8");
  const footer = source.match(/<div class="dir-actions proxy-config-actions">([\s\S]*?)<\/div>/);
  assert.ok(footer);
  assert.equal((footer[1].match(/<button\b/g) || []).length, 4);
  for (const handler of ["probeHTTPProxy", "resetConfig", "closeProxyConfigModal", "saveProxyConfigFromModal"]) {
    assert.ok(footer[1].includes(`@click="${handler}()`));
  }
});

test("mobile modal actions use a single non-wrapping row", () => {
  const source = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  assert.match(source, /\.modal-mask :is\(\.dir-actions,[\s\S]*?\.account-login-actions\)\s*\{[^}]*flex-direction:\s*row;[^}]*flex-wrap:\s*nowrap;/);
  assert.match(source, /\.dir-picker-actions \.dir-action-label\s*\{\s*display:\s*none(?:\s*!important)?;/);
});

test("plugin cards stay compact on desktop and mobile", () => {
  const appSource = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  const mobileSource = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  assert.match(appSource, /\.plugin-card\s*\{[^}]*min-height:\s*116px;[^}]*height:\s*auto;[^}]*padding:\s*11px 13px;/);
  assert.match(appSource, /\.plugin-action-button\s*\{[^}]*min-height:\s*32px;/);
  assert.match(mobileSource, /\.plugin-card\s*\{[\s\S]*?min-height:\s*126px;[\s\S]*?padding:\s*10px 11px;/);
  assert.match(mobileSource, /\.core-config-button,\s*[\s\S]*?\.interaction-channel-button\s*\{[\s\S]*?min-height:\s*54px;/);
});

test("plugin operations cards reserve space for state and actions", () => {
  const source = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  assert.match(source, /\.plugin-card-grid\.plugin-card-grid-ops\s*\{[\s\S]*?gap:\s*14px;/);
  assert.match(source, /\.plugin-card-grid\.plugin-card-grid-ops\s+\.plugin-card\s*\{[\s\S]*?height:\s*144px;/);
  assert.match(source, /\.plugin-card-grid\.plugin-card-grid-ops\s+\.plugin-action-button\s*\{[\s\S]*?min-height:\s*34px;/);
});

test("core layout keeps counters balanced and a single transfer submit action", () => {
  const css = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  const mobile = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  const app = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.js"), "utf8");
  assert.match(css, /\.dashboard-panel \.dashboard-card:nth-child\(-n \+ 3\),\s*\.dashboard-panel \.dashboard-card:nth-child\(n \+ 4\)\s*\{\s*grid-column: auto !important;/);
  assert.match(mobile, /\.transfer-submit-card \.transfer-stat-cell:last-child\s*\{\s*grid-column: 1 \/ -1;/);
  assert.match(mobile, /\.dashboard-panel \.dashboard-card:nth-child\(-n \+ 3\),[\s\S]*?\.dashboard-panel \.dashboard-card:nth-child\(n \+ 4\)\s*\{\s*grid-column: auto;/);
  assert.match(mobile, /\.transfer-submit-actions > \.transfer-action-primary\s*\{[^}]*grid-template-columns:\s*repeat\(2, minmax\(0, 1fr\)\);/);
  assert.equal((app.match(/@click="focusTransferInput\(\)"/g) || []).length, 0);
});

test("core settings cards stay compact", () => {
  const source = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  assert.match(source, /\.core-settings-layout\s*\{[\s\S]*?gap:\s*8px;/);
  assert.match(source, /\.core-config-button\s*\{[\s\S]*?min-height:\s*58px;[\s\S]*?padding:\s*10px;/);
  assert.match(source, /\.core-config-emblem\s*\{[\s\S]*?width:\s*34px;[\s\S]*?height:\s*34px;/);
});

test("mobile density overrides preserve compact module cards", () => {
  const source = readSource(path.join(__dirname, "..", "..", "web", "assets", "app.css"), "utf8");
  assert.match(source, /\.main\s*>\s*\.workspace-head\s*\{[\s\S]*?min-height:\s*0;[\s\S]*?padding:/);
});
