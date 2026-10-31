const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = process.env.FLOWPAN_AUTH_SOURCE || path.resolve(__dirname, '../..');
const css = readSource(path.join(root, 'web/assets/app.css'), 'utf8');

function loginNarrowRules() {
  const expression = /@media\s*\(max-width:\s*860px\)\s*\{/g;
  for (const match of css.matchAll(expression)) {
    let cursor = match.index + match[0].length;
    let depth = 1;
    const start = cursor;
    while (depth && cursor < css.length) {
      if (css[cursor] === '{') depth++;
      if (css[cursor] === '}') depth--;
      cursor++;
    }
    const body = css.slice(start, cursor - 1);
    if (body.includes('.auth-modal-body')) return body;
  }
  throw new Error('860px login breakpoint missing');
}

test('login card resets desktop full-height and alignment through the entire 860px breakpoint', () => {
  const rules = loginNarrowRules();
  assert.ok(/\.modal-mask\.auth-mask\s*\{[^}]*place-items:\s*center;/.test(rules), 'center login through 860px');
  assert.ok(/\.auth-modal\s*\{[^}]*height:\s*auto;[^}]*min-height:\s*0;/.test(rules), 'reset full-height through 860px');
  assert.ok(/\.auth-intro\s*\{[^}]*display:\s*none;/.test(rules), 'hide intro at compact breakpoint');
});

test('login fields stay content-sized instead of sharing all available viewport height', () => {
  assert.ok(/\.auth-modal-body\s*\{[^}]*align-content:\s*start;/.test(css), 'content-sized form rows');
  assert.ok(/\.auth-modal-body\s*\{[^}]*flex:\s*0 1 auto;[^}]*overflow-y:\s*auto;/.test(loginNarrowRules()), 'shrinkable scrolling form without growth');
});
