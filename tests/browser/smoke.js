async (page) => {
  const errors = [];
  page.on('pageerror',error => errors.push(error.message));
  page.on('dialog',async dialog => { errors.push('native dialog: ' + dialog.type()); await dialog.dismiss(); });
  await page.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.continue() : route.abort());
  const check = (condition, message) => { if (!condition) throw Error(message); };
  const base = new URL(page.url()).origin;
  const metrics = [];
  await page.waitForSelector('.files-panel');
  await page.setViewportSize({width:1440,height:900});
  await page.screenshot({path:'__OUTPUT__/files-desktop.png'});
  // Exercise the actual context menu and the shared target picker.
  await page.getByText('测试目录',{exact:true}).first().click({button:'right'});
  await page.getByRole('button',{name:'复制',exact:true}).click();
  await page.getByRole('dialog',{name:'复制到',exact:false}).waitFor();
  await page.getByLabel('目标位置',{exact:true}).selectOption('local');
  await page.getByText('测试本机',{exact:true}).click();
  await page.getByRole('navigation',{name:'目标目录路径'}).getByText('测试本机',{exact:true}).waitFor();
  await page.getByLabel('目标位置',{exact:true}).selectOption('pool:fixture');
  check(await page.getByLabel('目标位置',{exact:true}).inputValue() === 'pool:fixture','target account did not switch');
  await page.getByRole('button',{name:'取消',exact:true}).click();
  await page.locator('#dir-picker-title').waitFor({state:'hidden'});

  await page.locator('.topbar-user-trigger').click();
  await page.getByRole('button',{name:'账号中心',exact:true}).click();
  await page.locator('.account-provider-card').filter({hasText:'115 网盘'}).click();
  const account = page.locator('.account-login-sheet');
  await account.getByRole('button',{name:'生成二维码',exact:true}).click();
  await page.locator('.qr-render canvas:visible, .qr-render img:visible').first().waitFor();
  for (const viewport of [{width:1440,height:900},{width:778,height:888},{width:390,height:844}]) {
    await page.setViewportSize(viewport);
    const sizes = await account.evaluate(el => {
      const rect = el.getBoundingClientRect();
      const toggle = el.querySelector('.account-login-controls .segmented');
      const buttons = [...toggle.children].map(x => x.getBoundingClientRect());
      const field=el.querySelector('.account-openapi-field');
      const header=el.querySelector('.external-api-header');
      const external=header.querySelector('.external-api-switch');
      const externalRect=external.getBoundingClientRect();
      const toggleRect=toggle.getBoundingClientRect();
      const headerRect=header.getBoundingClientRect();
      return {x:rect.x,width:rect.width,height:rect.height,scrollWidth:el.scrollWidth,clientWidth:el.clientWidth,toggleHeight:toggle.getBoundingClientRect().height,buttonHeights:buttons.map(x=>x.height),
        labelAligned:Math.abs(toggleRect.left-field.getBoundingClientRect().left)<1,
        rightEdgeDelta:Math.abs(toggleRect.right-externalRect.right),
        externalRightInset:Math.abs(headerRect.right-externalRect.right),
        externalTopInset:Math.abs(headerRect.top-externalRect.top)};
    });
    check(sizes.x >= -1 && sizes.x + sizes.width <= viewport.width+1,'account dialog outside viewport');
    check(sizes.scrollWidth <= sizes.clientWidth+1,'account dialog horizontal overflow');
    check(sizes.buttonHeights.every(height => height <= sizes.toggleHeight+1),'segmented buttons clipped');
    check(sizes.labelAligned,'OPENAPI heading is not aligned with its buttons');
    check(sizes.rightEdgeDelta <= 1,'API toggle right edges are not aligned');
    check(sizes.externalRightInset <= 1 && sizes.externalTopInset <= 1,'external API toggle is not at the header top right');
    metrics.push({viewport,...sizes});
    await page.screenshot({path:'__OUTPUT__/accounts-' + viewport.width + '.png'});
  }
  await page.setViewportSize({width:1440,height:900});
  await account.getByRole('button',{name:'返回',exact:true}).click();
  await page.locator('.account-provider-card').filter({hasText:'115 号池'}).click();
  await account.getByRole('button',{name:'+ 小号',exact:true}).click();
  await page.locator('#sub115-pool-account option').waitFor({state:'attached'});
  await account.getByRole('button',{name:'生成二维码',exact:true}).click();
  await page.locator('.qr-render canvas:visible, .qr-render img:visible').first().waitFor();
  await account.getByRole('button',{name:'删除小号',exact:true}).click();
  const confirmation = page.getByRole('dialog').filter({has:page.getByRole('button',{name:'确认删除',exact:true})});
  await confirmation.getByRole('button',{name:'取消',exact:true}).click();
  check(await page.locator('#sub115-pool-account option').count() === 1,'cancel removed account');
  await page.request.get(base + '/__fixture/reject-delete');
  await account.getByRole('button',{name:'删除小号',exact:true}).click();
  await confirmation.getByRole('button',{name:'确认删除',exact:true}).click();
  await confirmation.getByText('fixture save failed',{exact:true}).waitFor();
  check(await page.locator('#sub115-pool-account option').count() === 1,'failed deletion lost draft');
  await confirmation.getByRole('button',{name:'确认删除',exact:true}).click();
  await account.getByText('还没有号池小号，请先添加。',{exact:true}).waitFor();
  await page.screenshot({path:'__OUTPUT__/pool-empty.png'});
  await account.locator('.modal-close').click();

  // The feedback layer still opens, edits and cancels the auth settings form.
  await page.locator('.topbar-user-trigger').click();
  await page.locator('.topbar-user-profile').click();
  await page.locator('.auth-settings-modal input').first().fill('draft-name');
  await page.locator('.auth-settings-modal').getByRole('button',{name:'取消',exact:true}).click();
  await page.locator('.auth-settings-modal').waitFor({state:'hidden'});

  await page.getByRole('button',{name:'辅助插件',exact:true}).click();
  await page.getByText('115回收站清理',{exact:true}).first().click();
  await page.getByRole('dialog').waitFor();
  await page.getByRole('dialog').getByRole('button',{name:'运行记录',exact:true}).click();
  await page.getByText('暂无运行记录',{exact:false}).first().waitFor();
  await page.screenshot({path:'__OUTPUT__/plugin-records.png'});
  await page.getByRole('dialog').getByRole('button',{name:'关闭',exact:true}).first().click();

  await page.getByRole('button',{name:'有声书',exact:true}).click();
  await page.getByText('回归测试书籍',{exact:true}).first().waitFor();
  await page.locator('.audiobook-item-play').first().click();
  await page.waitForFunction(() => {const audio=document.querySelector('audio');return audio && !audio.paused && audio.currentTime > 0;});
  await page.screenshot({path:'__OUTPUT__/playback.png'});
  const playback = await page.locator('audio').evaluate(audio => ({paused:audio.paused,currentTime:audio.currentTime,readyState:audio.readyState,error:audio.error?.code || null}));
  const requests = await (await page.request.get(base + '/__fixture/requests')).json();
  check(requests.some(x=>x.path==='/fixture-audio.wav'),'no actual audio bytes requested');
  check(requests.filter(x=>x.path==='/api/sub115/pool' && x.method==='POST').length >= 2,'delete/retry writes missing');
  check(!errors.length,errors.join('\n'));
  return {status:'BROWSER_SMOKE_OK',flows:['file-copy-targets','main-and-pool-qr','delete-cancel-error-retry','global-auth-dialog','plugin-records-dialog','real-audio-playback'],metrics,playback};
}
