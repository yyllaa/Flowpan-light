const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.resolve(__dirname, '../..');
test('organize header compacts only its own title and module toolbar', () => {
  const css = readSource(path.join(root, 'web/assets/app.css'), 'utf8');
  assert.match(css, /\.main > \.workspace-head-organize\s*\{[^}]*min-height:\s*0;[^}]*padding-top:\s*8px;[^}]*padding-bottom:\s*4px;/);
  assert.match(css, /section\.config-panel \.organize-module-card\s*\{[^}]*padding:\s*0;[^}]*border:\s*0;/);
  assert.match(css, /section\.config-panel \.organize-module-card \.transfer-card-head\s*\{[^}]*min-height:\s*34px;[^}]*margin-bottom:\s*0;/);
  assert.match(css, /section\.config-panel \.organize-layout\s*\{\s*gap:\s*8px;/);
  const html = readSource(path.join(root, 'web/index.html'), 'utf8');
  assert.match(html, /app\.css\?v=auth-layout-20261029/);
});
