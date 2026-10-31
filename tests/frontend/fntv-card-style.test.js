const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.resolve(__dirname, '../..');
test('FNTV settings card shares the common surface and left accent convention', () => {
  const css = readSource(path.join(root, 'web/assets/features/fntv/panel.css'), 'utf8');
  const rule = css.match(/\.core-config-button\.fntv\s*\{([^}]+)\}/)?.[1];
  assert.ok(rule);
  assert.match(rule, /border-left:\s*3px solid #14b8a6/);
  assert.doesNotMatch(rule, /background|border-color/);
  const html = readSource(path.join(root, 'web/index.html'), 'utf8');
  assert.match(html, /features\/fntv\/panel\.css\?v=fntv-card-20261028/);
});
