const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
test('audiobook notification uses its own persisted event toggle', () => {
  const window = {};
  for (const file of ['panel-utils.js', 'features/interaction/panel.js']) {
    vm.runInNewContext(readSource(path.resolve(__dirname, '../../web/assets', file), 'utf8'), { window });
  }
  const panel = window.FlowpanInteractionPanel;
  assert.match(panel.coreTemplate, /interactionForm\.notify\.audiobook/);
  assert.match(panel.coreTemplate, />有声书变动<\/button>/);
  assert.match(panel.coreTemplate, /interactionForm\.notify\.strm_incremental/);
  assert.equal(panel.data().interactionForm.notify.audiobook, true);
});
