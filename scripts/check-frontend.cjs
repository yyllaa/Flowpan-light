const fs = require('node:fs');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const root = path.resolve(__dirname, '..');
function discoverTests(directory) {
  const tests = fs.readdirSync(directory, { withFileTypes: true })
    .filter(entry => entry.isFile() && entry.name.endsWith('.test.js'))
    .map(entry => path.join(directory, entry.name)).sort();
  if (!tests.length) throw Error('No frontend tests found: ' + directory);
  return tests;
}
function jsFiles(directory) {
  return fs.readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const name = path.join(directory, entry.name);
    return entry.isDirectory() ? jsFiles(name) : entry.name.endsWith('.js') ? [name] : [];
  });
}
function checked(args) {
  const result = spawnSync(process.execPath, args, { cwd: root, stdio: 'inherit' });
  if (result.error) throw result.error;
  if (result.status !== 0) process.exit(result.status || 1);
}
if (require.main === module) {
  const scripts = jsFiles(path.join(root, 'web'));
  if (!scripts.length) throw Error('No frontend JavaScript found');
  for (const file of scripts) checked(['--check', file]);
  const tests = discoverTests(path.join(root, 'tests/frontend'));
  console.log('Frontend test files: ' + tests.length);
  checked(['--test', ...tests]);
}
module.exports = { discoverTests };
