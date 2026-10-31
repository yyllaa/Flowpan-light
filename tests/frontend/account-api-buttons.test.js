const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.resolve(__dirname, '../..');
const css = readSource(path.join(root, 'web/assets/app.css'), 'utf8');
const app = readSource(path.join(root, 'web/assets/app.js'), 'utf8');

test('main OPENAPI segmented control stays content-sized and left aligned in account settings', () => {
  assert.match(css, /\.account-login-controls \.provider-settings-field > \.segmented\s*\{[^}]*width: max-content;[^}]*max-width: 100%;[^}]*justify-self: start;/);
  assert.match(app, /<span class="provider-settings-label">OPENAPI<\/span>[\s\S]*?<div class="segmented">/);
});

test('external API toggle stays compact and aligned at desktop and mobile widths', () => {
  assert.match(css, /\.account-login-controls\s*\{[^}]*grid-template-columns: minmax\(220px, 1fr\) minmax\(150px, 0.7fr\) minmax\(150px, 0.7fr\);/);
  assert.match(css, /\.account-login-controls > \.account-openapi-field\s*\{\s*justify-items: start;/);
  assert.match(css, /\.external-api-header\s*\{[^}]*display: flex;[^}]*justify-content: space-between;[^}]*align-items: flex-start;/);
  assert.match(css, /\.external-api-header > \.external-api-switch\s*\{[^}]*width: max-content;[^}]*max-width: 100%;[^}]*justify-self: start;/);
  assert.doesNotMatch(css, /\.external-api-switch\s*\{[^}]*margin-inline: auto/);
});

test('account toggle styling does not broaden intentional full-width segmented controls', () => {
  assert.match(css, /\.strm-segmented-full \.segment\s*\{\s*min-width: 0;/);
  assert.match(css, /\.emby-segmented-full \.segment\s*\{\s*min-width: 0;/);
});



test('account toggle shell fits padding and input baseline without clipping inner buttons', () => {
  const rules = css.slice(css.indexOf('/* Account API toggles fit'));
  assert.match(rules, /\.account-login-sheet \.account-login-controls :is\(\.input, \.select\),[\s\S]*?height: 36px;[\s\S]*?min-height: 36px;/);
  assert.match(rules, /\.account-login-sheet \.segmented > \.segment\s*\{[^}]*height: auto;[^}]*min-height: 0;[^}]*align-self: stretch;[^}]*line-height: 1;/);
});
