import { Buffer } from 'node:buffer';
import { chromium, expect } from '@playwright/test';
import { readFileSync } from 'node:fs';
const [root, port] = process.argv.slice(2);
const origin = 'https://127.0.0.1:' + port;
const browser = await chromium.launch({
  executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE,
});
try {
  for (const [who, action] of [
    ['alice', 'submit'],
    ['carol', 'approve'],
    ['ops', 'execute'],
  ]) {
    const context = await browser.newContext({
      ignoreHTTPSErrors: true,
      locale: 'zh-CN',
      clientCertificates: [
        { origin, certPath: root + '/' + who + '.crt', keyPath: root + '/' + who + '.key' },
      ],
    });
    const page = await context.newPage();
    await page.clock.setFixedTime(new Date(1798761600000));
    page.on('dialog', (dialog) => dialog.accept());
    await page.goto(origin);
    await expect(page.locator('#identity')).toContainText(who);
    const file = root + '/reviewed-plan';
    if (action === 'approve') {
      const wrong = JSON.parse(readFileSync(file, 'utf8'));
      wrong.environment = 'prod';
      await page.locator('#file').setInputFiles({
        name: 'wrong.json',
        mimeType: 'application/json',
        buffer: Buffer.from(JSON.stringify(wrong)),
      });
      await expect(page.locator('#message')).toContainText('指纹不匹配');
      await expect(page.locator('#approve')).toBeHidden();
    }
    await page.locator('#file').setInputFiles(file);
    await page.locator('#' + action).click({ timeout: 10000 });
    await expect(page.locator('#message')).toContainText('已确认操作', { timeout: 15000 });
    if (action === 'execute') {
      await expect(page.locator('#state')).toContainText('观察中');
      await expect(page.locator('#history')).toContainText('carol');
      await expect(page.locator('#nodes')).toContainText('放流');
      if (process.env.RELEASE_TEST_SCREENSHOT)
        await page.screenshot({ path: process.env.RELEASE_TEST_SCREENSHOT, fullPage: true });
    }
    await context.close();
  }
} finally {
  await browser.close();
}
