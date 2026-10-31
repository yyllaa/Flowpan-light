const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const css = readSource(path.resolve(__dirname, '../../web/assets/app.css'), 'utf8');

test('API detail removes inherited inter-section gaps and keeps a compact footer', () => {
  assert.match(css, /\.dir-modal\.api-breakdown-modal\s*\{[^}]*gap: 0 !important;/);
  assert.match(css, /\.api-breakdown-modal-actions\s*\{[^}]*padding: 6px 16px !important;/);
});

test('full-width mobile action bars do not stack shell and footer bottom padding', () => {
  assert.match(css, /\.modal-mask:not\(\.auth-mask\) > :is\(\.plugin-rule-modal, \.confirm-dialog, \.modal-card\)\s*\{\s*padding-bottom: 0 !important;/);
  assert.match(css, /\.api-breakdown-modal, \.interaction-notify-config-modal\) > :is\([\s\S]*?padding-block: 6px !important;/);
  assert.match(css, /\.interaction-notify-config-modal > \.dir-actions\s*\{\s*margin-bottom: -8px;/);
});

test('compact modal spacing preserves safe areas and mobile button hit targets', () => {
  assert.match(css, /padding: max\(12px, env\(safe-area-inset-top\)\) max\(12px, env\(safe-area-inset-right\)\) max\(12px, env\(safe-area-inset-bottom\)\) max\(12px, env\(safe-area-inset-left\)\)/);
  assert.match(css, /\.account-login-actions\) > \.button\s*\{[^}]*min-height: 36px;/);
});

test('desktop confirmation and plugin action bars use a single 8px inset', () => {
  assert.match(css, /\.plugin-rule-modal-footer\s*\{[^}]*padding: 8px 16px;/);
  assert.match(css, /\.confirm-dialog-actions\s*\{[^}]*padding: 8px 20px;/);
  assert.match(css, /\.organize-condition-modal \.modal-foot\s*\{[^}]*padding: 8px 18px;/);
});


test('short mobile login panels scroll the input body rather than clipping the login button', () => {
  assert.match(css, /\.auth-modal-body\s*\{[^}]*min-height: 0;[^}]*flex: 0 1 auto;[^}]*overflow-y: auto;/);
  assert.match(css, /\.auth-modal-head,\s*\.auth-modal-foot\s*\{\s*flex: 0 0 auto;/);
});

test('mobile text input sizing excludes native checkboxes and radio controls', () => {
  assert.match(css, /input:not\(\[type="checkbox"\]\):not\(\[type="radio"\]\),\s*select,\s*textarea,\s*\.input,\s*\.select\s*\{\s*min-height: 44px;/);
});

test('account selection chips fit their content and wrap long names', () => {
  assert.match(css, /\.plugin-check-option\s*\{[^}]*width: fit-content;[^}]*max-width: 100%;[^}]*min-width: 0;[^}]*min-height: 30px;[^}]*justify-self: start;/);
  assert.match(css, /\.plugin-check-option span\s*\{[^}]*min-width: 0;[^}]*overflow-wrap: anywhere;/);
  assert.match(css, /\.plugin-check-option,\s*\.auth-remember,\s*\.re0-modal \.re0-check\s*\{\s*min-height: 32px;/);
});

test('AI proxy selection aligns the checkbox and label on a single row', () => {
  assert.match(css, /\.ai-config-modal \.ai-proxy-field \.checkbox-row\s*\{[^}]*display: inline-flex;[^}]*width: fit-content;[^}]*gap: 8px;/);
  assert.match(css, /\.ai-config-modal \.ai-proxy-field \.checkbox-row span\s*\{\s*margin: 0;/);
});
