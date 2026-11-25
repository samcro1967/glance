'use strict';

const assert = require('node:assert/strict');
const { setTimeout: delay } = require('node:timers/promises');
const fs = require('node:fs/promises');
const http = require('node:http');
const https = require('node:https');
const path = require('node:path');
const { chromium } = require('playwright');

const base = 'https://localhost:18443';
const workspace = '/api/config-inspector/workspace';
const snapshot = '/api/config-inspector/snapshot';
const transactions = '/api/config-inspector/editor/transactions';

async function startProxy(directory) {
    const server = https.createServer({
        key: await fs.readFile(path.join(directory, 'key.pem')),
        cert: await fs.readFile(path.join(directory, 'cert.pem')),
    }, (request, response) => {
        const upstream = http.request({
            host: '127.0.0.1', port: 18080, path: request.url, method: request.method,
            headers: { ...request.headers, 'x-forwarded-host': request.headers.host, 'x-forwarded-proto': 'https' },
        }, result => {
            response.writeHead(result.statusCode, result.headers);
            result.pipe(response);
        });
        response.on('close', () => upstream.destroy());
        upstream.on('error', () => {
            if (!response.headersSent && !response.destroyed) response.writeHead(502).end();
        });
        request.pipe(upstream);
    });
    await new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(18443, '127.0.0.1', resolve);
    });
    return server;
}

async function signIn(context, username) {
    const response = await context.request.post(base + '/api/authenticate', {
        data: { username, password: 'editor-fixture-password' },
    });
    assert.equal(response.status(), 200);
}

async function openProperties(page, mobile, clock = false) {
    if (mobile) await page.getByRole('button', { name: 'Structure', exact: true }).tap();
    const tree = page.getByRole('tree', { name: 'Configuration structure' });
    if (clock) {
        const stack = tree.getByRole('treeitem', { name: 'Daily clocks, stack', exact: true });
        await stack.focus();
        await page.keyboard.press('ArrowRight');
        await tree.getByRole('treeitem', { name: 'Fixture clock, clock', exact: true }).focus();
    } else {
        await tree.getByRole('treeitem', { name: 'Editor fixture', exact: true }).focus();
    }
    await page.keyboard.press('Enter');
    if (mobile) await page.getByRole('button', { name: 'Properties', exact: true }).tap();
}

async function writer(browser, directory, mobile) {
    const context = await browser.newContext({
        viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 1000 },
        hasTouch: mobile, ignoreHTTPSErrors: true,
    });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        const errors = [];
        const editorResponses = [];
        page.on('pageerror', error => errors.push(error.message));
        page.on('response', response => {
            if (response.url() === base + '/api/config-inspector/editor') editorResponses.push(response.status());
        });
        assert.equal((await page.goto(base)).status(), 200);
        const editorLinks = page.locator('[data-check-config-editor]');
        await editorLinks.filter({ hasText: /^Edit config$/ }).first().waitFor({ state: 'attached' });
        assert.ok((await editorLinks.allTextContents()).every(label => label === 'Edit config'));
        assert.equal((await page.goto(base + workspace)).status(), 200);
        const center = page.getByRole('checkbox', { name: 'Center vertically', exact: true });
        const width = page.getByRole('combobox', { name: 'Width', exact: true });
        const hide = page.getByRole('checkbox', { name: 'Hide header', exact: true });
        const apply = page.getByRole('button', { name: 'Apply changes', exact: true });
        const discard = page.getByRole('button', { name: 'Discard', exact: true });
        const message = page.locator('[data-inspector-edit-status]');
        const status = page.locator('[data-inspector-status]');
        await openProperties(page, mobile);
        try {
            await center.waitFor({ timeout: 7000 });
        } catch (error) {
            const response = await context.request.get(base + '/api/config-inspector/editor');
            const accepted = await context.request.get(base + snapshot);
            const capability = response.ok() ? await response.json() : {};
            const revision = accepted.ok() ? (await accepted.json()).revision : undefined;
            console.error({
                editorResponses, errors,
                capabilityStatus: response.status(),
                properties: capability.fields?.map(field => field.property),
                matchesSnapshot: revision !== undefined && capability.snapshotRevision === revision,
                unexpired: Date.parse(capability.expires) > Date.now(),
                workspace: await page.locator('main').innerText(),
            });
            throw error;
        }
        assert.equal(await apply.isDisabled(), true);
        const initialCenter = await center.isChecked();
        assert.equal(await width.inputValue(), 'default');
        assert.deepEqual(await width.locator('option').allTextContents(), ['Default', 'Slim', 'Wide']);
        await center.setChecked(!initialCenter);
        assert.match(await message.innerText(), /1 change staged/);
        await openProperties(page, mobile, true);
        assert.equal(await hide.isDisabled(), true, 'draft must restrict the edit to one source file');
        await discard.click();
        assert.equal(await hide.isEnabled(), true);
        await openProperties(page, mobile);
        assert.equal(await center.isChecked(), initialCenter);

        const root = path.join(directory, 'config/glance.yml');
        const leaf = path.join(directory, 'config/nested/clock.yml');
        const rootBefore = await fs.readFile(root, 'utf8');
        const leafBefore = await fs.readFile(leaf, 'utf8');

        if (!mobile) {
            await openProperties(page, mobile, true);
            const initialHide = await hide.isChecked();
            await hide.setChecked(!initialHide);
            let lost = false;
            await page.route('**' + transactions, async route => {
                if (route.request().method() === 'POST' && !lost) {
                    lost = true;
                    const reply = await route.fetch();
                    assert.equal(reply.status(), 200);
                    await route.abort('failed');
                } else {
                    await route.continue();
                }
            });
            await apply.click();
            await message.filter({ hasText: 'Apply is still unresolved' }).waitFor();
            await page.getByRole('button', { name: 'Check apply status', exact: true }).click();
            await status.filter({ hasText: 'Changes applied.' }).waitFor();
            await hide.waitFor();
            assert.equal(await hide.isChecked(), !initialHide);
            assert.equal(await fs.readFile(root, 'utf8'), rootBefore);
            assert.equal(await fs.readFile(leaf, 'utf8'),
                leafBefore.replace('hide-header: ' + initialHide, 'hide-header: ' + !initialHide));
            await page.unroute('**' + transactions);

            await openProperties(page, mobile);
            await center.setChecked(!initialCenter);
            const previous = await (await context.request.get(base + snapshot)).json();
            await fs.writeFile(root, '# External edit\n' + rootBefore);
            await apply.click();
            await status.filter({ hasText: 'Configuration changed' }).waitFor();
            assert.equal(await fs.readFile(root, 'utf8'), '# External edit\n' + rootBefore);
            const expectedLine = previous.snapshot.pages[0].source.line + 1;
            let ready = false;
            for (let attempt = 0; attempt < 50 && !ready; attempt++) {
                const current = await (await context.request.get(base + snapshot)).json();
                if (current.snapshot.pages[0].source.line === expectedLine) {
                    const capability = await context.request.get(base + '/api/config-inspector/editor');
                    ready = capability.ok() && (await capability.json()).snapshotRevision === current.revision;
                }
                if (!ready) await delay(200);
            }
            assert.equal(ready, true, 'the watcher must accept the external edit before opening the mobile workspace');
        } else {
            await center.setChecked(!initialCenter);
            await width.selectOption('wide');
            assert.match(await message.innerText(), /2 changes staged/);
            await apply.click();
            await status.filter({ hasText: 'Changes applied.' }).waitFor();
            await center.waitFor();
            assert.equal(await center.isChecked(), !initialCenter);
            assert.equal(await width.inputValue(), 'wide');
            assert.equal(await fs.readFile(leaf, 'utf8'), leafBefore);
            assert.equal(await fs.readFile(root, 'utf8'),
                rootBefore.replace('center-vertically: ' + initialCenter, 'center-vertically: ' + !initialCenter)
                    .replace('width: default', 'width: wide'));
            const dashboard = await context.newPage();
            try {
                for (const viewport of [{ width: 390, height: 844 }, { width: 1440, height: 1000 }]) {
                    await dashboard.setViewportSize(viewport);
                    assert.equal((await dashboard.goto(base)).status(), 200);
                    await dashboard.locator('.content-bounds.grow.content-bounds-wide').waitFor();
                    assert.equal(await dashboard.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
                }
            } finally {
                await dashboard.close();
            }
            await center.setChecked(initialCenter);
            await context.clearCookies();
            await apply.click();
            await status.filter({ hasText: 'Configuration inspector access is unavailable' }).waitFor();
            assert.equal(await page.locator('[data-inspector-content]').isVisible(), false);
        }
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        assert.deepEqual(errors, []);
        console.log(mobile ? 'Mobile editor behavior passed.' : 'Desktop editor behavior passed.');
    } finally {
        await context.close();
    }
}

async function main() {
    const directory = process.argv[2];
    const proxy = process.argv.includes('--external-proxy') ? undefined : await startProxy(directory);
    let browser;
    try {
        browser = await chromium.launch({
            executablePath: process.env.GLANCE_VISUAL_CHROME || '/usr/bin/google-chrome',
            args: ['--no-sandbox'],
        });
        if (process.argv.includes('--read-only')) {
            const context = await browser.newContext({ ignoreHTTPSErrors: true });
            try {
                await signIn(context, 'fixture-writer');
                const page = await context.newPage();
                const dashboardCapability = page.waitForResponse(response => response.url() === base + '/api/config-inspector/editor/availability');
                assert.equal((await page.goto(base)).status(), 200);
                const dashboardReply = await dashboardCapability;
                if (dashboardReply.ok()) assert.equal((await dashboardReply.json()).writable, 0);
                else assert.equal(dashboardReply.status(), 503);
                assert.ok((await page.locator('[data-check-config-editor]').allTextContents())
                    .every(label => label === 'Inspect config'));
                const capability = page.waitForResponse(response => response.url() === base + '/api/config-inspector/editor');
                assert.equal((await page.goto(base + workspace)).status(), 200);
                const reply = await capability;
                if (reply.ok()) assert.equal((await reply.json()).fields.length, 0);
                else assert.ok([409, 503].includes(reply.status()));
                await page.locator('[data-inspector-content]').waitFor();
                await page.locator('[data-inspector-edit-status]').filter({
                    hasText: /writable filesystem|verifiable sources|Editing is unavailable/,
                }).waitFor();
                assert.equal(await page.getByRole('checkbox').count(), 0);
                assert.equal(await page.getByRole('combobox', { name: 'Width', exact: true }).count(), 0);
                assert.equal((await context.request.get(base + snapshot)).status(), 200);
                console.log('Unsupported bind preserved read-only inspection.');
            } finally {
                await context.close();
            }
            return;
        }
        await writer(browser, directory, false);
        await writer(browser, directory, true);
        const reader = await browser.newContext({ ignoreHTTPSErrors: true });
        try {
            await signIn(reader, 'fixture-reader');
            const page = await reader.newPage();
            assert.equal((await page.goto(base)).status(), 200);
            assert.equal(await page.locator('[data-check-config-editor]').count(), 0);
            const readerLinks = await page.locator('a[href="' + workspace + '"]').allTextContents();
            assert.ok(readerLinks.length > 0 && readerLinks.every(label => label === 'Inspect config'));
            assert.equal((await page.goto(base + workspace)).status(), 200);
            await page.locator('[data-inspector-mode]').filter({ hasText: 'Read only' }).waitFor();
            assert.equal(await page.locator('[data-config-editor]').count(), 0);
            assert.equal(await page.getByRole('checkbox').count(), 0);
            assert.equal(await page.getByRole('combobox', { name: 'Width', exact: true }).count(), 0);
            assert.equal((await reader.request.get(base + snapshot)).status(), 200);
            assert.equal((await reader.request.get(base + '/api/config-inspector/editor')).status(), 403);
        } finally {
            await reader.close();
        }
        console.log('Read-only inspector behavior passed.');
    } finally {
        if (browser) await browser.close();
        if (proxy) {
            proxy.closeAllConnections();
            await new Promise(resolve => proxy.close(resolve));
        }
    }
}

main().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
