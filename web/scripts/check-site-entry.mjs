import { URL } from 'node:url';
import { chromium } from 'playwright';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { resolve, extname } from 'node:path';
const browser = await chromium.launch({
  executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE,
});
try {
  // Run from a workspace containing the four production builds. All API traffic
  // is synthetic. Real authorization is tested separately by each service.
  for (const site of ['gateway', 'akb', 'eac', 'octop']) {
    const root = resolve(
      {
        gateway: 'ai-governance-gateway/web/dist',
        akb: 'akb/frontend/dist',
        eac: 'eac/web/apps/console/dist',
        octop: 'Octop/src/octop/dashboard',
      }[site],
    );
    const server = createServer(async (req, res) => {
      const name = resolve(root, '.' + new URL(req.url, 'http://localhost').pathname);
      try {
        if (name !== root && !name.startsWith(root + '/')) throw Error();
        const file = await readFile(name === root ? root + '/index.html' : name);
        res.setHeader(
          'Content-Type',
          {
            '.js': 'application/javascript',
            '.css': 'text/css',
            '.svg': 'image/svg+xml',
            '.png': 'image/png',
            '.json': 'application/json',
          }[extname(name)] || 'text/html',
        );
        res.end(file);
      } catch {
        res.writeHead(404);
        res.end();
      }
    });
    await new Promise((r) => server.listen(0, '127.0.0.1', r));
    try {
      for (const width of [1366, 390, 320]) {
        const p = await browser.newPage({
          locale: 'zh-CN',
          serviceWorkers: 'block',
          viewport: { width, height: 850 },
        });
        p.setDefaultTimeout(18000);
        const errors = [];
        p.on('pageerror', (e) => errors.push(e.message.slice(0, 120)));
        const origin = 'http://127.0.0.1:' + server.address().port;
        await p.route('**/*', (r) => {
          const u = new URL(r.request().url());
          if (u.origin !== origin) return r.abort();
          if (site === 'gateway' && u.pathname === '/auth/session')
            return r.fulfill({ status: 401, json: { message: 'test session required' } });
          if (site === 'gateway' && u.pathname === '/auth/config')
            return r.fulfill({ json: { mode: 'oidc' } });
          if (u.pathname === '/api/auth/status' && site === 'akb')
            return r.fulfill({ json: { success: true, data: { enabled: true } } });
          if (u.pathname.startsWith('/api/'))
            return r.fulfill({
              status: 401,
              json: { success: false, message: 'test session required' },
            });
          return r.continue();
        });
        await p.goto(origin);
        if (site === 'gateway') {
          const login = p.locator('a[href="/auth/login"]');
          await login.waitFor();
          await p.keyboard.press('Tab');
          assert.ok(await login.evaluate((el) => el.matches(':focus-visible')));
        } else if (site === 'akb') {
          await p.getByText('管理员入口', { exact: false }).click();
          await p.getByRole('heading', { name: '管理员登录' }).waitFor();
          assert.equal(await p.locator('button[type=submit]').isDisabled(), true);
          await p.getByText('使用普通用户登录', { exact: false }).click();
          await p.getByRole('heading', { name: '欢迎回来' }).waitFor();
        } else if (site === 'eac') {
          await p.locator('summary').click();
          await p.locator('input[type=password]').waitFor();
          await p.getByRole('button', { name: 'English' }).click();
          await p.getByRole('button', { name: '中文' }).click();
          assert.equal(await p.locator('a[href="/auth/login"]').count(), 1);
        } else {
          await p.locator('input[type=password]').first().waitFor();
          await p.getByText('忘记密码？', { exact: true }).first().waitFor();
        }
        assert.equal(
          await p.evaluate(() =>
            globalThis
              .getComputedStyle(globalThis.document.documentElement)
              .getPropertyValue('--suite-brand')
              .trim(),
          ),
          '#0f766e',
        );
        if (site === 'octop')
          assert.equal(await p.locator('html').getAttribute('data-palette'), 'teal');
        if (process.env.SITE_EVIDENCE)
          await p.screenshot({ path: resolve(process.env.SITE_EVIDENCE, site + width + '.png') });
        assert.deepEqual(errors, []);
        assert.ok(
          await p.evaluate(
            () => globalThis.document.documentElement.scrollWidth <= globalThis.innerWidth + 1,
          ),
        );
        console.log(site, width, 'PASS');
        await p.close();
      }
    } finally {
      server.close();
    }
  }
} finally {
  await browser.close();
}
