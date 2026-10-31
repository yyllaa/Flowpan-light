const fs = require('node:fs');
const path = require('node:path');
// Read the same entry modules as the browser; source assertions and VM tests
// must not silently keep testing a deleted monolithic implementation.
function readSource(file, encoding, ...options) {
  const source = fs.readFileSync(file, encoding, ...options);
  if (typeof source !== 'string') return source;
  if (String(file).replace(/\\/g, '/').endsWith('/assets/app.js')) {
    const dir = path.dirname(file);
    const dependencies = ['ui/view-bindings.js', 'features/accounts/center.js', 'ui/directory-picker.js', 'ui/global-feedback.js'];
    return dependencies.map(name => fs.readFileSync(path.join(dir, name), 'utf8')).join('\n') + '\n' + source;
  }
  if (String(file).endsWith('.css')) return source.replace(/@import url\("([^"?]+)(?:\?[^" ]*)?"\);/g,
    (_, name) => readSource(path.resolve(path.dirname(file), name), encoding));
  return source;
}
module.exports = { readSource };
