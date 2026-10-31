const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { startFixture } = require('../tests/browser/fixture.cjs');
const root = path.resolve(__dirname, '..');
async function main() {
  const source = path.resolve(process.env.FLOWPAN_SMOKE_SOURCE || root);
  const output = path.resolve(process.env.FLOWPAN_SMOKE_OUTPUT || path.join(root,'output/browser-smoke'));
  fs.mkdirSync(output, { recursive: true });
  const cli = require.resolve('@playwright/cli/playwright-cli.js');
  const session = 'flowpan-smoke-' + process.pid;
  const config = path.join(output, 'cli.config.json');
  const channel = process.env.FLOWPAN_SMOKE_BROWSER || (process.platform === 'win32' ? 'msedge' : undefined);
  fs.writeFileSync(config, JSON.stringify({ browser:{ browserName:'chromium', launchOptions:{ headless:true, ...(channel ? {channel} : {}) } } }));
  const fixture = await startFixture(source);
  const transcript = [];
  async function command(args) {
    const outputText = await new Promise((resolve,reject) => {
      const child = spawn(process.execPath, [cli, '-s=' + session, ...args], {cwd:root,env:process.env,windowsHide:true});
      let text = '';
      child.stdout.on('data', chunk => text += chunk); child.stderr.on('data', chunk => text += chunk);
      child.on('error',reject); child.on('exit', code => code === 0 ? resolve(text) : reject(Error(text)));
    });
    transcript.push({args,output:outputText});
    return outputText;
  }
  try {
    const opened = await command(['open',fixture.url + '/files','--config=' + config]);
    if (/### Error/.test(opened)) throw Error(opened);
    const code = fs.readFileSync(path.join(root,'tests/browser/smoke.js'),'utf8').replaceAll('__OUTPUT__',output.replace(/\\/g,'/'));
    const result = await command(['run-code',code]);
    if (/### Error/.test(result) || !/### Result[\s\S]*?"status":\s*"BROWSER_SMOKE_OK"/.test(result)) throw Error(result);
    const summary = result.slice(result.indexOf('### Result') + '### Result'.length, result.indexOf('### Ran Playwright code')).trim();
    fs.writeFileSync(path.join(output,'result.json'),summary);
    console.log(summary);
  } finally {
    try { await command(['close']); } finally {
      fs.writeFileSync(path.join(output,'requests.json'),JSON.stringify(fixture.requests,null,2));
      fs.writeFileSync(path.join(output,'transcript.json'),JSON.stringify(transcript,null,2));
      await fixture.close();
    }
  }
}
main().catch(error => { console.error(error); process.exitCode = 1; });
