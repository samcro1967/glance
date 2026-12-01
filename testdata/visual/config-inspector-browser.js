'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require('playwright');

const base = 'http://127.0.0.1:18080';
const workspace = '/api/config-inspector/workspace';
const snapshot = '/api/config-inspector/snapshot';

async function signIn(context, username) {
    const response = await context.request.post(base + '/api/authenticate', {
        data: { username, password: 'inspector-fixture-password' },
    });
    assert.equal(response.status(), 200);
}

async function checkVisibleMenu(menu) {
    assert.deepEqual(await menu.locator(':scope > *').evaluateAll(elements =>
        elements.map(node => node.dataset.dashboardMenuSection ?? node.localName)),
    ['navigation', 'hr', 'actions', 'hr', 'authentication']);
    assert.deepEqual(await menu.getByRole('link').evaluateAll(links =>
        links.map(link => link.querySelector('span')?.textContent.trim() ?? link.textContent.trim())),
    ['Default', 'Workbench', 'Docs', 'Inspect config']);
    const current = menu.locator('[aria-current="true"]');
    assert.equal(await current.count(), 1);
    assert.equal(await current.locator('span').first().innerText(), 'Default');
    const authentication = menu.locator('[data-dashboard-menu-section="authentication"]');
    assert.deepEqual(await authentication.locator('strong, small, button').allTextContents(),
        ['inspector-admin', 'Signed in locally', 'Log out']);

    const dividers = menu.locator(':scope > hr');
    assert.equal(await dividers.count(), 2);
    for (const divider of await dividers.all()) {
        await divider.scrollIntoViewIfNeeded();
        assert.ok(await divider.isVisible(), 'menu divider is hidden');
        const painted = await divider.evaluate(line => {
            const { x, y, width, height } = line.getBoundingClientRect();
            const style = getComputedStyle(line);
            const transparent = new Set(['transparent', 'rgba(0, 0, 0, 0)']);
            let surface = line.parentElement;
            while (surface && transparent.has(getComputedStyle(surface).backgroundColor)) {
                surface = surface.parentElement;
            }
            return width > 3 * height && height >= 1 &&
                line.checkVisibility({ opacityProperty: true, visibilityProperty: true }) &&
                !transparent.has(style.backgroundColor) &&
                (!surface || style.backgroundColor !== getComputedStyle(surface).backgroundColor) &&
                document.elementFromPoint(x + width / 2, y + height / 2) === line;
        });
        assert.ok(painted, 'menu divider must be visible, painted and inside the viewport');
    }
}

async function inspect(browser, viewport, light, output) {
    const mobile = viewport.width < 700;
    const context = await browser.newContext({ viewport, hasTouch: mobile });
    try {
        await signIn(context, 'inspector-admin');
        if (light) await context.addCookies([{ name: 'theme', value: 'glance-light', url: base }]);
        const page = await context.newPage();
        const errors = [];
        page.on('pageerror', error => errors.push(error.message));
        const dashboardResponse = await page.goto(base);
        assert.equal(dashboardResponse.status(), 200);
        const entry = page.getByRole('link', { name: 'Inspect config', exact: true });
        assert.equal(await page.locator('.desktop-navigation + a[href$="/api/config-inspector/workspace"]').count(), 0);
        let menu;
        if (mobile) {
            const mobileNavigation = page.locator('.mobile-navigation');
            await mobileNavigation.locator('label').filter({ has: page.locator('.mobile-navigation-page-links-input') }).tap();
            menu = mobileNavigation.locator('.dashboard-switcher-mobile');
        } else {
            const trigger = page.getByRole('button', { name: 'Switch dashboard' });
            await trigger.focus();
            await page.keyboard.press('Enter');
            menu = page.locator('.dashboard-switcher-menu').filter({ visible: true });
            await menu.locator('[aria-current="true"]').waitFor();
            assert.equal(await menu.locator('[aria-current="true"]').evaluate(link => link === document.activeElement), true);
            await page.keyboard.press('Escape');
            assert.equal(await trigger.evaluate(node => node === document.activeElement), true);
            await page.keyboard.press('Enter');
        }
        await checkVisibleMenu(menu);
        assert.equal(await entry.filter({ visible: true }).count(), 1);
        await menu.getByRole('link', { name: 'Inspect config', exact: true }).click();
        await page.waitForURL(base + workspace + '?dashboard=0&page=0');
        await page.getByRole('status').filter({ hasText: 'Read-only snapshot of the accepted configuration.' }).waitFor();
        assert.equal(await page.locator('html').getAttribute('data-scheme'), light ? 'light' : 'dark');
        await page.getByLabel('Dashboard', { exact: true }).selectOption({ label: 'Workbench' });
        await page.getByLabel('Page', { exact: true }).selectOption({ label: 'Tools' });
        const tree = page.getByRole('tree', { name: 'Configuration structure' });
        const column = tree.getByRole('treeitem', { name: 'Column 1 · full', exact: true });
        await column.focus();
        assert.equal(await column.getAttribute('aria-expanded'), 'true');
        await page.keyboard.press('ArrowLeft');
        assert.equal(await column.getAttribute('aria-expanded'), 'false');
        await page.keyboard.press('ArrowRight');
        const tools = tree.getByRole('treeitem', { name: 'Daily tools, stack', exact: true });
        await tools.focus();
        await page.keyboard.press('ArrowRight');
        await page.keyboard.press('ArrowDown');
        assert.equal(await tree.getByRole('treeitem', { name: 'Local clock, clock', exact: true }).evaluate(node => node === document.activeElement), true);
        await page.keyboard.press('Enter');
        if (mobile) await page.getByRole('button', { name: 'Properties', exact: true }).tap();
        await page.getByRole('heading', { name: 'Local clock', exact: true }).waitFor();
        const properties = await page.locator('[data-inspector-properties]').innerText();
        assert.match(properties, /config-inspector\/widgets\.yml · Line 6 · Shared by 2 references/);
        assert.doesNotMatch(properties, /Source \d+, line \d+/);
        if (mobile) await page.getByRole('button', { name: 'Layout', exact: true }).tap();
        const layout = page.locator('[data-inspector-layout]');
        assert.deepEqual(await layout.locator('.inspector-columns > [data-width]').evaluateAll(columns =>
            columns.map(column => column.dataset.width)), ['full', 'small']);
        assert.equal(await layout.getByRole('button', { name: 'Local clock, clock', exact: true }).getAttribute('aria-pressed'), 'true');
        await layout.getByRole('button', { name: 'World clocks, group', exact: true }).click();
        if (mobile) await page.getByRole('button', { name: 'Structure', exact: true }).tap();
        assert.equal(await tree.getByRole('treeitem', { name: 'World clocks, group', exact: true }).getAttribute('aria-selected'), 'true');
        await page.getByRole('button', { name: 'Refresh snapshot' }).click();
        await page.getByRole('status').filter({ hasText: 'Read-only snapshot of the accepted configuration.' }).waitFor();
        assert.equal(await tree.getByRole('treeitem', { name: 'World clocks, group', exact: true }).getAttribute('aria-selected'), 'true');
        if (!mobile) {
            const width = await page.locator('#inspector-structure-panel').evaluate(node => node.offsetWidth);
            await page.getByLabel('Panel widths').selectOption('structure');
            assert.ok(await page.locator('#inspector-structure-panel').evaluate(node => node.offsetWidth) > width);
            await page.getByLabel('Panel widths').selectOption('balanced');
        }
        assert.doesNotMatch(await page.locator('main').innerText(), /Protected fixture content|inspector-fixture-password/);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        if (!mobile) {
            await layout.getByText('Group members (2)', { exact: true }).click();
            await layout.getByRole('button', { name: 'Office clock, clock', exact: true }).waitFor();
            const split = layout.getByRole('button', { name: 'split-column', exact: true }).locator('..');
            await split.locator('summary').click();
            await split.locator('[data-columns="2"]').getByRole('button', { name: 'Notes, markdown', exact: true }).waitFor();
        }
        if (output) {
            await fs.mkdir(output, { recursive: true });
            await page.screenshot({ path: path.join(output, light ? 'inspector-narrow-light.png' : 'inspector-desktop-dark.png'), fullPage: true });
            if (mobile) {
                await page.getByRole('button', { name: 'Layout', exact: true }).tap();
                await page.screenshot({ path: path.join(output, 'inspector-narrow-layout.png'), fullPage: true });
                await page.getByRole('button', { name: 'Structure', exact: true }).tap();
            }
        }
        await tree.getByRole('treeitem', { name: 'Include relationships', exact: true }).click();
        if (mobile) {
            const includes = page.getByRole('button', { name: 'Includes', exact: true });
            assert.equal(await includes.getAttribute('aria-pressed'), 'true');
            assert.equal(await page.locator('#inspector-layout-title').evaluate(node => node === document.activeElement), true);
        }
        assert.match(await layout.innerText(), /config-inspector\.yml/);
        assert.doesNotMatch(await layout.innerText(), /(?:^|\s)\/[^\s]/);
        for (const [name, panel, content] of [
            ['Configuration diagnostics', 'Diagnostics', /No configuration diagnostics\./],
            ['Widget types and properties', 'Widget reference', /Widget type/],
        ]) {
            if (mobile) await page.getByRole('button', { name: 'Structure', exact: true }).tap();
            await tree.getByRole('treeitem', { name, exact: true }).click();
            if (mobile) assert.equal(await page.getByRole('button', { name: panel, exact: true }).getAttribute('aria-pressed'), 'true');
            assert.match(await layout.innerText(), content);
            assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        }
        if (mobile) await page.getByRole('button', { name: 'Structure', exact: true }).tap();
        await tree.getByRole('treeitem', { name: 'Footer left', exact: true }).click();
        if (mobile) await page.getByRole('button', { name: 'Layout', exact: true }).tap();
        await layout.getByRole('heading', { name: 'Position 1', exact: true }).waitFor();
        await layout.getByRole('button', { name: 'Footer clock, clock', exact: true }).waitFor();
        await page.route('**' + snapshot, async route => {
            const response = await route.fetch();
            const json = await response.json();
            json.revision = 'new-fixture-revision';
            await route.fulfill({ response, json });
        });
        await page.getByRole('button', { name: 'Refresh snapshot' }).click();
        await page.getByRole('status').filter({ hasText: 'Read-only snapshot of the accepted configuration.' }).waitFor();
        assert.equal(await page.getByLabel('Page', { exact: true }).locator('option:checked').textContent(), 'Home');
        if (mobile) await page.getByRole('button', { name: 'Structure', exact: true }).tap();
        const head = tree.getByRole('treeitem', { name: 'Head widgets', exact: true });
        await head.focus();
        await page.keyboard.press('ArrowRight');
        const statusBar = tree.getByRole('treeitem', { name: /^status-bar/ });
        await statusBar.focus();
        await page.keyboard.press('ArrowRight');
        await tree.getByRole('treeitem', { name: 'Local time, clock', exact: true }).click();
        if (mobile) await page.getByRole('button', { name: 'Layout', exact: true }).tap();
        await layout.locator('[data-composition="strip"]').getByRole('button', { name: 'Local time, clock', exact: true }).waitFor();
        await page.unroute('**' + snapshot);
        await page.route('**' + snapshot, route => route.fulfill({
            json: { unavailable: true, snapshotDiagnostic: {
                code: 'expanded-lines', observed: 40000, limit: 32768, message: 'PRIVATE_SYNTHETIC_SENTINEL',
            } },
        }));
        await page.getByRole('button', { name: 'Refresh snapshot' }).click();
        await page.getByRole('status').filter({ hasText: 'The configuration exceeded the line limit after includes were expanded. Observed 40000, limit 32768.' }).waitFor();
        assert.equal(await page.getByText('PRIVATE_SYNTHETIC_SENTINEL').count(), 0);
        await page.unroute('**' + snapshot);
        await page.getByRole('button', { name: 'Refresh snapshot' }).click();
        await page.getByRole('status').filter({ hasText: 'Read-only snapshot of the accepted configuration.' }).waitFor();
        await page.route('**' + snapshot, route => route.fulfill({ status: 403 }));
        await page.getByRole('button', { name: 'Refresh snapshot' }).click();
        await page.getByRole('status').filter({ hasText: 'Configuration inspector access is unavailable.' }).waitFor();
        assert.equal(await tree.count(), 0);
        assert.equal(await layout.locator('[data-layout-key]').count(), 0);
        assert.deepEqual(errors, []);
        await page.unroute('**' + snapshot);
        await page.goto(base + workspace + '?dashboard=1&page=1');
        await page.getByRole('link', { name: 'Back to dashboard', exact: true }).click();
        await page.waitForURL(base + '/workbench/tools');
    } finally {
        await context.close();
    }
}

async function measureScale(browser, viewport) {
    const context = await browser.newContext({ viewport });
    try {
        await signIn(context, 'inspector-admin');
        const page = await context.newPage();
        const errors = [];
        const requests = [];
        page.on('pageerror', error => errors.push(error.message));
        page.on('request', request => requests.push({ url: request.url(), type: request.resourceType() }));
        await page.addInitScript(() => {
            const observer = new MutationObserver(() => {
                const status = document.querySelector('[data-inspector-status]');
                if (status?.textContent !== 'Read-only snapshot of the accepted configuration.') return;
                observer.disconnect();
                requestAnimationFrame(() => requestAnimationFrame(() => {
                    window.inspectorPaintTime = performance.now();
                }));
            });
            observer.observe(document, { subtree: true, childList: true, characterData: true });
        });
        await page.goto(base + workspace);
        await page.waitForFunction(() => Number.isFinite(window.inspectorPaintTime));
        const initial = await page.evaluate(snapshotPath => {
            const resource = performance.getEntriesByName(location.origin + snapshotPath).at(-1);
            return {
                snapshotBytes: resource.decodedBodySize,
                fetchMs: resource.responseEnd - resource.startTime,
                responseToPaintMs: window.inspectorPaintTime - resource.responseEnd,
                outlineNodes: document.querySelector('[data-inspector-outline]').querySelectorAll('*').length,
            };
        }, snapshot);
        assert.ok(initial.snapshotBytes > 300000);
        assert.ok(initial.responseToPaintMs >= 0);
        await page.getByLabel('Dashboard', { exact: true }).selectOption({ label: 'Workbench' });
        const pageSwitchMs = await page.getByLabel('Page', { exact: true }).evaluate(select => {
            const start = performance.now();
            select.selectedIndex = select.options.length - 1;
            select.dispatchEvent(new Event('change'));
            document.querySelector('[data-inspector-outline]').getBoundingClientRect();
            return performance.now() - start;
        });
        const tree = page.getByRole('tree', { name: 'Configuration structure' });
        await tree.getByRole('treeitem', { name: 'Scale page 16', exact: true }).waitFor();
        assert.equal(await tree.getByRole('treeitem', { name: /Scale fixture widget/ }).count(), 0);
        const group = tree.getByRole('treeitem', { name: 'Scale group, group', exact: true });
        await group.focus();
        await page.keyboard.press('ArrowRight');
        assert.equal(await tree.getByRole('treeitem', { name: /Scale fixture widget/ }).count(), 48);
        assert.doesNotMatch(await page.locator('main').innerText(), /SCALE_TEMPLATE_SENTINEL|SCALE_PROTECTED_SENTINEL/);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        assert.deepEqual(requests.filter(request => !request.url.startsWith(base + '/') ||
            (['fetch', 'xhr', 'image'].includes(request.type) && request.url !== base + snapshot)), []);
        assert.deepEqual(errors, []);
        const output = process.env.GLANCE_INSPECTOR_SCREENSHOTS;
        if (output) await page.screenshot({ path: path.join(output, 'inspector-scale-' + viewport.width + '.png') });
        console.log(JSON.stringify({ viewport: viewport.width, ...initial, pageSwitchMs }));
    } finally {
        await context.close();
    }
}

async function main() {
    const browser = await chromium.launch({
        executablePath: process.env.GLANCE_VISUAL_CHROME || '/usr/bin/google-chrome',
        headless: true,
    });
    try {
        if (process.argv.includes('--scale')) {
            await measureScale(browser, { width: 1440, height: 1000 });
            await measureScale(browser, { width: 390, height: 844 });
            return;
        }
        const context = await browser.newContext();
        assert.equal((await context.request.get(base + snapshot)).status(), 401);
        await signIn(context, 'inspector-viewer');
        const viewer = await context.newPage();
        const assetRequests = [];
        viewer.on('request', request => {
            if (request.url().includes('config-inspector.')) assetRequests.push(request.url());
        });
        await viewer.goto(base);
        assert.equal(await viewer.getByRole('link', { name: 'Inspect config', includeHidden: true }).count(), 0);
        assert.equal((await context.request.get(base + workspace)).status(), 403);
        assert.deepEqual(assetRequests, []);
        await context.close();
        const output = process.env.GLANCE_INSPECTOR_SCREENSHOTS;
        await inspect(browser, { width: 1440, height: 1000 }, false, output);
        await inspect(browser, { width: 390, height: 844 }, true, output);
        console.log('Configuration inspector passed desktop dark and narrow light browser checks.');
    } finally {
        await browser.close();
    }
}

main().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
