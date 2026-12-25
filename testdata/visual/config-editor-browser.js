'use strict';

const assert = require('node:assert/strict');
const { setTimeout: delay } = require('node:timers/promises');
const fs = require('node:fs/promises');
const http = require('node:http');
const https = require('node:https');
const path = require('node:path');
const { chromium } = require('playwright');
const { stageNamedClock } = require('./config-editor-acceptance.js');
const { recordWorkflow } = require('./config-editor-recording.js');

const base = 'https://localhost:18443';
const workspace = '/api/config-inspector/workspace';
const snapshot = '/api/config-inspector/snapshot';
const transactions = '/api/config-inspector/editor/transactions';
const isCapabilityResponse = response => new URL(response.url()).pathname === '/api/config-inspector/editor' && response.request().method() === 'GET';

// Navigation now loads the bounded active context before its controls exist.
async function selectEditorContext(page, picker, value) {
    await picker.selectOption(value);
    await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
}

const directEditorOrigin = 'http://editor-http.test:18080';

function forwardFixtureRequest(request, response, options) {
    const upstream = http.request({
        host: '127.0.0.1', port: 18080, method: request.method, ...options,
    }, result => {
        response.writeHead(result.statusCode, result.headers);
        result.pipe(response);
    });
    response.on('close', () => upstream.destroy());
    upstream.on('error', () => {
        if (!response.headersSent && !response.destroyed) response.writeHead(502).end();
    });
    request.pipe(upstream);
}

async function startProxy(directory, localAddress) {
    const server = https.createServer({
        key: await fs.readFile(path.join(directory, 'key.pem')),
        cert: await fs.readFile(path.join(directory, 'cert.pem')),
    }, (request, response) => forwardFixtureRequest(request, response, {
        path: request.url, localAddress,
        headers: { ...request.headers, 'x-forwarded-host': request.headers.host, 'x-forwarded-proto': 'https' },
    }));
    await new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(18443, '127.0.0.1', resolve);
    });
    return server;
}

// Give Chromium a regular, non-secure HTTP origin without configuring test DNS.
// The fixture proxy accepts only this origin and sends Glance the public Host.
async function startDirectFixtureProxy() {
    const server = http.createServer((request, response) => {
        if (!request.url.startsWith(directEditorOrigin + '/')) {
            response.writeHead(403).end();
            return;
        }
        forwardFixtureRequest(request, response, {
            path: request.url.slice(directEditorOrigin.length), headers: request.headers,
        });
    });
    await new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(0, '127.0.0.1', resolve);
    });
    return server;
}

async function signIn(context, username, origin = base, password = 'editor-fixture-password') {
    const response = await context.request.post(origin + '/api/authenticate', {
        data: { username, password }, maxRedirects: 0, timeout: 5000,
    });
    assert.equal(response.status(), 200);
    return response;
}

async function openDashboardFromAnotherSite(page, origin = base) {
    const source = new URL(origin).hostname === "127.0.0.1" ? "localhost" : "127.0.0.1";
    // Chromium assigns the fetch metadata from the initiating document.
    const launcher = http.createServer((_, response) => {
        response.writeHead(200, { 'Content-Type': 'text/html' });
        response.end('<a href="' + origin + '/">Open dashboard</a>');
    });
    await new Promise((resolve, reject) => {
        launcher.once('error', reject);
        launcher.listen(0, '127.0.0.1', resolve);
    });
    try {
        await page.goto('http://' + source + ':' + launcher.address().port);
        const [navigation] = await Promise.all([
            page.waitForResponse(response => response.url() === origin + '/' && response.request().isNavigationRequest()),
            page.getByRole('link', { name: 'Open dashboard' }).click(),
        ]);
        assert.equal(navigation.status(), 200);
        const headers = await navigation.request().allHeaders();
        if (origin === directEditorOrigin) {
            // Chromium omits Fetch Metadata on this non-secure HTTP origin.
            assert.equal(headers['sec-fetch-site'], undefined);
        } else {
            assert.equal(headers['sec-fetch-site'], 'cross-site');
            assert.equal(headers['sec-fetch-mode'], 'navigate');
            assert.equal(headers['sec-fetch-dest'], 'document');
        }
    } finally {
        launcher.closeAllConnections();
        await new Promise(resolve => launcher.close(resolve));
    }
}

function openDashboardMenu(page, mobile) {
    return mobile
        ? page.locator('.mobile-navigation label').filter({
            has: page.locator('.mobile-navigation-page-links-input'),
        }).tap()
        : page.getByRole('button', { name: 'Switch dashboard', exact: true }).press('Enter');
}

async function dashboardEditorEntry(browser) {
    for (const mobile of [false, true]) {
        const context = await browser.newContext({
            viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 1000 },
            hasTouch: mobile, ignoreHTTPSErrors: true,
        });
        try {
            await signIn(context, 'fixture-writer');
            const page = await context.newPage();
            await openDashboardFromAnotherSite(page);
            const editorLinks = page.locator('[data-check-config-editor]');
            assert.equal(await editorLinks.count(), 2,
                'Cross-site dashboard must offer the editor in both menus');
            await editorLinks.filter({ hasText: /^Edit config$/ }).first().waitFor({ state: 'attached' });
            await openDashboardMenu(page, mobile);
            const menu = mobile ? page.locator('.mobile-navigation-actions')
                : page.locator('.dashboard-switcher-menu').filter({ visible: true });
            await menu.getByRole('link', { name: 'Edit config', exact: true }).click();
            await page.waitForURL(url => url.origin === base && url.pathname === workspace);
            await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
            console.log('Cross-site dashboard opened the writable editor through the ' + (mobile ? 'mobile' : 'desktop') + ' menu.');
        } finally {
            await context.close();
        }
    }
}

async function selectItem(page, name, parents = []) {
    if (await page.locator("[data-config-editor]").count()) {
        await page.locator("[data-inspector-mode]")
            .filter({ hasText: /^Editable$/ }).waitFor();
    }
    const treeTab = page.getByRole('button', { name: 'Structure', exact: true });
    if (await treeTab.isVisible()) await treeTab.click();
    const tree = page.getByRole('tree', { name: 'Configuration structure' });
    for (const label of parents) {
        const parent = tree.getByRole('treeitem', { name: label, exact: true });
        if (await parent.getAttribute('aria-expanded') === 'false') {
            await parent.locator(':scope > .inspector-tree-line [data-tree-toggle]').click();
        }
    }
    await tree.getByRole('treeitem', { name, exact: true }).locator(':scope > .inspector-tree-line .inspector-tree-label').click();
}

async function openManagement(page, kind) {
    if (kind === 'dashboard' || kind === 'page') {
        const trigger = page.locator('[data-navigation-actions="' + kind + '"]');
        await trigger.waitFor();
        if (await trigger.getAttribute('aria-expanded') !== 'true') await trigger.click();
        return page.locator('[data-inspector-item-actions]:popover-open');
    }
    const layoutTab = page.getByRole("button", { name: "Layout", exact: true });
    if (await layoutTab.isVisible()) await layoutTab.click();
    const management = page.locator("[data-layout-management]");
    await management.waitFor();
    return management;
}

async function dashboardPages(page) {
    return openManagement(page, 'page');
}

async function selectCollection(page, name, parents = []) {
    await selectItem(page, name, parents);
    return openManagement(page, 'collection');
}

async function treeAdd(page, row, button) {
    const treeTab = page.getByRole("button", { name: "Structure", exact: true });
    if (await treeTab.isVisible()) await treeTab.click();

    const item = page.getByRole("treeitem", { name: row, exact: true });
    await item.locator(":scope > .inspector-tree-line .inspector-tree-label").click();

    const layoutTab = page.getByRole("button", { name: "Layout", exact: true });
    if (await layoutTab.isVisible()) await layoutTab.click();

    const name = button === "Add widget" && /, (group|stack|split-column)$/.test(row)
        ? "Add member" : button;

    return page.locator("[data-layout-management]")
        .getByRole("button", { name, exact: true });
}

async function openProperties(page, mobile, clock = false) {
    if (clock) await selectItem(page, 'Fixture clock, clock', ['Editor fixture', 'Column 1 · full', 'Daily clocks, stack']);
    else await selectItem(page, 'Editor fixture');
}

let evidence;
async function screenshot(page, name) {
    if (evidence) return evidence.capture(page, name.replace(/\.png$/, ""), { walk: true });
    if (process.env.GLANCE_EDITOR_SCREENSHOTS) {
        await page.screenshot({ path: path.join(process.env.GLANCE_EDITOR_SCREENSHOTS, name), fullPage: true });
    }
}

async function submitReview(page, trigger, captureName) {
    await trigger.click();
    const review = page.getByRole('dialog', { name: 'Review changes' });
    await review.getByRole('heading', { name: 'Review changes', exact: true }).waitFor();
    if (captureName) await screenshot(page, captureName);
    const confirmation = review.getByRole('checkbox');
    if (await confirmation.count()) {
        const apply = review.getByRole('button', { name: 'Apply changes', exact: true });
        assert.equal(await apply.isDisabled(), true);
        await confirmation.check();
    }
    await review.getByRole('button', { name: 'Apply changes', exact: true }).click();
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
            if (isCapabilityResponse(response)) editorResponses.push(response.status());
        });
        // Shorten the first summary lifetime to exercise expiry in both menus.
        const availability = base + "/api/config-inspector/editor/availability";
        await page.clock.install();
        await page.route(availability, async route => {
            const response = await route.fetch();
            const capability = await response.json();
            capability.expires = new Date(Date.now() + 5000).toISOString();
            await route.fulfill({ response, json: capability });
        }, { times: 1 });
        assert.equal((await page.goto(base)).status(), 200);
        const editorLinks = page.locator('[data-check-config-editor]');
        assert.equal(await editorLinks.count(), 2);
        await editorLinks.filter({ hasText: /^Edit config$/ }).first().waitFor({ state: 'attached' });
        assert.ok((await editorLinks.allTextContents()).every(label => label === 'Edit config'));
        await page.clock.fastForward(6000);
        assert.ok((await editorLinks.allTextContents()).every(label => label === "Edit config"));
        const [refreshedCapability] = await Promise.all([
            page.waitForResponse(response => response.url() === availability),
            openDashboardMenu(page, mobile),
        ]);
        assert.ok((await refreshedCapability.json()).writable > 0);
        if (mobile) {
            const theme = page.getByRole('button', { name: 'Change theme', exact: true });
            assert.equal(await theme.getAttribute('tabindex'), '0');
            await theme.press('Enter');
            await theme.and(page.locator('[aria-expanded="true"]')).waitFor();
            await page.keyboard.press('Escape');
            await theme.and(page.locator('[aria-expanded="false"]')).waitFor();
        }
        const menu = mobile ? page.locator('.mobile-navigation-actions')
            : page.locator('.dashboard-switcher-menu').filter({ visible: true });
        const editConfig = menu.getByRole('link', { name: 'Edit config', exact: true });
        assert.equal(await editConfig.count(), 1);
        await editConfig.click();
        await page.waitForURL(url => url.origin === base && url.pathname === workspace);
        await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
        const returnPage = await context.newPage();
        try {
            assert.equal((await returnPage.goto(base + workspace + '?dashboard=1&page=1')).status(), 200);
            await returnPage.getByRole('link', { name: 'Back to dashboard', exact: true }).click();
            await returnPage.waitForURL(base + '/workbench/second-fixture');
        } finally {
            await returnPage.close();
        }
        const center = page.getByRole('checkbox', { name: 'Center vertically', exact: true });
        const width = page.getByRole('combobox', { name: 'Width', exact: true });
        const hide = page.getByRole('checkbox', { name: 'Hide header', exact: true });
        const apply = page.getByRole('button', { name: 'Review & apply', exact: true });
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
        const settings = page.locator('[data-inspector-properties]');
        const name = settings.locator('dt').filter({ hasText: /^Name$/ });
        assert.equal(await settings.getByRole('heading', { name: 'Layout', exact: true }).isVisible(), true);
        const more = settings.getByText(/Show all settings/);
        assert.equal(await settings.getByRole('heading', { name: 'Navigation', exact: true }).isVisible(), false);
        await more.click();
        assert.equal(await settings.getByRole("heading", { name: "Navigation", exact: true }).isVisible(), true);
        assert.equal(await settings.getByText("Propagate degraded status", { exact: true }).isVisible(), true);
        await more.click();
        assert.equal(await name.isVisible(), false);
        assert.equal(await page.getByText('Advanced source information', { exact: true }).count(), 0);
        const source = settings.locator('.inspector-source-block');
        assert.equal(await source.getByRole('heading', { name: 'Source', exact: true }).count(), 1);
        assert.match(await source.locator('.inspector-source-label').first().textContent(), /^glance\.yml · Line [1-9][0-9]*/);
        assert.equal(await source.locator(':scope > button, :scope > a').count(), 0);
        assert.equal(await settings.getByText('Include actions require a verified literal block', { exact: false }).count(), 0);
        const configuration = page.getByRole('combobox', { name: 'Configuration', exact: true });
        const pagePicker = page.getByRole('combobox', { name: 'Page', exact: true });
        const navigation = page.getByRole('navigation', { name: 'Configuration navigation' });
        const pageOption = await pagePicker.inputValue();
        assert.deepEqual(await configuration.locator('option').allTextContents(),
            ['Global', 'Default', 'Workbench', 'Included', ...(evidence ? ['Registry'] : [])]);
        assert.deepEqual(await pagePicker.locator('option').allTextContents(), ['Editor fixture', 'Second fixture']);
        assert.equal(await navigation.getByRole('combobox').count(), mobile ? 2 : 3);
        assert.equal(await page.locator('[data-inspector-layout]').isVisible(), !mobile);
        await selectEditorContext(page, configuration, { label: 'Workbench' });
        try {
            await page.waitForFunction(() => {
                const dashboard = document.querySelector("#inspector-dashboard");
                const pages = document.querySelector("#inspector-page");
                return dashboard?.selectedOptions[0]?.textContent === "Workbench" &&
                    [...pages.options].map(option => option.textContent).join("|") === "Second fixture";
            }, null, { timeout: 5000 });
        } catch (error) {
            console.error("CONTEXT SWITCH FAILURE", await page.evaluate(() => ({
                dashboard: document.querySelector("#inspector-dashboard")?.value,
                dashboardLabel: document.querySelector("#inspector-dashboard")?.selectedOptions[0]?.textContent,
                pages: [...document.querySelector("#inspector-page").options].map(option => option.textContent),
                status: document.querySelector("[data-inspector-edit-status]")?.textContent,
                selection: document.querySelector("#inspector-selection")?.textContent
            })));
            throw error;
        }
        assert.deepEqual(await pagePicker.locator('option').allTextContents(), ['Second fixture']);
        await selectEditorContext(page, configuration, 'global');
        assert.equal(await pagePicker.isVisible(), false);
        assert.equal(await navigation.getByRole('combobox').count(), mobile ? 1 : 2);
        const tree = page.getByRole('tree', { name: 'Configuration structure' });
        assert.equal(await tree.getByRole('treeitem', { name: 'Editor fixture', exact: true }).count(), 0);
        assert.equal(await tree.getByRole('treeitem', { name: 'Configuration diagnostics', exact: true }).count(), 0);
        await selectItem(page, 'Global theme');
        await settings.getByRole('checkbox', { name: 'Light', exact: true }).waitFor();
        if (!mobile) await screenshot(page, 'editor-global.png');
        await selectEditorContext(page, configuration, { label: 'Default' });
        assert.equal(await pagePicker.inputValue(), pageOption);
        await openProperties(page, mobile);
        await screenshot(page, mobile ? 'editor-mobile.png' : 'editor-desktop.png');
        const actionBar = page.locator('[data-inspector-edit-bar]');
        assert.equal(await actionBar.isVisible(), false);
        assert.equal(await actionBar.locator('[data-inspector-apply]').isDisabled(), true);
        const initialCenter = await center.isChecked();
        assert.equal(await width.inputValue(), 'default');
        assert.deepEqual(await width.locator('option').allTextContents(), ['Default', 'Slim', 'Wide']);
        await center.setChecked(!initialCenter);
        await actionBar.waitFor({ state: 'visible' });
        assert.match(await message.innerText(), /1 change staged/);
        if (!mobile) {
            await Promise.all([
                page.waitForEvent('dialog').then(async dialog => {
                    assert.equal(dialog.type(), 'beforeunload');
                    await dialog.dismiss();
                }),
                page.getByRole('link', { name: 'Back to dashboard', exact: true }).click(),
            ]);
            assert.match(await message.innerText(), /1 change staged/);
        }
        await selectEditorContext(page, configuration, 'global');
        assert.equal(await pagePicker.isVisible(), false);
        await selectItem(page, 'Footer right');
        await page.getByRole('heading', { name: 'Footer right', exact: true }).waitFor();
        assert.match(await message.innerText(), /1 change staged/);
        assert.equal(await page.getByRole('button', { name: 'Refresh', exact: true }).isDisabled(), true);
        await selectItem(page, 'Files & includes');
        await page.getByRole('heading', { name: 'Files & includes', exact: true }).waitFor();
        await selectEditorContext(page, configuration, { label: 'Default' });
        await openProperties(page, mobile);
        assert.equal(await pagePicker.inputValue(), pageOption);
        assert.equal(await center.isChecked(), !initialCenter);
        await apply.click();
        const review = page.getByRole('dialog', { name: 'Review changes' });
        await review.getByText('Editor fixture · Center vertically').waitFor();
        assert.equal(await review.evaluate(dialog => {
            const { left, right, top, bottom } = dialog.getBoundingClientRect();
            return left > 0 && right < innerWidth && top >= 0 && bottom <= innerHeight &&
                dialog.scrollWidth <= dialog.clientWidth;
        }), true);
        await review.getByRole('button', { name: 'Continue editing' }).click();
        assert.match(await message.innerText(), /1 change staged/);
        await openProperties(page, mobile, true);
        assert.equal(await center.count(), 0);
        assert.equal(await width.count(), 0);
        assert.equal(await page.getByRole('heading', { name: 'Fixture clock', exact: true }).isVisible(), true);
        if (!mobile) await screenshot(page, 'editor-nested.png');
        assert.equal(await hide.isEnabled(), true, 'the second verified source must remain editable');
        await hide.setChecked(!await hide.isChecked());
        assert.match(await message.innerText(), /2 changes staged across 2 sources/);
        await discard.click();
        await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
        assert.equal(await hide.isEnabled(), true);
        await openProperties(page, mobile);
        assert.equal(await center.isChecked(), initialCenter);

        const root = path.join(directory, 'config/glance.yml');
        const leaf = path.join(directory, 'config/nested/clock.yml');
        const rootBefore = await fs.readFile(root, 'utf8');
        const leafBefore = await fs.readFile(leaf, 'utf8');
        const metadata = async file => {
            const stat = await fs.stat(file);
            return [stat.mode, stat.uid, stat.gid];
        };
        const rootMetadata = await metadata(root);
        const leafMetadata = await metadata(leaf);
        // Apply and reverse a two-source draft through the actual desktop and
        // mobile UI. Later tests continue from their original fixture image.
        await center.setChecked(!initialCenter);
        await openProperties(page, mobile, true);
        const batchHide = await hide.isChecked();
        await hide.setChecked(!batchHide);
        await apply.click();
        const multiReview = page.getByRole('dialog', { name: 'Review changes' });
        assert.deepEqual(await multiReview.locator('.inspector-review-source').allTextContents(),
            ['glance.yml', 'nested/clock.yml']);
        assert.equal(await multiReview.locator('.inspector-review-operations > li').count(), 2);
        assert.equal(await multiReview.locator('li details[open]').count(), 0);
        await screenshot(page, mobile ? 'mobile-multi-file-review.png' : 'desktop-multi-file-review.png');
        await multiReview.getByRole('button', { name: 'Apply changes', exact: true }).click();
        await status.filter({ hasText: 'Changes applied.' }).waitFor();
        try {
            await hide.waitFor();
        } catch (error) {
            console.error({ status: await status.textContent(), editing: await message.textContent(),
                selection: await page.locator('#inspector-selection').textContent() });
            await screenshot(page, mobile ? 'mobile-batch-failure.png' : 'desktop-batch-failure.png');
            throw error;
        }
        assert.equal(await hide.isChecked(), !batchHide);
        assert.equal(await fs.readFile(root, 'utf8'), rootBefore.replace('center-vertically: ' + initialCenter, 'center-vertically: ' + !initialCenter));
        assert.equal(await fs.readFile(leaf, 'utf8'), leafBefore.replace('hide-header: ' + batchHide, 'hide-header: ' + !batchHide));
        assert.deepEqual(await metadata(root), rootMetadata);
        assert.deepEqual(await metadata(leaf), leafMetadata);
        await hide.setChecked(batchHide);
        await openProperties(page, mobile);
        await center.setChecked(initialCenter);
        await submitReview(page, apply);
        await status.filter({ hasText: 'Changes applied.' }).waitFor();
        await center.waitFor();
        assert.equal(await center.isChecked(), initialCenter);
        assert.equal(await fs.readFile(root, 'utf8'), rootBefore);
        assert.equal(await fs.readFile(leaf, 'utf8'), leafBefore);
        assert.deepEqual(await metadata(root), rootMetadata);
        assert.deepEqual(await metadata(leaf), leafMetadata);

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
            await submitReview(page, apply);
            await message.filter({ hasText: 'Apply is still unresolved' }).waitFor();
            await screenshot(page, 'apply-unresolved.png');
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
            await submitReview(page, apply);
            await status.filter({ hasText: 'Configuration changed' }).waitFor();
            await screenshot(page, 'revision-conflict.png');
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
            await submitReview(page, apply);
            await status.filter({ hasText: 'Changes applied.' }).waitFor();
            await center.waitFor();
            assert.equal(await configuration.locator('option:checked').textContent(), 'Default');
            assert.equal(await pagePicker.inputValue(), pageOption);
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
            await submitReview(page, apply);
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

async function propertyLifecycle(browser, directory) {
    const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1366, height: 900 } });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        const apply = page.getByRole('button', { name: 'Review & apply', exact: true });
        const applied = page.locator('[data-inspector-status]').filter({ hasText: 'Changes applied.' });
        const leaf = path.join(directory, 'config/nested/clock.yml');
        const original = await fs.readFile(leaf, 'utf8');
        const layout = page.locator('[data-layout-management]');
        await selectItem(page, 'Daily clocks, stack', ['Editor fixture', 'Column 1 · full']);
        await (await treeAdd(page, 'Daily clocks, stack', 'Add widget')).click();
        const library = page.getByRole('dialog', { name: 'Widget library' });
        const search = library.getByRole('searchbox', { name: 'Search widgets' });
        await page.setViewportSize({ width: 320, height: 740 });
        const libraryList = library.locator('.inspector-library-list');
        assert.equal(await libraryList.evaluate(list => getComputedStyle(list).gridTemplateColumns.split(' ').length), 2);
        await library.getByRole('button', { name: 'Environment', exact: true }).waitFor();
        const cancel = library.getByRole('button', { name: 'Cancel', exact: true });
        const bounds = await cancel.boundingBox();
        assert.ok(bounds && bounds.y >= 0 && bounds.y + bounds.height <= 740, 'Cancel must be visible without scrolling');
        await screenshot(page, 'widget-library-narrow.png');
        await cancel.click();
        await library.waitFor({ state: 'hidden' });
        const trigger = await treeAdd(page, 'Daily clocks, stack', 'Add widget');
        await trigger.click();
        await page.keyboard.press('Escape');
        await library.waitFor({ state: 'hidden' });
        assert.equal(await trigger.evaluate(button => document.activeElement === button), true);
        await (await treeAdd(page, 'Daily clocks, stack', 'Add widget')).click();
        await page.setViewportSize({ width: 1366, height: 900 });
        await search.fill('no such widget');
        await library.getByText('No matching widgets.').waitFor();
        await search.fill('clock');
        if (process.env.GLANCE_EDITOR_SCREENSHOTS) {
            await screenshot(page, 'widget-library.png');
        }
        await library.getByRole('button', { name: 'Clock', exact: true }).click();
        await library.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await submitReview(page, apply, 'review-staged-change.png');
        await applied.waitFor();
        assert.equal(await fs.readFile(leaf, 'utf8'), original + '- type: clock\n');
        await selectItem(page, 'Clock, clock', ['Editor fixture', 'Column 1 · full', 'Daily clocks, stack']);
        await layout.getByRole('button', { name: 'Remove widget', exact: true }).click();
        const [removed] = await Promise.all([
            page.waitForResponse(response => response.url() === base + transactions && response.request().method() === 'POST'),
            submitReview(page, apply),
        ]);
        assert.equal((await removed.json()).outcome, 'activated');
        assert.equal(await fs.readFile(leaf, 'utf8'), original);
        console.log('Adding and removing a widget preserved the nested source.');
    } finally {
        await context.close();
    }
}

async function widgetTransferLifecycle(browser, directory) {
    const context = await browser.newContext({
        ignoreHTTPSErrors: true,
        viewport: { width: 1366, height: 900 },
    });
    try {
        await signIn(context, "fixture-layout-writer");
        const page = await context.newPage();
        await page.goto(base + workspace);
        const root = path.join(directory, "config/glance.yml");
        const original = await fs.readFile(root, "utf8");

        await selectItem(page, "Fixture clock, clock",
            ["Editor fixture", "Column 1 · full", "Daily clocks, stack"]);

        const layout = page.locator("[data-layout-management]");
        await layout.waitFor();

        for (const removed of [
            "Duplicate widget",
            "Duplicate widget to",
            "Move widget to",
            "Move consecutive widgets",
        ]) {
            assert.equal(await layout.getByRole("button", {
                name: removed, exact: true,
            }).count(), 0, removed + " must remain retired");
        }

        assert.equal(await page.locator(
            "#inspector-structure-panel .inspector-context-trigger"
        ).count(), 0);

        assert.equal(await page.locator(
            "[data-inspector-properties] [data-editor-action]"
        ).count(), 0);

        assert.equal(await fs.readFile(root, "utf8"), original);
        console.log("Retired widget transfer controls are unavailable in all three panels.");
    } finally {
        await context.close();
    }
}

async function pageOrder(browser, directory) {
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await signIn(context, 'fixture-writer');
        const tab = await context.newPage();
        await tab.goto(base + workspace);
        const page = tab.getByRole('combobox', { name: 'Page', exact: true });
        const root = path.join(directory, 'config/glance.yml');
        const before = await fs.readFile(root, 'utf8');
        await (await openManagement(tab, 'page')).getByRole('button', { name: 'Move page down', exact: true }).click();
        await submitReview(tab, tab.getByRole('button', { name: 'Review & apply', exact: true }));
        await tab.locator('[data-inspector-status]').filter({ hasText: 'Changes applied.' }).waitFor();
        assert.deepEqual(await page.locator('option').allTextContents(), ['Second fixture', 'Editor fixture']);
        assert.equal(await page.locator('option:checked').textContent(), 'Editor fixture');
        assert.equal(await fs.readFile(root, 'utf8'), before.replace(
            '    - editor-fixture # first comment stays with this page\n    - second-fixture\n',
            '    - second-fixture\n    - editor-fixture # first comment stays with this page\n',
        ));
        const moveUp = (await openManagement(tab, 'page')).getByRole('button', { name: 'Move page up', exact: true });
        await moveUp.waitFor();
        assert.equal(await tab.getByRole('button', { name: 'Move page down', exact: true }).count(), 0);
        await moveUp.click();
        const [restored] = await Promise.all([
            tab.waitForResponse(response => response.url() === base + transactions && response.request().method() === 'POST'),
            submitReview(tab, tab.getByRole('button', { name: 'Review & apply', exact: true })),
        ]);
        assert.equal((await restored.json()).outcome, 'activated');
        assert.equal(await fs.readFile(root, 'utf8'), before);
        console.log('Dashboard page order applied and preserved selection and unrelated YAML bytes.');
    } finally {
        await context.close();
    }
}

async function microWidgetLifecycle(browser, directory) {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, ignoreHTTPSErrors: true });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        const configuration = page.getByRole('combobox', { name: 'Configuration', exact: true });
        const layout = page.locator('[data-layout-management]');
        const review = page.getByRole('button', { name: 'Review & apply', exact: true });
        const library = page.getByRole('dialog', { name: 'Micro-widget library' });
        const apply = async () => {
            const [result] = await Promise.all([
                page.waitForResponse(response => response.url() === base + transactions && response.request().method() === 'POST'),
                submitReview(page, review),
            ]);
            assert.equal((await result.json()).outcome, 'activated');
        };
        const chooseClock = async (row, title) => {
            await (await treeAdd(page, row, 'Add micro-widget')).tap();
            assert.equal(await library.getByRole('button', { name: 'Analog clock', exact: true }).count(), 0);
            await library.getByRole('button', { name: 'Clock', exact: true }).tap();
            if (title) await stageNamedClock(library, title);
            else await library.getByRole('button', { name: 'Stage creation', exact: true }).tap();
        };
        const root = path.join(directory, 'config/glance.yml');
        const original = await fs.readFile(root, 'utf8');
        await selectEditorContext(page, configuration, 'global');
        await selectItem(page, 'Footer left');
        if (process.env.GLANCE_EDITOR_SCREENSHOTS) {
            await (await treeAdd(page, 'Footer left', 'Add micro-widget')).waitFor();
            await screenshot(page, 'mobile-empty-footer.png');
        }
        await chooseClock('Footer left');
        await apply();
        const footer = original.replace('left: [] # keep the region comment',
            'left:  # keep the region comment\n    - type: clock\n      position: 1');
        assert.equal(await fs.readFile(root, 'utf8'), footer);
        await selectItem(page, 'Clock, clock', ['Footer left']);
        await page.getByRole("button", { name: "Layout", exact: true }).click();
        const more = layout.getByRole('button', { name: 'More actions for Clock', exact: true });
        const popup = page.locator('[data-inspector-item-actions]');
        await more.tap();
        assert.deepEqual(await popup.getByRole('button').evaluateAll(buttons => buttons.map(item => item.getAttribute('aria-label'))),
            ['Extract to new include', 'Attach existing include', 'Remove widget']);
        await page.keyboard.press('Escape');
        assert.equal(await more.evaluate(element => document.activeElement === element), true);
        await more.tap();
        await popup.getByRole('button', { name: 'Remove widget', exact: true }).tap();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), footer.replace('    - type: clock\n      position: 1\n', '    []\n'));
        await selectItem(page, 'Footer left');
        const beforeDiscard = await fs.readFile(root, 'utf8');
        await chooseClock('Footer left', 'Discarded fixture clock');
        await page.getByRole('button', { name: 'Discard', exact: true }).tap();
        await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
        const before = await fs.readFile(root, 'utf8');
        assert.equal(before, beforeDiscard);
        await selectEditorContext(page, configuration, { label: 'Default' });
        await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
        await selectItem(page, 'Status bar, status-bar', ['Second fixture', 'Head widgets']);
        if (process.env.GLANCE_EDITOR_SCREENSHOTS) {
            await (await treeAdd(page, 'Status bar, status-bar', 'Add micro-widget')).waitFor();
            await screenshot(page, 'mobile-status-bar.png');
        }
        await (await treeAdd(page, 'Status bar, status-bar', 'Add micro-widget')).tap();
        await library.getByRole('button', { name: 'Link', exact: true }).tap();
        await library.getByLabel('title (required)', { exact: true }).fill('Fixture link');
        await library.getByLabel('url (required)', { exact: true }).fill('https://example.org/guide');
        await library.getByText('Optional settings', { exact: true }).tap();
        await library.getByLabel('icon', { exact: true }).fill('auto-invert di:glance.png');
        const sameTab = library.getByRole('combobox', { name: 'same tab', exact: true });
        assert.equal(await sameTab.inputValue(), '');
        await sameTab.selectOption('true');
        await sameTab.selectOption('');
        await sameTab.selectOption('false');
        await library.getByRole('button', { name: 'Stage creation', exact: true }).tap();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), before.replace(
            'type: status-bar\n        widgets:\n          - type: clock',
            'type: status-bar\n        widgets:\n          - type: clock\n          - type: link\n            icon: "auto-invert di:glance.png"\n            same-tab: false\n            title: "Fixture link"\n            url: "https://example.org/guide"',
        ));
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        console.log('Mobile footer and status bar controls applied source-preserving micro-widget changes.');
    } finally {
        await context.close();
    }
}

async function configurationStructure(browser, directory) {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: true });
    try {
        await signIn(context, 'fixture-layout-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        const pages = page.getByRole('combobox', { name: 'Page', exact: true });
        const review = page.getByRole('button', { name: 'Review & apply', exact: true });
        const layout = page.locator('[data-layout-management]');
        const root = path.join(directory, 'config/glance.yml');
        const initial = await fs.readFile(root, 'utf8');
        const apply = async () => {
            const [result] = await Promise.all([
                page.waitForResponse(response => response.url() === base + transactions && response.request().method() === 'POST'),
                submitReview(page, review),
            ]);
            assert.equal((await result.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        const createNamed = async (kind, button, title) => {
            await (await openManagement(page, kind)).getByRole('button', { name: button, exact: true }).click();
            const dialog = page.getByRole('dialog', { name: button });
            await dialog.getByLabel('name (required)', { exact: true }).fill(title);
            if (button === 'Add dashboard') {
                await dialog.getByRole('combobox', { name: 'Initial page (required)', exact: true }).selectOption('existing');
                await dialog.getByRole('combobox', { name: 'Existing page (required)', exact: true }).selectOption({ label: 'Second fixture' });
            }
            await dialog.getByRole('button', { name: button.startsWith('Rename ') ? 'Stage rename' : 'Stage creation', exact: true }).click();
            await apply();
        };
        await selectEditorContext(page, pages, { label: 'Second fixture' });
        await selectItem(page, 'Project bookmarks, bookmarks', ['Second fixture', 'Column 1 · full']);
        await screenshot(page, 'editor-widget.png');
        const column = await treeAdd(page, 'Column 1 · full', 'Add widget');
        await column.click();
        const widgets = page.getByRole('dialog', { name: 'Widget library' });
        await widgets.getByRole('searchbox').fill('clock');
        await widgets.getByRole('button', { name: 'Clock', exact: true }).click();
        await widgets.getByRole('button', { name: 'Back to types', exact: true }).click();
        await widgets.getByText('Search widgets', { exact: true }).waitFor();
        await widgets.getByRole('searchbox', { name: 'Search widgets', exact: true }).waitFor();
        await widgets.getByRole('button', { name: 'Clock', exact: true }).click();
        await widgets.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await page.locator('[data-inspector-edit-status]').getByText(
            'Add widget staged. Apply or discard it to make other edits.').waitFor();
        await page.getByRole('button', { name: 'Discard', exact: true }).click();
        await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
        assert.equal(await fs.readFile(root, 'utf8'), initial);
        await (await selectCollection(page, 'Links',
            ['Second fixture', 'Column 1 · full', 'Project bookmarks, bookmarks',
                'Groups', 'Documentation'])).getByRole('button', { name: 'Add link', exact: true }).click();
        const creation = page.getByRole('dialog', { name: 'Add link' });
        const stage = creation.getByRole('button', { name: 'Stage creation' });
        await stage.click();
        await creation.getByLabel('url (required)', { exact: true }).fill('https://example.org/guide');
        await creation.getByText('Optional settings', { exact: true }).click();
        await creation.getByLabel('title', { exact: true }).fill('Example: Guide');
        if (process.env.GLANCE_EDITOR_SCREENSHOTS) {
            await screenshot(page, 'desktop-structured-creation.png');
        }
        await stage.click();
        await review.click();
        const linkReview = page.getByRole('dialog', { name: 'Review changes' });
        await linkReview.getByText('Example: Guide', { exact: true }).waitFor();
        await linkReview.getByRole('button', { name: 'Continue editing', exact: true }).click();
        await apply();
        const created = initial.replace('links: [] # keep while editing',
            'links:  # keep while editing\n                  - title: "Example: Guide"\n                    url: "https://example.org/guide"');
        assert.equal(await fs.readFile(root, 'utf8'), created);

        await selectItem(page, 'Second fixture');
        await openManagement(page, 'page');
        await screenshot(page, 'page-management.png');
        await page.keyboard.press('Escape');
        await selectItem(page, 'Default');
        await (await dashboardPages(page)).getByRole('button', { name: 'Add page', exact: true }).click();
        const addPage = page.getByRole('dialog', { name: 'Add page' });
        await addPage.getByLabel('name (required)', { exact: true }).fill('Ops notes');
        await addPage.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await apply();
        await selectEditorContext(page, pages, { label: 'Editor fixture' });
        await selectItem(page, "Fixture clock, clock",
            ["Editor fixture", "Column 1 · full", "Daily clocks, stack"]);
        assert.equal(await page.locator("[data-layout-management]")
            .getByRole("button", {
                name: "Duplicate widget to", exact: true,
            }).count(), 0);
        await selectEditorContext(page, pages, { label: 'Ops notes' });
        await selectItem(page, 'Ops notes');
        await createNamed('page', 'Rename page', 'Operations notes');
        assert.equal(await pages.locator('option:checked').textContent(), 'Operations notes');
        assert.match(await fs.readFile(root, 'utf8'), /slug: "ops-notes"/);
        await (await openManagement(page, 'page')).getByRole('button', { name: 'Change page route', exact: true }).click();
        const routeForm = page.getByRole('dialog', { name: 'Change page route', exact: true });
        const routeInput = routeForm.getByLabel('slug (required)', { exact: true });
        await routeInput.fill('invalid/route');
        assert.equal(await routeInput.evaluate(input => input.validity.patternMismatch), true);
        await routeInput.fill('operations-notes');
        await routeForm.getByRole('button', { name: 'Stage route change', exact: true }).click();
        await apply();
        const migrated = await fs.readFile(root, 'utf8');
        assert.match(migrated, /slug: "operations-notes"/);
        assert.match(migrated, /- "operations-notes"/);
        assert.equal((await context.request.get(base + '/operations-notes')).status(), 200);
        assert.equal((await context.request.get(base + '/ops-notes')).status(), 404);
        const addColumn = page.locator('[data-inspector-layout-tools]')
            .getByRole('combobox', { name: 'Add column', exact: true });
        await addColumn.waitFor();
        await addColumn.selectOption('small');
        await apply();
        const columns = page.locator('[data-inspector-layout] .inspector-columns > [data-width]');
        await page.locator('[data-inspector-mode]').getByText('Editable', { exact: true }).waitFor();
        assert.deepEqual(await columns.evaluateAll(items => items.map(item => item.dataset.width)), ['full', 'small']);
        const widths = await columns.evaluateAll(items => items.map(item => item.getBoundingClientRect().width));
        assert.ok(Math.abs(widths[0] - widths[1]) <= 1 && widths[1] > 0);
        assert.ok(await columns.last().getByText('Empty region', { exact: true }).isVisible());
        const emptyAdd = columns.last().getByRole('button', { name: 'Add widget', exact: true });
        await emptyAdd.click();
        const emptyLibrary = page.getByRole('dialog', { name: 'Widget library', exact: true });
        await emptyLibrary.getByRole('button', { name: 'Cancel', exact: true }).click();
        await selectItem(page, 'Column 2 · small', ['Operations notes']);
        await layout.getByRole('button', { name: 'Move column left', exact: true }).click();
        await apply();
        assert.deepEqual(await columns.evaluateAll(items => items.map(item => item.dataset.width)), ['small', 'full']);
        await selectItem(page, 'Column 1 · small', ['Operations notes']);
        await layout.getByRole('button', { name: 'Remove column', exact: true }).click();
        await apply();
        await selectEditorContext(page, pages, { label: 'Operations notes' });
        await (await openManagement(page, 'page')).getByRole('button', { name: 'Delete page definition', exact: true }).click();
        await apply();
        const dashboards = page.getByRole('combobox', { name: 'Configuration', exact: true });
        await selectEditorContext(page, pages, { label: 'Second fixture' });
        await selectItem(page, 'Second fixture');
        await createNamed('dashboard', 'Add dashboard', 'Operations');
        await selectEditorContext(page, dashboards, { label: 'Operations' });
        await openManagement(page, 'dashboard');
        await screenshot(page, 'dashboard-management.png');
        assert.equal(await (await openManagement(page, 'dashboard')).getByRole('button', { name: 'Duplicate dashboard', exact: true }).count(), 0);
        await createNamed('dashboard', 'Add dashboard', 'Temporary copy');
        await selectEditorContext(page, dashboards, { label: 'Temporary copy' });
        await createNamed('dashboard', 'Rename dashboard', 'Operations copy');
        assert.equal(await dashboards.locator('option:checked').textContent(), 'Operations copy');
        await (await openManagement(page, 'dashboard')).getByRole('button', { name: 'Move dashboard up', exact: true }).click();
        await apply();
        assert.equal(await dashboards.locator('option:checked').textContent(), 'Operations copy');
        await (await openManagement(page, 'dashboard')).getByRole('button', { name: 'Remove dashboard', exact: true }).click();
        await apply();
        await selectEditorContext(page, dashboards, { label: 'Operations' });
        await selectItem(page, 'Operations');
        await (await dashboardPages(page)).getByRole('combobox', { name: 'Reference existing page', exact: true }).selectOption({ label: 'Editor fixture' });
        await apply();
        await selectEditorContext(page, pages, { label: 'Editor fixture' });
        await (await openManagement(page, 'page')).getByRole('button', { name: 'Remove from dashboard', exact: true }).click();
        await review.click();
        const membershipReview = page.getByRole('dialog', { name: 'Review changes' });
        await membershipReview.getByText('Remove Editor fixture from Operations. The page definition will be kept.', { exact: true }).waitFor();
        await membershipReview.getByRole('button', { name: 'Continue editing', exact: true }).click();
        await apply();
        // Complete the entire dashboard management workflow as the same writer.
        await selectEditorContext(page, dashboards, { label: 'Operations' });
        await (await openManagement(page, 'dashboard')).getByRole('button', { name: 'Remove dashboard', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), created);
        // Exercise a real nested generated form, not just its scalar controls.
        await selectEditorContext(page, dashboards, { label: 'Default' });
        await selectEditorContext(page, pages, { label: 'Second fixture' });
        await selectItem(page, 'Column 1 · full', ['Second fixture']);
        await (await treeAdd(page, 'Column 1 · full', 'Add widget')).click();
        await widgets.getByRole('searchbox').fill('clock');
        await widgets.getByRole('button', { name: 'Clock', exact: true }).click();
        await widgets.getByText('Optional settings', { exact: true }).first().click();
        await widgets.getByLabel('Set timezones', { exact: true }).check();
        await widgets.getByRole('button', { name: 'Add timezones item', exact: true }).click();
        await widgets.getByLabel('timezone (required)', { exact: true }).fill('America/Chicago');
        await widgets.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await apply();
        const nested = await fs.readFile(root, 'utf8');
        const clock = '          - type: clock\n            timezones:\n              - timezone: "America/Chicago"\n';
        assert.ok(nested.includes(clock));
        assert.equal(nested.replace(clock, ''), created);
        // A newly created registry container must be usable without a second
        // transaction to supply its required child widgets, and removable
        // as one fully source-proven ordinary definition.
        await (await treeAdd(page, 'Head widgets', 'Add widget')).click();
        await widgets.getByRole('searchbox').fill('status bar');
        await widgets.getByRole('button', { name: 'Status Bar', exact: true }).click();
        await widgets.getByRole('combobox', { name: 'Widget type (required)', exact: true }).selectOption('link');
        await widgets.getByLabel('title (required)', { exact: true }).fill('Fixture nested link');
        await widgets.getByLabel('url (required)', { exact: true }).fill('https://example.org/guide');
        await widgets.locator('form > details:not(.inspector-creation-storage) > summary').click();
        await widgets.getByLabel('title', { exact: true }).fill('Fixture nested bar');
        await widgets.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await apply();
        const strip = '      - type: status-bar\n        title: "Fixture nested bar"\n        widgets:\n          - type: link\n            title: "Fixture nested link"\n            url: "https://example.org/guide"\n';
        const withStrip = await fs.readFile(root, 'utf8');
        assert.ok(withStrip.includes(strip));
        assert.equal(withStrip.replace(strip, ''), nested);
        await selectItem(page, 'Fixture nested bar, status-bar', ['Second fixture', 'Head widgets']);
        await layout.getByRole('button', { name: 'Remove widget', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), nested);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        console.log('Desktop dashboard and page management, column edits, and Bookmark creation preserved surrounding YAML.');
    } finally {
        await context.close();
    }
}

async function collectionWorkspace(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    for (const mobile of [false, true]) {
        const context = await browser.newContext({ viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 900 },
            hasTouch: mobile, ignoreHTTPSErrors: true });
        try {
            await signIn(context, 'fixture-writer');
            const page = await context.newPage();
            await page.goto(base + workspace);
            await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
            await selectItem(page, 'Project bookmarks, bookmarks', ['Second fixture', 'Column 1 · full']);
            await selectItem(page, 'Example: Guide',
                ['Second fixture', 'Column 1 · full', 'Project bookmarks, bookmarks',
                    'Groups', 'Documentation', 'Links']);
            const item = page.locator('[data-inspector-properties]');
            const summary = page.getByRole('treeitem', { name: 'Example: Guide', exact: true, includeHidden: true });
            assert.equal(await summary.getAttribute('aria-selected'), 'true');
            const sameTab = item.getByLabel('Same tab', { exact: true });
            for (const name of ['Title', 'URL', 'Icon', 'Description', 'Hide arrow', 'Same tab', 'Target']) {
                await item.getByLabel(name, { exact: true }).waitFor();
            }
            assert.equal(await item.getByLabel('Title', { exact: true }).inputValue(), 'Example: Guide');
            assert.deepEqual(await item.locator('dt').allTextContents(),
                ['Title', 'URL', 'Icon', 'Description', 'Hide arrow', 'Same tab', 'Target']);
            const sameTabRow = item.locator('.inspector-property').filter({
                has: page.getByLabel('Same tab', { exact: true }),
            });
            assert.equal(await sameTabRow.getByText('Use default', { exact: true }).isVisible(), true);
            assert.equal(await page.getByText(/Groups \d+ · Links \d+/).count(), 0);
            await screenshot(page, mobile ? 'mobile-bookmark-item.png' : 'desktop-bookmark-item.png');
            const url = item.getByRole('textbox', { name: 'URL', exact: true });
            await item.getByRole('button', { name: 'Use default for URL' }).click();
            const keepOverride = item.getByRole('button', { name: 'Keep override for URL' });
            assert.equal(await keepOverride.evaluate(button => document.activeElement === button), true);
            await url.fill('https://example.org/alternate');
            await url.press('Tab');
            await item.getByRole('button', { name: 'Use default for URL' }).waitFor();
            await page.getByRole('button', { name: 'Discard', exact: true }).click();
            await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
            await sameTab.check();
            assert.equal(await sameTabRow.getByText('Enabled', { exact: true }).isVisible(), true);
            const review = page.getByRole('button', { name: 'Review & apply', exact: true });
            const apply = async () => {
                const [response] = await Promise.all([
                    page.waitForResponse(response => response.url() === base + transactions && response.request().method() === 'POST'),
                    submitReview(page, review),
                ]);
                assert.equal((await response.json()).outcome, 'activated');
                await page.getByText('Changes applied.', { exact: true }).waitFor();
            };
            if (mobile) {
                assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
                const bounds = await review.boundingBox();
                assert.ok(bounds?.y >= 0 && bounds.y + bounds.height <= 844);
                await page.getByRole('button', { name: 'Back to Structure', exact: true }).click();
                assert.equal(await page.getByRole('tree', { name: 'Configuration structure' }).isVisible(), true);
                await page.getByRole('button', { name: 'Discard', exact: true }).click();
                await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
            } else {
                await apply();
                try {
                    await sameTab.waitFor({ timeout: 7000 });
                } catch (error) {
                    console.error("COLLECTION POST-APPLY STATE", await page.evaluate(() => ({
                        url: location.href,
                        selected: [...document.querySelectorAll(
                            "[role=treeitem][aria-selected=true]"
                        )].map(node => ({
                            label: node.getAttribute("aria-label"),
                            text: node.innerText
                        })),
                        settings: document.querySelector(
                            "[data-inspector-properties]"
                        )?.innerText,
                        layout: document.querySelector(
                            "[data-inspector-layout]"
                        )?.innerText,
                        status: document.querySelector(
                            "[data-inspector-edit-status]"
                        )?.innerText
                    })));
                    throw error;
                }
                assert.equal(await sameTab.isChecked(), true);
                assert.equal(await summary.getAttribute('aria-selected'), 'true');
                assert.equal(await fs.readFile(root, 'utf8'), original.replace('- title: "Example: Guide"\n',
                    '- title: "Example: Guide"\n                    same-tab: true\n'));
                await item.getByRole('button', { name: 'Use default for Same tab', exact: true }).click();
                await apply();
                await sameTab.waitFor();
                assert.equal(await sameTab.isChecked(), false);
                assert.equal(await summary.getAttribute('aria-selected'), 'true');
            }
            assert.equal(await fs.readFile(root, 'utf8'), original);
        } finally {
            await context.close();
        }
    }
    console.log('Named bookmark settings stay together on desktop and mobile, with selection and YAML preserved.');
}

async function navigationAndContainerSettings(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
        const parents = ['Second fixture', 'Column 1 · full'];
        const review = page.getByRole('button', { name: 'Review & apply', exact: true });
        const apply = async () => {
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, review),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };

        await selectItem(page, 'Fixture search shortcuts, search', parents);
        await page.setViewportSize({ width: 1440, height: 650 });
        const more = page.getByText(/^Show all settings \(/);
        await more.click();
        const filter = page.getByRole('searchbox', { name: 'Find an optional setting' });
        await filter.fill('no matching setting');
        await page.getByText('No optional settings match.', { exact: true }).waitFor();
        await filter.clear();
        await page.getByText('No optional settings match.', { exact: true }).waitFor({ state: 'hidden' });
        const engine = page.getByRole('textbox', { name: 'Search engine', exact: true });
        await engine.fill('https://example.org/search?q={QUERY}');
        await engine.press('Tab');
        await review.waitFor({ state: 'visible' });
        await page.evaluate(async () => {
            const settings = document.querySelector('#inspector-properties-panel .inspector-panel-body');
            settings.scrollTo({ top: settings.scrollHeight, behavior: 'instant' });
            await new Promise(resolve => requestAnimationFrame(resolve));
        });
        const positions = await page.evaluate(() => {
            const bar = document.querySelector('[data-inspector-edit-bar]').getBoundingClientRect();
            const tree = document.querySelector('#inspector-structure-panel').getBoundingClientRect();
            const settings = document.querySelector('#inspector-properties-panel .inspector-panel-body');
            return { scrollY, settingsScroll: settings.scrollTop, barTop: bar.top, barBottom: bar.bottom,
                treeTop: tree.top, treeBottom: tree.bottom, height: innerHeight };
        });
        assert.ok(positions.scrollY === 0 && positions.settingsScroll > 0 && positions.treeTop >= 0 &&
            positions.treeBottom <= positions.barTop + 1 && positions.barBottom <= positions.height + 1, JSON.stringify(positions));
        await more.click();
        await page.setViewportSize({ width: 1440, height: 900 });
        await page.getByText(/^Show all settings \(/).click();
        await apply();
        const searchDashboard = await context.newPage();
        try {
            assert.equal((await searchDashboard.goto(base + '/second-fixture')).status(), 200);
            const search = searchDashboard.locator('.search[data-default-search-url="https://example.org/search?q=!QUERY!"]');
            await search.first().waitFor({ state: 'attached', timeout: 10000 });
            assert.ok(await search.count());
        } finally {
            await searchDashboard.close();
        }
        await page.getByRole('button', { name: 'Use default for Search engine' }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), original);

        await (await selectCollection(page, 'Shortcuts',
            ['Second fixture', 'Column 1 · full', 'Fixture search shortcuts, search']))
            .getByRole('button', { name: 'Add shortcut', exact: true }).click();
        const shortcutForm = page.getByRole('dialog', { name: 'Add shortcut', exact: true });
        await shortcutForm.getByLabel('title (required)', { exact: true }).fill('Operations guide');
        await shortcutForm.getByLabel('url (required)', { exact: true }).fill('/second-fixture');
        await screenshot(page, 'search-shortcut-creation.png');
        await shortcutForm.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await apply();
        const dashboard = await context.newPage();
        try {
            assert.equal((await dashboard.goto(base + '/second-fixture')).status(), 200);
            const target = dashboard.locator('.search-shortcuts input[data-title="Operations guide"]');
            assert.equal(await target.getAttribute('data-url'), '/second-fixture');
        } finally {
            await dashboard.close();
        }
        await selectItem(page, 'Operations guide',
            ['Second fixture', 'Column 1 · full', 'Fixture search shortcuts, search', 'Shortcuts']);
        const url = page.locator('[data-inspector-properties]').getByRole('textbox', { name: 'URL', exact: true });
        assert.equal(await url.inputValue(), '/second-fixture');
        await url.fill('https://example.org/guide');
        await url.press('Tab');
        await apply();
        assert.match(await fs.readFile(root, 'utf8'), /url: "https:\/\/example\.org\/guide"/);
        await (await openManagement(page, 'shortcut')).getByRole('button', { name: 'Remove item', exact: true }).click();
        await apply();
        const afterShortcut = await fs.readFile(root, 'utf8');
        assert.equal(afterShortcut.replace(/            shortcuts:\n +\[\]\n/, ''), original);

        await selectItem(page, 'Fixture container display, docker-containers', parents);
        await (await openManagement(page, 'management')).getByRole('button', { name: 'Containers · Add named entry', exact: true }).click();
        const containerForm = page.getByRole('dialog', { name: 'Containers · Add named entry', exact: true });
        await containerForm.getByLabel('name (required)', { exact: true }).fill('Review_1');
        const stageContainer = containerForm.getByRole('button', { name: 'Stage creation', exact: true });
        assert.equal(await stageContainer.isDisabled(), true);
        await containerForm.getByText('Optional settings', { exact: true }).click();
        await containerForm.getByLabel('name', { exact: true }).fill('Review display');
        await screenshot(page, 'container-display-creation.png');
        await stageContainer.click();
        await apply();
        assert.match(await fs.readFile(root, 'utf8'), /containers:  # keep container overrides here\n +Review_1:\n +name: "Review display"/);
        const name = page.getByRole('textbox', { name: 'Name', exact: true });
        await name.fill('Updated display');
        await name.press('Tab');
        await apply();
        assert.match(await fs.readFile(root, 'utf8'), /name: "Updated display"/);
        await (await openManagement(page, 'management')).getByRole('button', { name: 'Containers · Review_1 · Remove named entry', exact: true }).click();
        await apply();
        const afterContainer = await fs.readFile(root, 'utf8');
        assert.equal(afterContainer, afterShortcut.replace('containers: {} # keep container overrides here', 'containers:  # keep container overrides here\n              {}'));

        await selectItem(page, 'Fixture market links, markets', parents);
        await page.getByText(/^Show all settings \(/).click();
        const chart = page.getByRole('textbox', { name: 'Chart link template', exact: true });
        await chart.fill('https://example.org/chart/{SYMBOL}');
        await chart.press('Tab');
        await apply();
        assert.match(await fs.readFile(root, 'utf8'), /chart-link-template: "https:\/\/example\.org\/chart\/\{SYMBOL\}"/);
        await page.getByRole('button', { name: 'Use default for Chart link template' }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), afterContainer);

        await (await treeAdd(page, 'Column 1 · full', 'Add widget')).click();
        const library = page.getByRole('dialog', { name: 'Widget library' });
        await library.getByRole('searchbox').fill('custom api');
        await library.getByRole('button', { name: 'Custom API', exact: true }).click();
        await library.getByLabel('template (required)', { exact: true }).fill('<p>Named settings fixture</p>');
        await library.locator('form > details:not(.inspector-creation-storage) > summary').click();
        await library.getByLabel('title', { exact: true }).fill('Named settings fixture');
        await library.getByLabel('Set charts', { exact: true }).check();
        await library.getByRole('button', { name: 'Add charts item', exact: true }).click();
        await library.getByLabel('name (required)', { exact: true }).fill('overview');
        await library.getByRole('combobox', { name: 'type (required)', exact: true }).selectOption('line');
        await screenshot(page, 'widget-creation-named-settings.png');
        await library.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await apply();
        assert.match(await fs.readFile(root, 'utf8'), /charts:\n +overview:\n +type: line/);
        await selectItem(page, 'Named settings fixture, custom-api', parents);
        const transactionEvents = [];
        page.on("request", request => {
            if (request.url() === base + transactions && request.method() === "POST")
                transactionEvents.push({ event: "request" });
        });
        page.on("response", response => {
            if (response.url() === base + transactions && response.request().method() === "POST")
                transactionEvents.push({ event: "response", status: response.status() });
        });
        page.on("requestfailed", request => {
            if (request.url() === base + transactions)
                transactionEvents.push({ event: "failed", error: request.failure()?.errorText });
        });
        try {
            await (await openManagement(page, "widget")).getByRole("button", { name: "Remove widget", exact: true }).click();
            await apply();
        } catch (error) {
            console.error("CUSTOM API REMOVAL TRANSACTION", JSON.stringify(transactionEvents));
            console.error("CUSTOM API REMOVAL STATE", await page.evaluate(() => ({
                mode: document.querySelector("[data-inspector-mode]")?.textContent,
                status: document.querySelector("[data-inspector-status]")?.textContent,
                editStatus: document.querySelector("[data-inspector-edit-status]")?.textContent,
                editBar: document.querySelector("[data-inspector-edit-bar]")?.innerText,
                management: document.querySelector("[data-layout-management]")?.innerText,
                dialogs: [...document.querySelectorAll("dialog[open]")].map(node => ({
                    text: node.innerText,
                    buttons: [...node.querySelectorAll("button")].map(button => ({
                        text: button.innerText,
                        disabled: button.disabled
                    }))
                }))
            })));
            console.error("CUSTOM API REMOVAL YAML", {
                widgetPresent: (await fs.readFile(root, "utf8")).includes("Named settings fixture")
            });
            throw error;
        }
        assert.equal(await fs.readFile(root, 'utf8'), afterContainer);
    } finally {
        await context.close();
    }
    console.log('Search shortcuts, Docker display overrides and market link templates applied and preserved surrounding YAML.');
}

async function mountpointDisplaySettings(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
        const pages = page.getByRole('combobox', { name: 'Page', exact: true });
        const second = await pages.getByRole('option', { name: 'Second fixture', exact: true }).getAttribute('value');
        const capability = page.waitForResponse(response =>
            isCapabilityResponse(response) && new URL(response.url()).searchParams.get('scope')?.endsWith(':' + second));
        await selectEditorContext(page, pages, second);
        const reply = await (await capability).text();
        assert.ok(reply.includes('mountpoint-1.name'), 'Missing mountpoint display capability');
        assert.ok(!reply.includes('private/editor-mountpoint'), 'Mountpoint capability disclosed a private path');
        assert.ok(!reply.includes('add-approved-mountpoint'), 'Ordinary writer received an administrator operation');
        await selectItem(page, 'Fixture mountpoint labels, server-stats', ['Second fixture', 'Column 1 · full']);
        await selectItem(page, 'Server 1',
            ['Second fixture', 'Column 1 · full', 'Fixture mountpoint labels, server-stats', 'Servers']);
        const entry = page.locator('[data-inspector-properties]').locator('.inspector-settings-group').filter({
            has: page.getByRole('heading', { name: 'Mountpoints · Mountpoint 1', exact: true }),
        });
        const label = entry.getByRole('textbox', { name: 'Name', exact: true });
        assert.equal(await entry.getByRole('button', { name: 'Use default for Name', exact: true }).count(), 0);
        const review = page.getByRole('button', { name: 'Review & apply', exact: true });
        const setName = async value => {
            await label.fill(value);
            await label.press('Tab');
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, review),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        assert.equal(await label.inputValue(), 'Archive disk');
        await setName('Archive display');
        assert.equal(await fs.readFile(root, 'utf8'), original.replace("'Archive disk'", "'Archive display'"));
        await setName('Archive disk');
        assert.equal(await fs.readFile(root, 'utf8'), original);
    } finally {
        await context.close();
    }
    console.log('Mountpoint display edit activated while retaining its private path and visibility policy.');
}

async function sourceConditionedProperties(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
        const pages = page.getByRole('combobox', { name: 'Page', exact: true });
        const second = await pages.getByRole('option', { name: 'Second fixture', exact: true }).getAttribute('value');
        const capability = page.waitForResponse(response => isCapabilityResponse(response) &&
            new URL(response.url()).searchParams.get('scope')?.endsWith(':' + second));
        await selectEditorContext(page, pages, second);
        assert.ok(!(await (await capability).text()).includes('protected-check'), 'Health-check address exposed in editor capabilities');
        const parents = ['Second fixture', 'Column 1 · full'];
        const review = page.getByRole('button', { name: 'Review & apply', exact: true });
        const apply = async () => {
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, review),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        await selectItem(page, 'Fixture monitor links, monitor', parents);
        await selectItem(page, 'Independent check',
            [...parents, 'Fixture monitor links, monitor', 'Sites']);
        const url = page.locator('[data-inspector-properties]')
            .getByRole('textbox', { name: 'URL', exact: true });
        assert.equal(await url.count(), 1);
        const setLink = async suffix => {
            await url.fill('https://dashboard.example.test/' + suffix);
            await url.press('Tab');
            await apply();
        };
        await setLink('updated');
        assert.equal(await fs.readFile(root, 'utf8'), original.replace('dashboard.example.test/old', 'dashboard.example.test/updated'));
        await setLink('old');

        await selectItem(page, 'Fixture extension fallback, extension', parents);
        const additional = page.locator('.inspector-more-settings').first();
        if (await additional.count() && !await additional.evaluate(el => el.open)) await additional.locator('summary').click();
        const fallback = page.getByRole('combobox', { name: 'Fallback content type', exact: true });
        await fallback.selectOption('presentation-v1');
        await apply();
        const edited = await fs.readFile(root, 'utf8');
        assert.equal(edited.replace(/^ +fallback-content-type: presentation-v1\n/m, ''), original);
        const runtime = await context.newPage();
        await runtime.goto(base + '/second-fixture');
        await runtime.getByText('12,402', { exact: true }).waitFor();
        await runtime.close();
        await page.getByRole('button', { name: 'Use default for Fallback content type', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), original);
    } finally {
        await context.close();
    }
    console.log('Monitor browser navigation and Extension presentation fallback applied without changing request configuration.');
}

async function customAPISubrequestTimeout(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
        await selectItem(page, 'Fixture JSON template, custom-api', ['Second fixture', 'Column 1 · full']);

        const group = page.locator('.inspector-settings-group').filter({
            has: page.getByRole('heading', { name: 'Subrequests · Reports', exact: true }),
        });
        const timeout = group.getByRole('textbox', { name: 'Timeout', exact: true });
        await timeout.waitFor();
        assert.equal(await timeout.inputValue(), '4s');
        assert.equal(await group.getByRole('textbox').count(), 1);
        assert.doesNotMatch(await page.locator('body').textContent(), /synthetic-subrequest-private-value/);
        const review = page.getByRole('button', { name: 'Review & apply', exact: true });
        const apply = async () => {
            const [reply] = await Promise.all([
                page.waitForResponse(response => response.url() === base + transactions && response.request().method() === 'POST'),
                submitReview(page, review),
            ]);
            assert.equal((await reply.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        for (const value of ['7s', '4s']) {
            await timeout.fill(value);
            await timeout.press('Tab');
            await apply();
            assert.equal(await fs.readFile(root, 'utf8'), original.replace("timeout: '4s'", "timeout: '" + value + "'"));
        }

        const single = page.locator('.inspector-settings-group').filter({
            has: page.getByRole('heading', { name: 'Subrequests · Single', exact: true }),
        });
        await single.getByRole('button', { name: 'Use default for Timeout', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), original.replace('timeout: "9s"', '{}'));
        const resetTimeout = single.getByRole('textbox', { name: 'Timeout', exact: true });
        if (!await resetTimeout.isVisible()) await page.getByText(/^Show all settings \(/).click();
        assert.equal(await resetTimeout.inputValue(), '');
        await resetTimeout.fill('9s');
        await resetTimeout.press('Tab');
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), original);
    } finally {
        await context.close();
    }
    console.log('Custom API named subrequest timeout applied and preserved private request settings.');
}

async function providerProfileLifecycle(browser, directory) {
    const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } });
    try {
        await signIn(context, 'fixture-profile-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
        await selectItem(page, 'Column 1 · full', ['Second fixture']);
        const source = path.join(directory, 'config/glance.yml');
        const original = await fs.readFile(source, 'utf8');
        const profile = page.getByRole('combobox', { name: 'Add widget from provider profile', exact: true });
        const galleryProfiles = evidence
            ? [...new Set(JSON.parse(await fs.readFile(path.join(directory, 'provider-cases.json'), 'utf8'))
                .filter(item => item.catalog === 'widget').map(item => item.profile))]
            : [];
        await profile.waitFor();
        assert.deepEqual(await profile.locator('option').evaluateAll(options => options.slice(1).map(option => option.value)),
            ['fixture-file-note', 'fixture-presentation', 'fixture-presentation-extended', ...galleryProfiles].sort());
        await profile.selectOption('fixture-presentation');
        const review = page.getByRole('button', { name: 'Review & apply', exact: true });
        const apply = async capture => {
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, review, capture),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        await apply('provider-profile-review.png');
        const after = await fs.readFile(source, 'utf8');
        assert.match(after, /- type: custom-api\n\s+title: Profile fixture\n\s+url: http:\/\/127\.0\.0\.1:18089\/custom-api-presentation/);
        assert.equal(after.replace(/          - type: custom-api\n            title: Profile fixture\n            url: http:\/\/127\.0\.0\.1:18089\/custom-api-presentation\n            template: Profile content\n            follow-redirects: false\n            editor-provider-policy: isolated-v1\n/, ''), original);
        await selectItem(page, 'Profile fixture, custom-api', ['Second fixture', 'Column 1 · full']);
        await page.getByRole('combobox', { name: 'Replace widget from provider profile', exact: true }).selectOption('fixture-presentation-extended');
        await apply();
        const replaced = await fs.readFile(source, 'utf8');
        assert.match(replaced, /- type: custom-api\n\s+title: Extended profile fixture[\s\S]*?method: POST[\s\S]*?parameters:[\s\S]*?body:[\s\S]*?options:[\s\S]*?subrequests:/);
        assert.match(replaced, /details:\n\s+url: http:\/\/127\.0\.0\.1:18089\/custom-api-presentation\n\s+timeout: 5s\n\s+follow-redirects: false/);
        assert.match(replaced, /template: Extended profile content\n\s+follow-redirects: false/);
        await selectItem(page, 'Extended profile fixture, custom-api', ['Second fixture', 'Column 1 · full']);
        await page.getByRole('button', { name: 'Remove profiled widget', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(source, 'utf8'), original);
        await selectItem(page, 'Fixture legacy orphan, extension', ['Second fixture', 'Column 1 · full']);
        const removeOrphan = page.getByRole('button', { name: 'Remove profiled widget', exact: true });
        // Wait for this snapshot's capabilities before checking that a replacement is absent.
        await removeOrphan.waitFor();
        const replacement = page.getByRole('combobox', { name: 'Replace widget from provider profile', exact: true });
        const extensionProfiles = galleryProfiles.filter(name => name === 'fixture-widget-extension');
        if (extensionProfiles.length) {
            await replacement.waitFor();
            assert.deepEqual(await replacement.locator('option').evaluateAll(options => options.slice(1).map(option => option.value)),
                extensionProfiles);
        } else {
            assert.equal(await replacement.count(), 0);
        }
        await removeOrphan.click();
        await apply();
        assert.equal(await fs.readFile(source, 'utf8'), original.replace(
            /          - type: extension\n            title: Fixture legacy orphan\n            url: http:\/\/127\.0\.0\.1:18089\/visual-test-extension\n/, ''));
    } finally {
        await context.close();
    }
    console.log('Approved provider recipes activated without exposure and an orphaned legacy copy was removed under its separate grant.');
}

async function rootedFileProfileLifecycle(browser, directory) {
    const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } });
    try {
        await signIn(context, 'fixture-profile-writer');
        const page = await context.newPage();
        const capability = page.waitForResponse(isCapabilityResponse);
        await page.goto(base + workspace);
        const capabilityBody = await (await capability).text();
        assert.ok(!capabilityBody.includes('private-approved-note.md') && !capabilityBody.includes(directory));
        await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
        await selectItem(page, 'Column 1 · full', ['Second fixture']);
        const source = path.join(directory, 'config/glance.yml');
        const original = await fs.readFile(source, 'utf8');
        const apply = async () => {
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, page.getByRole('button', { name: 'Review & apply', exact: true })),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        await page.getByRole('combobox', { name: 'Add widget from provider profile', exact: true }).selectOption('fixture-file-note');
        await apply();
        const inserted = '          - type: markdown\n            title: Approved file fixture\n            file-profile: fixture-note\n            editor-provider-policy: isolated-v1\n';
        const withNote = await fs.readFile(source, 'utf8');
        assert.ok(withNote.includes(inserted));
        assert.equal(withNote.replace(inserted, ''), original);

        const dashboard = await context.newPage();
        assert.equal((await dashboard.goto(base + '/second-fixture')).status(), 200);
        const rendered = dashboard.getByText('This message came from an operator-approved Markdown file.', { exact: true });
        await rendered.waitFor({ state: 'visible', timeout: 10000 });
        await selectItem(page, 'Approved file fixture, markdown', ['Second fixture', 'Column 1 · full']);
        await page.getByRole('button', { name: 'Remove profiled widget', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(source, 'utf8'), original);
        assert.equal((await dashboard.reload()).status(), 200);
        await dashboard.locator('#page[data-enhancements-ready="true"]').waitFor();
        assert.equal(await rendered.count(), 0);
    } finally {
        await context.close();
    }
    console.log('Rooted Markdown profile applied, rendered from the approved file, stored only its label, and was removed.');
}

async function stylesheetProfileLifecycle(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const ordinary = await browser.newContext({ ignoreHTTPSErrors: true });
    const writer = await browser.newContext({ ignoreHTTPSErrors: true });
    const label = 'Custom css file';
    const stylesheetPath = '/assets/theme-page.css';
    const openPageTheme = async (context, username) => {
        await signIn(context, username);
        const page = await context.newPage();
        await page.goto(base + workspace);
        await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
        await selectItem(page, 'Page theme', ['Second fixture']);
        return page;
    };
    const stylesheet = page => page.getByRole('combobox', { name: label, exact: true });
    try {
        const ordinaryPage = await openPageTheme(ordinary, 'fixture-writer');
        assert.equal(await stylesheet(ordinaryPage).count(), 0);
        assert.equal(await ordinaryPage.getByText('Choose an operator-approved stylesheet.', { exact: true }).count(), 0);

        const page = await openPageTheme(writer, 'fixture-profile-writer');
        const control = stylesheet(page);
        const apply = async () => {
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, page.getByRole('button', { name: 'Review & apply', exact: true })),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        await control.waitFor();
        assert.deepEqual(await control.getByRole('option').evaluateAll(options => options.map(option => option.value).filter(Boolean)), ['page-style']);
        assert.doesNotMatch(await control.innerText(), /theme-page\.css/);
        await control.selectOption('page-style');
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), original.replace('      density: compact\n',
            '      density: compact\n      custom-css-file: "' + stylesheetPath + '"\n'));

        const dashboard = await writer.newPage();
        const css = dashboard.waitForResponse(response => new URL(response.url()).pathname === stylesheetPath);
        assert.equal((await dashboard.goto(base + '/second-fixture')).status(), 200);
        assert.equal((await css).status(), 200);
        const link = dashboard.locator('link#page-custom-css');
        assert.equal(new URL(await link.getAttribute('href'), base).pathname, stylesheetPath);
        assert.ok(await link.evaluate(node => Array.from(node.sheet.cssRules).some(rule => rule.selectorText === '.theme-css-page')));

        await page.getByRole('button', { name: 'Use inherited value for ' + label, exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), original);
        assert.equal((await dashboard.reload()).status(), 200);
        assert.equal(await link.count(), 0);
    } finally {
        await Promise.all([ordinary.close(), writer.close()]);
    }
    console.log('Approved stylesheet selected and loaded on the dashboard, then reset without changing unrelated YAML.');
}

async function accessRouteMigration(browser, directory) {
    const ordinary = await browser.newContext({ ignoreHTTPSErrors: true });
    const writer = await browser.newContext({ ignoreHTTPSErrors: true });
    const guest = await browser.newContext({ ignoreHTTPSErrors: true });
    const oldSlug = 'second-fixture';
    const newSlug = 'second-fixture-migrated';
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const openPageMenu = async (context, username) => {
        await signIn(context, username);
        const page = await context.newPage();
        await page.goto(base + workspace);
        await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
        await selectItem(page, 'Second fixture');
        return { page, menu: await openManagement(page, 'page') };
    };
    const routeButton = menu => menu.getByRole('button', { name: 'Change page route', exact: true });
    const getStatus = async (context, route) => (await context.request.get(base + route)).status();
    try {
        const readOnlyRoute = await openPageMenu(ordinary, 'fixture-writer');
        assert.equal(await routeButton(readOnlyRoute.menu).count(), 0);
        const guestPage = await guest.newPage();
        await guestPage.goto(base);
        await guestPage.getByRole('button', { name: 'CONTINUE AS GUEST' }).click();
        await guestPage.waitForURL(url => !url.pathname.endsWith('/login'));
        assert.equal(await getStatus(guest, '/' + oldSlug), 200);
        assert.equal(await getStatus(guest, '/editor-fixture'), 404);

        const { page, menu } = await openPageMenu(writer, 'fixture-layout-writer');
        await routeButton(menu).click();
        const routeForm = page.getByRole('dialog', { name: 'Change page route', exact: true });
        await routeForm.getByLabel('slug (required)', { exact: true }).fill(newSlug);
        await routeForm.getByRole('button', { name: 'Stage route change', exact: true }).click();
        await page.getByRole('button', { name: 'Review & apply', exact: true }).click();
        const review = page.getByRole('dialog', { name: 'Review changes' });
        await review.getByText(/Update existing access and guest rules/).waitFor();
        const apply = review.getByRole('button', { name: 'Apply changes', exact: true });
        assert.equal(await apply.isDisabled(), true);
        await review.getByRole('checkbox').check();
        const [reply] = await Promise.all([
            page.waitForResponse(response => response.url() === base + transactions && response.request().method() === 'POST'),
            apply.click(),
        ]);
        assert.equal((await reply.json()).outcome, 'activated');
        const expected = original
            .replace('  - name: Second fixture\n', '  - name: Second fixture\n    slug: "' + newSlug + '"\n')
            .replaceAll('[' + oldSlug + ']', '["' + newSlug + '"]')
            .replace('    - ' + oldSlug + '\n', '    - "' + newSlug + '"\n');
        assert.equal(await fs.readFile(root, 'utf8'), expected);
        assert.equal(await getStatus(writer, '/workbench/' + newSlug), 200);
        assert.equal(await getStatus(guest, '/' + newSlug), 200);
        assert.equal(await getStatus(guest, '/' + oldSlug), 404);
        assert.equal(await getStatus(guest, '/workbench/' + newSlug), 404);
        assert.equal(await getStatus(guest, '/editor-fixture'), 404);
    } finally {
        await Promise.all([ordinary.close(), writer.close(), guest.close()]);
    }
    console.log('Dedicated route migration preserved guest access and verified dashboard references after confirmation.');
}

async function mountpointProfileSettings(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await signIn(context, 'fixture-profile-writer');
        const page = await context.newPage();
        await page.goto(base + workspace);
        const pages = page.getByRole('combobox', { name: 'Page', exact: true });
        await selectEditorContext(page, pages, { label: 'Second fixture' });
        await selectItem(page, 'Fixture mountpoint labels, server-stats', ['Second fixture', 'Column 1 · full']);
        const open = async () => {
            await selectItem(page, 'Server 1',
                ['Second fixture', 'Column 1 · full', 'Fixture mountpoint labels, server-stats', 'Servers']);
            return openManagement(page, 'server');
        };
        const apply = async () => {
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, page.getByRole('button', { name: 'Review & apply', exact: true })),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        let details = await open();
        const add = details.getByRole('combobox', { name: /Add approved mountpoint/ });
        const aliases = await add.getByRole('option').evaluateAll(options => options.map(option => option.value).filter(Boolean));
        assert.deepEqual(aliases, ['archive', 'backup']);
        await add.selectOption('archive');
        await apply();
        const mounted = await fs.readFile(root, 'utf8');
        assert.match(mounted, /\/tmp:\n +name: "archive"\n +hide: false/);
        details = await open();
        await details.getByRole('button', { name: /Hide approved mountpoint/ }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), mounted.replace(/(name: "archive"\n +hide: )false/, '$1true'));
        details = await open();
        await details.getByRole('button', { name: /Show approved mountpoint/ }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), mounted);
        details = await open();
        await details.getByRole('combobox', { name: /Change approved mountpoint/ }).selectOption('backup');
        await apply();
        assert.match(await fs.readFile(root, 'utf8'), /"\/var\/tmp":\n +name: "archive"\n +hide: false/);
        details = await open();
        await details.getByRole('button', { name: /Remove approved mountpoint/ }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), original);
    } finally {
        await context.close();
    }
    console.log('Approved local mountpoint add, hide, show, replacement and removal preserved unrelated YAML.');
}

async function includeAndTemplateLifecycle(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    for (const mobile of [false, true]) {
        const context = await browser.newContext({
            viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 900 },
            hasTouch: mobile, ignoreHTTPSErrors: true,
        });
        try {
            await signIn(context, 'fixture-writer');
            const page = await context.newPage();
            await page.goto(base + workspace);
            await selectEditorContext(page, page.getByRole('combobox', { name: 'Page', exact: true }), { label: 'Second fixture' });
            await selectItem(page, 'Fixture template, html', ['Second fixture', 'Column 1 · full']);
            const working = await fs.readFile(root, 'utf8');
            const filename = mobile ? 'fixture-mobile-content.yml' : 'fixture-desktop-content.yml';
            const file = path.join(path.dirname(root), filename);
            const review = page.getByRole('button', { name: 'Review & apply', exact: true });
            const stageFile = async (label, filename) => {
                const trigger = (await openManagement(page, 'widget')).getByRole('button', { name: label, exact: true });
                await trigger.click();
                const dialog = page.getByRole('dialog', { name: label, exact: true });
                const input = dialog.getByRole('textbox', { name: 'Include filename' });
                await input.fill(filename);
                await dialog.getByRole('button', { name: 'Stage file change' }).click();
                await dialog.waitFor({ state: 'hidden' });
            };
            const apply = async (reviewText, capture, outcome = 'activated', delayCapabilities = false) => {
                await review.click();
                const dialog = page.getByRole('dialog', { name: 'Review changes' });
                await dialog.getByText(reviewText, { exact: false }).waitFor();
                if (capture) await screenshot(page, capture);
                const tick = dialog.getByRole('checkbox');
                if (await tick.isVisible()) await tick.check();
                const response = page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST');
                const capabilityURL = url => url.pathname === '/api/config-inspector/editor';
                let release, intercepted;
                const resume = new Promise(resolve => { release = resolve; });
                const held = new Promise(resolve => { intercepted = resolve; });
                const delayRefresh = async route => {
                    intercepted();
                    await resume;
                    await route.continue();
                };
                if (delayCapabilities) await page.route(capabilityURL, delayRefresh, { times: 1 });
                try {
                    await dialog.getByRole('button', { name: 'Apply changes', exact: true }).click();
                    assert.equal((await (await response).json()).outcome, outcome);
                    if (outcome !== 'activated') return;
                    if (delayCapabilities) {
                        await Promise.race([held, delay(10000, undefined, { ref: false }).then(() => assert.fail('No capability refresh followed Apply.'))]);
                    }
                    await page.getByText('Changes applied.', { exact: true }).waitFor();
                    if (delayCapabilities) {
                        assert.equal(await page.locator('[data-inspector-mode]').textContent(), 'Refreshing');
                        assert.equal(await page.locator('[data-layout-management]').getByRole('button', { name: 'Inline and keep include file', exact: true, includeHidden: true }).count(), 0);
                    }
                } finally {
                    release();
                }
            };
            await page.getByRole('heading', { name: 'Template content', exact: true }).waitFor();
            await page.getByRole('heading', { name: 'Source', exact: true }).waitFor();
            if (mobile) {
                await stageFile('Source · Extract to new include', filename);
            } else {
                await page.getByRole('textbox', { name: 'Write template', exact: true }).fill('<p>Authored directly into a new include</p>');
                await page.getByText('Save replacement in a new include', { exact: true }).click();
                await page.getByRole('textbox', { name: 'New include filename (optional)', exact: true }).fill(filename);
            }
            await apply('Create ' + filename, mobile ? 'mobile-include-review.png' : 'desktop-include-review.png');
            const parent = await fs.readFile(root, 'utf8');
            const previous = mobile ? '<p>Desktop fixture content</p>' : '<p>Original fixture content</p>';
            const previousLine = '              ' + previous + '\n';
            assert.ok(working.includes(previousLine));
            assert.equal(parent, working.replace(previousLine, '              $include: ' + filename + '\n'));
            assert.equal((await fs.stat(file)).mode & 0o777, 0o600);
            if (!mobile) assert.equal(await fs.readFile(file, 'utf8'), '<p>Authored directly into a new include</p>\n');
            await selectItem(page, 'Fixture template, html', ['Second fixture', 'Column 1 · full']);
            const edit = page.getByRole('textbox', { name: 'Write template', exact: true });
            assert.equal(await edit.inputValue(), '');
            const content = mobile ? '<p>Mobile fixture content</p>' : '<p>Desktop fixture content</p>';
            await edit.fill(content);
            await apply('Replace template content');
            assert.equal(await fs.readFile(root, 'utf8'), parent);
            assert.ok((await fs.readFile(file, 'utf8')).includes(content));
            const fragment = await fs.readFile(file, 'utf8');
            await (await openManagement(page, 'widget')).getByRole('button', { name: 'Source · Inline and keep include file', exact: true }).click();
            await apply('Its file is kept');
            const inlineImage = working.replace(previousLine, '              ' + content + '\n');
            assert.equal(await fs.readFile(root, 'utf8'), inlineImage);
            assert.equal(await fs.readFile(file, 'utf8'), fragment);
            await selectItem(page, 'Fixture template, html', ['Second fixture', 'Column 1 · full']);
            const attach = 'Source · Attach existing include';
            await (await openManagement(page, 'widget')).getByRole('button', { name: attach, exact: true }).click();
            const attachDialog = page.getByRole('dialog', { name: attach });
            await attachDialog.getByRole('textbox').evaluate(input => {
                if (document.activeElement !== input) throw new Error('Include filename did not receive focus');
            });
            await page.keyboard.press('Escape');
            await attachDialog.waitFor({ state: 'hidden' });
            assert.equal(await page.getByRole('button', { name: attach, exact: true }).evaluate(button => document.activeElement === button), true);
            await stageFile(attach, 'missing-include.yml');
            await apply('Reference missing-include.yml', undefined, 'rejected');
            await page.getByText(/Include rejected.*draft is still staged/).waitFor();
            if (!mobile) await screenshot(page, "include-rejected.png");
            assert.equal(await fs.readFile(root, 'utf8'), inlineImage);
            await stageFile(attach, filename);
            await apply('Reference ' + filename);
            assert.equal(await fs.readFile(root, 'utf8'), parent);
            assert.equal(await fs.readFile(file, 'utf8'), fragment);
            await selectItem(page, 'Fixture template, html', ['Second fixture', 'Column 1 · full']);
            await (await openManagement(page, 'widget')).getByRole('button', { name: 'Source · Inline and keep include file', exact: true }).click();
            await apply('Its file is kept');
            assert.equal(await fs.readFile(root, 'utf8'), inlineImage);
            assert.equal(await fs.readFile(file, 'utf8'), fragment);
            const widgetFile = mobile ? 'mobile-clock.yml' : 'desktop-clock.yml';
            const widgetPath = path.join(path.dirname(root), widgetFile);
            await (await treeAdd(page, 'Column 1 · full', 'Add widget')).click();
            const library = page.getByRole('dialog', { name: 'Widget library' });
            await library.getByRole('searchbox').fill('clock');
            await library.getByRole('button', { name: 'Clock', exact: true }).click();
            await library.getByText('Optional settings', { exact: true }).click();
            await library.getByLabel('title', { exact: true }).fill('New include clock');
            await library.getByText('Save in a separate YAML file', { exact: true }).click();
            const includeInput = library.getByLabel('New include filename (optional)', { exact: true });
            const stageCreation = library.getByRole('button', { name: 'Stage creation', exact: true });
            await includeInput.fill('wrong.txt');
            assert.equal(await includeInput.evaluate(input => input.validity.patternMismatch), true);
            await stageCreation.click();
            assert.equal(await library.isVisible(), true);
            assert.equal(await page.locator("[data-inspector-apply]").isEnabled(), false);
            assert.equal(await fs.readFile(root, 'utf8'), inlineImage);
            await includeInput.fill(widgetFile);
            assert.equal(await includeInput.evaluate(input => input.checkValidity()), true);
            await stageCreation.click();
            await apply('Create ' + widgetFile, undefined, 'activated', mobile);
            const reference = '          $include: ' + widgetFile + '\n';
            assert.equal((await fs.readFile(root, 'utf8')).replace(reference, ''), inlineImage);
            const widgetFragment = '- type: clock\n  title: "New include clock"\n';
            assert.equal(await fs.readFile(widgetPath, 'utf8'), widgetFragment);
            await selectItem(page, 'New include clock, clock', ['Second fixture', 'Column 1 · full']);
            await page.locator('[data-inspector-mode][data-display="editable"]').waitFor();
            await page.locator('[data-inspector-refresh]:enabled').waitFor();
            const inlineWidget = (await openManagement(page, 'widget')).getByRole('button', { name: 'Inline and keep include file', exact: true });
            await inlineWidget.click();
            if (mobile) console.log('Delayed post-Apply capabilities restored the mobile Include controls.');
            await apply('Its file is kept');
            await selectItem(page, 'New include clock, clock', ['Second fixture', 'Column 1 · full']);
            await (await openManagement(page, 'widget')).getByRole('button', { name: 'Remove widget', exact: true }).click();
            await apply('Remove this widget and any widgets it contains.');
            assert.equal(await fs.readFile(root, 'utf8'), inlineImage);
            assert.equal(await fs.readFile(widgetPath, 'utf8'), widgetFragment);
            if (!mobile) {
                await selectItem(page, 'Fixture JSON template, custom-api', ['Second fixture', 'Column 1 · full']);
                await page.getByRole('heading', { name: 'Expanded template content' }).waitFor();
                const compact = page.getByRole('textbox', { name: 'Write template', exact: true });
                assert.equal(await compact.inputValue(), '');
                const invalid = '<p>{{ .EditorValue "ungranted" }}</p>';
                await compact.fill(invalid);
                await apply('Replace template content', undefined, 'rejected');
                await page.getByText(/Template rejected.*draft is still staged/).waitFor();
                assert.equal(await compact.inputValue(), invalid);
                assert.equal(await fs.readFile(root, 'utf8'), inlineImage);
                const valid = '<p>{{ .EditorValue "public.name" }}</p>';
                await compact.fill(valid);
                await apply('Replace template content');
                assert.equal(await fs.readFile(root, 'utf8'), inlineImage.replace('<p>Fixture private template</p>', valid));
            }
            assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        } finally {
            await context.close();
        }
    }
    console.log('Include filename validation rejected wrong.txt before Apply and accepted .yml on desktop and mobile.');
    console.log('Desktop and mobile include creation, attachment, template authoring and inlining preserved exact source bytes.');
}

async function globalSettingsAndFiles(browser, directory) {
    const config = path.join(directory, 'config');
    const root = path.join(config, 'glance.yml');
    const withIncludes = await fs.readFile(root, 'utf8');
    const order = '  $include: ./pages/news.yml\n  # $include: ./pages/disabled.yml\n  $include: ./pages/status.yml\n';
    const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1280, height: 900 } });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        await page.goto(base + workspace + '?dashboard=global');
        await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
        await selectItem(page, 'rss defaults', ['Widget defaults']);
        const limit = page.getByRole('spinbutton', { name: 'Limit', exact: true });
        await limit.fill('11');
        await limit.press('Tab');
        const review = page.getByRole('button', { name: 'Review & apply' });
        const apply = async captureName => {
            const [response] = await Promise.all([
                page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST'),
                submitReview(page, review, captureName),
            ]);
            assert.equal((await response.json()).outcome, 'activated');
            await page.getByText('Changes applied.', { exact: true }).waitFor();
        };
        await apply();
        await limit.waitFor();
        assert.equal(await limit.inputValue(), '11');
        assert.equal(await fs.readFile(root, 'utf8'), withIncludes.replace('limit: 10', 'limit: 11'));

        const beforeDefaults = await fs.readFile(root, 'utf8');
        await selectItem(page, 'Widget defaults');
        assert.equal(await page.getByRole('treeitem', { name: 'clock defaults', exact: true }).count(), 0);
        await (await openManagement(page, 'management')).getByRole('button', { name: 'Add widget defaults', exact: true }).click();
        const defaults = page.getByRole('dialog', { name: 'Add widget defaults', exact: true });
        assert.equal(await defaults.getByRole('button', { name: 'RSS', exact: true }).count(), 0);
        await defaults.getByRole('searchbox', { name: 'Find a widget type' }).fill('clock');
        await defaults.getByRole('button', { name: 'Clock', exact: true }).click();
        await defaults.getByText('Optional settings', { exact: true }).click();
        const create = defaults.getByRole('button', { name: 'Stage creation', exact: true });
        assert.equal(await create.isDisabled(), true);
        await defaults.getByRole('combobox', { name: 'hide header', exact: true }).selectOption('false');
        await create.click();
        await apply();
        await selectItem(page, 'clock defaults', ['Widget defaults']);
        assert.equal(await page.getByRole('checkbox', { name: 'Hide header', exact: true }).isChecked(), false);
        assert.match(await fs.readFile(root, 'utf8'), /clock:\s+hide-header: false/);
        await (await openManagement(page, 'management')).getByRole('button', { name: 'Remove widget defaults', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), beforeDefaults);

        const configuration = page.getByRole('combobox', { name: 'Configuration', exact: true });
        await selectEditorContext(page, configuration, { label: 'Default' });
        await selectItem(page, 'Page theme', ['Editor fixture']);
        await page.getByText('Additional theme settings', { exact: true }).click();
        await page.getByRole('combobox', { name: 'Density', exact: true }).selectOption('compact');
        await apply();
        const dashboard = await context.newPage();
        try {
            await dashboard.goto(base + '/editor-fixture');
            assert.equal(await dashboard.locator('html').evaluate(el =>
                getComputedStyle(el).getPropertyValue('--theme-density').trim()), 'compact');
        } finally {
            await dashboard.close();
        }
        await (await openManagement(page, 'page-theme')).getByRole('button', { name: 'Remove page theme override', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), beforeDefaults);
        await selectEditorContext(page, configuration, 'global');

        await selectItem(page, 'evening', ['Theme presets']);
        assert.equal(await page.getByRole('checkbox', { name: 'Light', exact: true }).count(), 1);
        await selectItem(page, 'Footer right', ['Footer']);
        await page.locator('[data-inspector-layout]').getByText('Empty region', { exact: true }).waitFor();
        const footer = await openManagement(page, 'footer');
        await footer.getByRole('button', { name: 'Add micro-widget', exact: true }).click();
        await page.getByRole('dialog', { name: 'Micro-widget library' }).waitFor();
        await page.keyboard.press('Escape');

        await selectItem(page, 'Files & includes');
        const files = page.locator('.inspector-file-browser');
        const rootSection = files.locator('section.inspector-file-section');
        const newsRow = rootSection.getByRole('listitem').filter({ hasText: 'pages/news.yml' });
        assert.equal(await files.getByText('Files in the accepted configuration', { exact: true }).count(), 0);
        assert.equal(await page.locator('[data-inspector-property-search]').isVisible(), false);
        assert.equal(await newsRow.getByRole('button', { name: 'pages/news.yml', exact: true }).count(), 0);
        await screenshot(page, "root-include-list.png");
        const attach = rootSection.getByRole('button', { name: 'Add existing page file', exact: true });
        await attach.click();
        const form = page.getByRole('dialog', { name: 'Add existing page file', exact: true });
        const filename = form.getByLabel('filename (required)', { exact: true });
        await filename.waitFor();
        assert.equal(await form.locator('[data-inspector-library-context]').isVisible(), false);
        assert.equal(await form.getByRole('searchbox').count(), 0);
        assert.equal(await form.getByRole('combobox').count(), 0);
        assert.deepEqual(await form.getByRole('button').allTextContents(), ['Cancel', 'Stage include']);
        await screenshot(page, "root-include-attach.png");
        await page.keyboard.press('Escape');
        await form.waitFor({ state: 'hidden' });
        assert.equal(await attach.evaluate(element => document.activeElement === element), true);
        const detached = 'pages/existing-page-acceptance.yml';
        const detachedPath = path.join(config, detached);
        const detachedBody = '- name: Existing page acceptance\n  columns:\n    - size: full\n      widgets: []\n';
        await fs.writeFile(detachedPath, detachedBody, { flag: 'wx', mode: 0o600 });
        const beforeAttach = await fs.readFile(root, 'utf8');
        await attach.click();
        await filename.fill(detached);
        await form.getByRole('button', { name: 'Stage include', exact: true }).click();
        await apply();
        assert.match(await fs.readFile(root, 'utf8'), /\$include: pages\/existing-page-acceptance\.yml/);
        const detach = rootSection.getByRole('listitem').filter({ hasText: detached });
        await detach.getByRole('button', { name: 'Actions for ' + detached, exact: true }).click();
        await page.locator('#inspector-item-actions').getByRole('button', { name: 'Remove from configuration', exact: true }).click();
        await apply();
        assert.equal(await fs.readFile(root, 'utf8'), beforeAttach);
        assert.equal(await fs.readFile(detachedPath, 'utf8'), detachedBody);
        await fs.unlink(detachedPath);
        await newsRow.getByRole('button', { name: 'Actions for pages/news.yml', exact: true }).click();
        const fileActions = page.locator('#inspector-item-actions');
        assert.equal(await fileActions.getByRole('button', { name: 'Change target', exact: true }).count(), 0);
        assert.equal(await fileActions.getByRole('button', { name: 'Move up', exact: true }).count(), 0);
        await fileActions.getByRole('button', { name: 'Move down', exact: true }).click();
        await apply();
        const movedOrder = order.replace('news.yml', 'SWAP').replace('status.yml', 'news.yml').replace('SWAP', 'status.yml');
        const moved = withIncludes.replace('limit: 10', 'limit: 11').replace(order, movedOrder);
        assert.equal(await fs.readFile(root, 'utf8'), moved);

        await rootSection.getByRole('button', { name: 'Create new page file', exact: true }).click();
        const dialog = page.getByRole('dialog', { name: 'Create new page file' });
        assert.equal(await dialog.getByRole('heading', { name: 'Create new page file', exact: true }).count(), 1);
        await screenshot(page, "root-include-create.png");
        await dialog.getByLabel('name (required)', { exact: true }).fill('Files acceptance');
        await dialog.getByLabel('filename (required)', { exact: true }).fill('pages/files-acceptance.yml');
        await dialog.getByRole('button', { name: 'Stage creation' }).click();
        await apply();
        const created = 'pages/files-acceptance.yml';
        const body = await fs.readFile(path.join(config, created), 'utf8');
        assert.match(body, /^- name: "Files acceptance"/);
        assert.match(await fs.readFile(root, 'utf8'), /\$include: pages\/files-acceptance\.yml/);
        const createdRow = rootSection.getByRole('listitem').filter({ hasText: created });
        await createdRow.getByRole('button', { name: 'Actions for ' + created, exact: true }).click();
        await fileActions.getByRole('button', { name: 'Remove from configuration', exact: true }).click();
        await apply('root-include-detach-review.png');
        assert.equal(await fs.readFile(root, 'utf8'), moved);
        assert.equal(await fs.readFile(path.join(config, created), 'utf8'), body);
        await page.setViewportSize({ width: 390, height: 844 });
        await selectItem(page, 'Files & includes');
        await page.getByRole('button', { name: 'Layout', exact: true }).click();
        await rootSection.getByRole('button', { name: 'Create new page file', exact: true }).click();
        await dialog.getByRole('button', { name: 'Stage creation' }).waitFor();
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        await page.keyboard.press('Escape');
    } finally {
        await context.close();
    }
    console.log('Global defaults, presets, footer Add, and root page files passed browser acceptance.');
}


async function exploreEditorGallery(browser, directory, evidence) {
    const creation = JSON.parse(await fs.readFile(path.join(directory, 'creation.json')));
    const { editorFieldKey } = await import('../../internal/glance/static/js/config-inspector-editor.js');
    const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 980 } });
    try {
        await signIn(context, 'fixture-writer');
        const page = await context.newPage();
        const responses = new Map();
        page.on('response', response => {
            if (isCapabilityResponse(response) && response.ok()) {
                responses.set(new URL(response.url()).searchParams.get('scope'), response);
            }
        });
        const projected = (await (await context.request.get(base + snapshot)).json()).snapshot;
        await page.goto(base + workspace + '?dashboard=global');
        const mode = page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ });
        await mode.waitFor();
        const settings = page.locator('[data-inspector-properties]');
        const picker = page.getByRole('combobox', { name: 'Configuration', exact: true });
        const tabs = page.getByRole('combobox', { name: 'Page', exact: true });
        const tree = page.locator('[data-inspector-outline]');
        const slug = name => name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
        const capturedTypes = new Set();
        const visit = async (prefix, global) => {
            while (await tree.locator('[aria-expanded="false"] [data-tree-toggle]').count()) {
                await tree.locator('[aria-expanded="false"] [data-tree-toggle]').first().click();
            }
            const rows = await tree.locator('[data-tree-key]').evaluateAll(nodes => nodes.map(node => ({
                key: node.dataset.treeKey, label: node.getAttribute('aria-label'),
                type: node.dataset.widgetType,
            })));
            if (global) {
                const expected = ["Global theme", "Theme presets", "evening", "daylight", "Widget defaults",
                    "Global defaults", "Branding", "Decorations", "Files & includes", "Footer", "Footer left", "Footer right",
                    "rss defaults", "Server"];
                const labels = new Set(rows.map(row => row.label));
                assert.deepEqual(expected.filter(label => !labels.has(label)), [], "Missing global editor sections");
            }
            for (const row of rows) {
                const registered = row.type || creation.find(item => item.Type === row.label)?.Type;
                const type = registered || row.label;
                const catalog = prefix.startsWith("dashboard-registry") &&
                    rows.some(item => item.label.startsWith("Coverage status-bar ")) ? "micro" : "widget";
                if (prefix.startsWith("dashboard-registry") && !registered) continue;
                const identity = catalog + ":" + type;
                if (registered && capturedTypes.has(identity)) continue;
                if (registered) capturedTypes.add(identity);
                const id = prefix + '-' + slug(row.label) + '-' + slug(row.key);
                let section = global ? 'Global settings' : 'Pages';
                if (global && /theme|evening|daylight/i.test(row.label)) section = 'Themes';
                if (global && /defaults/i.test(row.label)) section = 'Widget defaults';
                if (global && row.label === 'Files & includes') section = 'Files and includes';
                if (row.key === 'dashboard') section = 'Dashboards';
                if (/^Column /.test(row.label)) section = 'Columns';
                if (registered) section = 'Widgets';
                evidence.expect(id, section);
                await tree.locator('[data-tree-key="' + row.key + '"] > .inspector-tree-line .inspector-tree-label').click();
                const more = settings.locator('.inspector-more-settings > summary').first();
                if (await more.isVisible()) await more.click();
                const scope = await mode.getAttribute('data-editor-scope');
                const capability = await responses.get(scope)?.json();
                const mounted = new Set(await page.locator('[data-editor-handle]').evaluateAll(controls =>
                    controls.map(control => control.dataset.editorHandle)));
                const controls = (capability?.fields ?? []).filter(field => editorFieldKey(field, projected)?.split(':')[0] === row.key)
                    .map(({ property, kind, state, handle }) => ({ property, kind, state, mounted: mounted.has(handle) }));
                await evidence.capture(page, id, { walk: true, type, ...(registered ? { catalog } : {}), controls });
            }
        };
        const capture = async (id, section, metadata) => {
            evidence.expect(id, section);
            await evidence.capture(page, id, metadata);
        };
        await capture('workspace-initial', 'Pages');
        const search = page.getByRole('searchbox', { name: 'Find in configuration tree' });
        await search.fill('footer right');
        assert.equal(await tree.getByRole('treeitem', { name: 'Footer right', exact: true }).count(), 1);
        assert.equal(await tree.getByRole('treeitem', { name: 'Widget defaults', exact: true }).count(), 0);
        await capture('configuration-tree-search', 'Global settings');
        await search.fill('');
        await visit("global", true);
        await selectItem(page, 'Widget defaults');
        await (await openManagement(page, 'widget-defaults')).getByRole('button', { name: 'Add widget defaults', exact: true }).click();
        const defaultsDialog = page.getByRole('dialog', { name: 'Add widget defaults' });
        await capture('widget-defaults-library', 'Widget defaults');
        for (const widget of creation.filter(item => item.Catalog === 'widget' && item.Type !== 'rss')) {
            const id = 'widget-defaults-create-' + widget.Type;
            const label = widget.Type.split('-').map(word => word[0].toUpperCase() + word.slice(1)).join(' ');
            const option = defaultsDialog.getByRole('button', { name: label, exact: true });
            if (!await option.count()) {
                evidence.exclude(id, 'No editable defaults are available for this registered type.');
                continue;
            }
            await option.click();
            await defaultsDialog.getByText('Optional settings', { exact: true }).click();
            await capture(id, 'Widget defaults', { type: widget.Type, catalog: 'widget-defaults' });
            await defaultsDialog.getByRole('button', { name: 'Back to types', exact: true }).click();
        }
        await page.keyboard.press('Escape');
        await defaultsDialog.waitFor({ state: 'hidden' });
        const defaultOptions = await picker.locator('option').evaluateAll(options =>
            options.filter(option => option.value !== 'global').map(option => ({ label: option.label, value: option.value })));
        for (const dashboard of defaultOptions) {
            await selectEditorContext(page, picker, dashboard.value);
            for (const value of await tabs.locator('option').evaluateAll(options => options.map(option => option.value))) {
                await selectEditorContext(page, tabs, value);
                await visit('dashboard-' + slug(dashboard.label) + '-page-' + value, false);
            }
        }
        for (const row of creation.filter(row => row.Catalog !== "footer")) {
            const catalog = row.Catalog === "widget" ? "widget" : "micro";
            if (!capturedTypes.has(catalog + ":" + row.Type)) {
                assert.notEqual(row.Status, "candidate-accepted", "Accepted registry fixture not rendered: " + catalog + "/" + row.Type);
            }
        }
        const missingTypes = new Set(creation.filter(row => row.Catalog !== 'footer').map(row =>
            (row.Catalog === 'widget' ? 'widget:' : 'micro:') + row.Type).filter(key => !capturedTypes.has(key)));
        assert.equal(missingTypes.size, 13, 'Approved-profile settings coverage differs from the source baseline');
        await selectEditorContext(page, picker, { label: 'Default' });
        await selectEditorContext(page, tabs, { label: 'Second fixture' });
        const catalogs = [
            ['widget', 'Head widgets', 'Add widget', 'Widget library'],
            ['status-bar', 'Status bar, status-bar', 'Add micro-widget', 'Micro-widget library'],
        ];
        for (const [catalog, row, add, dialogName] of catalogs) {
            if (catalog === 'status-bar') await selectItem(page, 'Status bar, status-bar', ['Second fixture', 'Head widgets']);
            const trigger = await treeAdd(page, row, add);
            await trigger.click();
            const library = page.getByRole('dialog', { name: dialogName });
            for (const type of creation.filter(type => type.Catalog === catalog)) {
                const id = catalog + '-creation-' + type.Type;
                const title = type.Type.split('-').map(part => part[0].toUpperCase() + part.slice(1)).join(' ');
                const button = library.getByRole('button', { name: title, exact: true });
                if (!await button.count()) {
                    evidence.exclude(id, 'This fixture destination did not advertise the registered type. The backend creation audit records candidate coverage.');
                    continue;
                }
                evidence.expect(id, 'Creation forms');
                await button.click();
                const optional = library.getByText('Optional settings', { exact: true });
                if (await optional.count() === 1) await optional.click();
                await evidence.capture(page, id, { walk: true, type: type.Type, catalog });
                await library.getByRole('button', { name: 'Back to types', exact: true }).click();
            }
            await page.keyboard.press('Escape');
            await library.waitFor({ state: 'hidden' });
        }
        await page.setViewportSize({ width: 820, height: 1040 });
        await selectItem(page, 'Second fixture');
        await capture('tablet-page-settings', 'Responsive layouts', { walk: true });
        await page.setViewportSize({ width: 390, height: 844 });
        await selectItem(page, 'Second fixture');
        await capture("mobile-page-settings", "Responsive layouts", { walk: true });
        await context.addCookies([{ name: "theme", value: "daylight", url: base }]);
        await page.goto(base + workspace + "?dashboard=global");
        await mode.waitFor();
        await selectItem(page, "Global theme");
        assert.equal(await page.locator('meta[name="color-scheme"]').getAttribute("content"), "light");
        const contrast = await page.locator('.inspector-header a').evaluate(link => {
            const canvas = document.createElement('canvas').getContext('2d');
            const luminance = color => {
                canvas.fillStyle = color;
                const values = canvas.fillStyle.slice(1).match(/../g).map(hex => parseInt(hex, 16) / 255);
                return values.map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4)
                    .reduce((sum, value, i) => sum + value * [0.2126, 0.7152, 0.0722][i], 0);
            };
            const a = luminance(getComputedStyle(link).color);
            const b = luminance(getComputedStyle(link.closest('header')).backgroundColor);
            return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        });
        assert.ok(contrast >= 4.5, 'Light-theme action link contrast: ' + contrast);

        await capture("mobile-light-global-theme", "Responsive layouts", { walk: true });
        return missingTypes;
    } finally {
        await context.close();
    }
}

async function responsiveWorkspace(browser, evidence) {
    for (const [name, width, height, light] of [
        ['desktop-dark', 1440, 900, false], ['desktop-light', 1440, 900, true],
        ['tablet-dark', 820, 1040, false], ['tablet-light', 1024, 768, true],
        ['mobile-light', 390, 844, true], ['narrow-dark', 320, 740, false],
    ]) {
        const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width, height }, hasTouch: width < 1100 });
        try {
            await signIn(context, 'fixture-writer');
            if (light) await context.addCookies([{ name: 'theme', value: 'daylight', url: base }]);
            const page = await context.newPage();
            const layout = page.locator('[data-inspector-layout]');
            const settings = page.locator('#inspector-properties-panel');
            const panelButton = panel => page.locator('[data-panel-target="' + panel + '"]');
            const selected = page.locator('#inspector-selection');
            const capture = async id => {
                if (!evidence) return;
                const captureID = name + '-' + id;
                evidence.expect(captureID, 'Responsive layouts');
                await evidence.capture(page, captureID, { walk: true });
            };
            const overflow = async () => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false, name);
            await page.goto(base + workspace + '?dashboard=0&page=1');
            await page.locator('[data-inspector-mode]').getByText('Editable', { exact: true }).waitFor();
            assert.equal(await page.locator('meta[name="color-scheme"]').getAttribute('content'), light ? 'light' : 'dark');
            if (width >= 1100) {
                const divider = page.getByRole('separator', { name: 'Resize settings', exact: true });
                await divider.focus();
                const before = (await settings.boundingBox()).width;
                await divider.press('ArrowLeft');
                assert.ok((await settings.boundingBox()).width > before, 'Settings did not resize from the keyboard');
                await page.getByRole('combobox', { name: 'Panel widths', exact: true }).selectOption('properties');
            } else {
                assert.equal(await settings.isVisible(), width >= 740);
                await panelButton('layout').click();
                assert.equal(await settings.isVisible(), width >= 740);
            }
            await layout.waitFor();
            assert.equal(await layout.locator('[data-region="head"]').count(), 1);
            assert.equal(await layout.locator('[data-region="bottom"]').count(), 1);
            const statusWidget = layout.locator('[data-region="head"] details[data-layout-group]').first();
            const statusToggle = statusWidget.locator('summary').first();
            const statusHeader = statusWidget.locator('..').locator(':scope > .inspector-layout-row > .inspector-card');
            assert.ok(await statusHeader.locator('.inspector-member-count').isVisible());
            const toggleBounds = await statusToggle.boundingBox();
            const cardBounds = await statusHeader.boundingBox();
            assert.ok(toggleBounds.x + toggleBounds.width <= cardBounds.x + 1, 'Disclosure overlaps selection in ' + name);
            assert.ok(Math.abs(toggleBounds.y - cardBounds.y) <= 4, 'Disclosure is not aligned with the header in ' + name);
            await statusToggle.focus();
            await statusToggle.press('Enter');
            const microWidget = statusWidget.locator('[data-composition="strip"] [data-layout-key]').first();
            await microWidget.waitFor();
            assert.ok((await microWidget.boundingBox()).width >= 24, 'Status-bar widget target is too narrow in ' + name);
            await statusToggle.click();
            await layout.getByRole('button', { name: 'Project bookmarks, bookmarks', exact: true }).click();
            assert.equal(await selected.textContent(), 'Project bookmarks');
            if (width < 740) {
                assert.equal(await selected.evaluate(el => el === document.activeElement), true);
                await panelButton('layout').click();
            }
            assert.equal(await layout.getByRole('button', { name: 'Project bookmarks, bookmarks', exact: true }).getAttribute('aria-pressed'), 'true');
            await overflow();
            await capture('layout');
            await selectItem(page, 'Project bookmarks, bookmarks', ['Second fixture', 'Column 1 · full']);
            await capture('bookmark-settings');
            const title = settings.getByRole('textbox', { name: 'Title', exact: true }).first();
            await title.fill('Responsive fixture');
            await title.press('Tab');
            const reviewAction = page.getByRole('button', { name: 'Review & apply', exact: true });
            await reviewAction.click();
            const review = page.getByRole('dialog', { name: 'Review changes' });
            await review.waitFor();
            assert.ok(await review.evaluate(el => el.contains(document.activeElement)));
            await capture('review');
            await page.keyboard.press('Escape');
            assert.ok(await reviewAction.evaluate(el => el === document.activeElement));
            await page.getByRole('button', { name: 'Discard', exact: true }).click();
            await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
            await selectItem(page, 'Column 1 · full', ['Second fixture']);
            if (width < 1100) {
                await panelButton("layout").click();
            }
            await page.locator("[data-layout-management]")
                .getByRole("button", { name: "Add widget", exact: true }).click();
            const library = page.getByRole('dialog', { name: 'Widget library', exact: true });
            const search = library.getByRole('searchbox', { name: 'Search widgets' });
            await search.fill('add, edit and delete tasks');
            const todo = library.getByRole('button', { name: 'To Do', exact: true });
            await todo.getByText(/A simple to-do list/).waitFor();
            assert.match(await todo.getAttribute('aria-description'), /A simple to-do list/);
            await screenshot(page, name + '-widget-library-todo-description.png');
            await search.fill('data is taken from yahoo finance');
            const stocks = library.getByRole('button', { name: 'Stocks', exact: true });
            await stocks.getByText(/Data is taken from Yahoo Finance/).waitFor();
            assert.match(await stocks.getAttribute('aria-description'), /Data is taken from Yahoo Finance/);
            await screenshot(page, name + '-widget-library-stocks-description.png');
            await search.clear();
            await library.getByRole('button', { name: 'Bookmarks', exact: true }).click();
            await capture('create-bookmarks');
            await library.getByRole('button', { name: 'Back to types', exact: true }).press('Enter');
            assert.ok(await library.getByRole('searchbox').evaluate(el => el === document.activeElement));
            await page.keyboard.press('Escape');
            await overflow();
        } finally {
            await context.close();
        }
    }
    console.log('Responsive editor layout, resizing, keyboard focus and dialog actions passed in six viewport/theme combinations.');
}

async function dashboardInitialPageChoices(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const initial = { width: 1440, height: 900 };
    const viewports = [['desktop', initial], ['tablet', { width: 820, height: 1010 }], ['mobile', { width: 390, height: 844 }]];
    for (const [device, viewport] of viewports) {
        for (const light of [false, true]) {
            const context = await browser.newContext({ viewport, ignoreHTTPSErrors: true, hasTouch: device !== 'desktop' });
            try {
                await signIn(context, 'fixture-layout-writer');
                if (light) await context.addCookies([{ name: 'theme', value: 'daylight', url: base }]);
                const page = await context.newPage();
                await page.goto(base + workspace);
                const editable = () => page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
                await editable();
                assert.equal(await page.locator('meta[name="color-scheme"]').getAttribute('content'), light ? 'light' : 'dark');
                const open = async name => {
                    const menu = await openManagement(page, 'dashboard');
                    assert.equal(await menu.locator('[data-inspector-item-actions-title]').textContent(), 'Configuration');
                    await menu.getByRole('button', { name: 'Add dashboard', exact: true }).click();
                    const dialog = page.getByRole('dialog', { name: 'Add dashboard', exact: true });
                    await dialog.getByLabel('name (required)', { exact: true }).fill(name);
                    return dialog;
                };
                const confirm = page.getByRole('button', { name: 'Review & apply', exact: true });
                const id = device + '-' + (light ? 'light' : 'dark');
                // Keep the fixture unchanged between viewport runs. Commit the
                // two transactions after the last viewport has seen both forms.
                const activate = device === 'mobile' && light;
                const reviewCreation = async (expected, choice) => {
                    await confirm.click();
                    const review = page.getByRole('dialog', { name: 'Review changes', exact: true });
                    await review.getByText(expected).waitFor();
                    await screenshot(page, 'dashboard-create-' + id + '-' + choice + '-review.png');
                    if (!activate) {
                        await review.getByRole('button', { name: 'Continue editing', exact: true }).click();
                        await page.getByRole('button', { name: 'Discard', exact: true }).click();
                        await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
                        assert.equal(await confirm.isVisible(), false);
                        assert.equal(await fs.readFile(root, 'utf8'), original);
                        return;
                    }
                    const response = page.waitForResponse(reply => reply.url() === base + transactions && reply.request().method() === 'POST');
                    await review.getByRole('button', { name: 'Apply changes', exact: true }).click();
                    assert.equal((await (await response).json()).outcome, 'activated');
                    await editable();
                };
                let dialog = await open('Shared workspace');
                const mode = () => dialog.getByRole('combobox', { name: 'Initial page (required)', exact: true });
                const stage = () => dialog.getByRole('button', { name: 'Stage creation', exact: true });
                assert.equal(await mode().inputValue(), '');
                await stage().click();
                assert.equal(await dialog.isVisible(), true);
                assert.equal(await confirm.isVisible(), false);
                await mode().selectOption('existing');
                const existing = dialog.getByRole('combobox', { name: 'Existing page (required)', exact: true });
                assert.equal(await existing.inputValue(), '');
                await dialog.getByText(/The new dashboard will share this page/).waitFor();
                await stage().click();
                assert.equal(await dialog.isVisible(), true);
                await existing.selectOption({ label: 'Second fixture' });
                await screenshot(page, 'dashboard-create-' + id + '-existing.png');
                await mode().selectOption('new');
                await dialog.getByLabel('New page name (required)', { exact: true }).fill('Independent notes');
                const columns = dialog.getByRole('combobox', { name: 'Initial column layout (required)', exact: true });
                assert.equal(await columns.inputValue(), '');
                await stage().click();
                assert.equal(await dialog.isVisible(), true);
                await columns.selectOption('small,full,small');
                await dialog.getByLabel('name (required)', { exact: true }).fill('Independent workspace');
                await screenshot(page, 'dashboard-create-' + id + '-new.png');
                assert.ok(await dialog.evaluate(node => node.getBoundingClientRect().width <= innerWidth &&
                    node.getBoundingClientRect().height <= innerHeight));
                await page.keyboard.press('Escape');
                assert.equal(await confirm.isVisible(), false);
                assert.equal(await fs.readFile(root, 'utf8'), original);
                const snapshotView = async () => (await (await context.request.get(base + snapshot)).json()).snapshot;
                const before = await snapshotView();
                const selected = before.pages.findIndex(item => item.label === 'Second fixture');
                dialog = await open('Shared workspace');
                await mode().selectOption('existing');
                await dialog.getByRole('combobox', { name: 'Existing page (required)', exact: true }).selectOption(String(selected));
                await stage().click();
                await reviewCreation(/Create Shared workspace with the shared page Second fixture/, 'existing');
                if (activate) {
                    const shared = await snapshotView();
                    assert.deepEqual(shared.dashboards.find(item => item.label === 'Shared workspace').pages, [selected]);
                    assert.deepEqual(shared.pages, before.pages);
                }
                dialog = await open('Independent workspace');
                await mode().selectOption('new');
                await dialog.getByLabel('New page name (required)', { exact: true }).fill('Independent notes');
                await dialog.getByRole('combobox', { name: 'Initial column layout (required)', exact: true }).selectOption('small,full,small');
                await stage().click();
                await reviewCreation(/Create Independent workspace with the independent page Independent notes/, 'new');
                if (!activate) continue;
                const created = await snapshotView();
                const [index] = created.dashboards.find(item => item.label === 'Independent workspace').pages;
                assert.equal(created.pages[index].label, 'Independent notes');
                assert.deepEqual(created.pages[index].children.filter(item => item.label.startsWith('Column ')).map(item => item.label),
                    ['Column 1 · small', 'Column 2 · full', 'Column 3 · small']);
                assert.equal(created.dashboards.filter(item => item.pages.includes(index)).length, 1);
            } finally {
                await context.close();
            }
        }
    }
    console.log('Both dashboard creation choices passed form and staged review checks in six viewport/theme combinations and activated in Chromium.');
}

async function originWorkflows(browser, directory) {
    const direct = directEditorOrigin;
    const signInFromPage = async (page, origin, username) => {
        await page.goto(origin + '/login');
        const status = await page.evaluate(async username => (await fetch('/api/authenticate', {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password: 'editor-fixture-password' }),
        })).status, username);
        assert.equal(status, 200);
    };
    const statusOf = (page, route) => page.evaluate(async route => (await fetch(route, { cache: 'no-store' })).status, route);
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const capabilityRoute = '/api/config-inspector/editor';
    const availabilityRoute = capabilityRoute + '/availability';
    for (const [origin, label, viewport] of [
        [direct, 'http-desktop', { width: 1440, height: 1000 }],
        [direct, 'http-tablet', { width: 900, height: 1024 }],
        [direct, 'http-mobile', { width: 390, height: 844 }],
        [base, 'https-desktop', { width: 1440, height: 1000 }],
        [base, 'https-mobile', { width: 390, height: 844 }],
    ]) {
        const context = await browser.newContext({ viewport, hasTouch: viewport.width <= 900, ignoreHTTPSErrors: true });
        try {
            const page = await context.newPage();
            await signInFromPage(page, origin, 'fixture-writer');
            const cookie = (await context.cookies(origin)).find(cookie => cookie.httpOnly);
            assert.ok(cookie, 'authentication issued an HttpOnly session cookie');
            assert.equal(cookie.secure, origin === base);
            await openDashboardFromAnotherSite(page, origin);
            assert.equal(await page.evaluate(() => isSecureContext), origin === base);
            await page.locator('[data-check-config-editor]').filter({ hasText: /^Edit config$/ }).first()
                .waitFor({ state: 'attached' });
            // Use the visible dashboard navigation at this viewport.
            const mobileMenu = await page.locator('.mobile-navigation').isVisible();
            await openDashboardMenu(page, mobileMenu);
            const menu = mobileMenu ? page.locator('.mobile-navigation-actions')
                : page.locator('.dashboard-switcher-menu').filter({ visible: true });
            await menu.getByRole('link', { name: 'Edit config', exact: true }).click();
            await page.waitForURL(url => url.origin === origin && url.pathname === workspace);
            await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
            const [reply] = await Promise.all([
                page.waitForResponse(isCapabilityResponse),
                page.goto(origin + workspace),
            ]);
            assert.equal(reply.status(), 200);
            assert.ok((await reply.json()).fields.length > 0);
            await screenshot(page, label + '-workspace.png');
            if (label.endsWith('-desktop')) {
                await openProperties(page, false);
                const width = page.getByRole('combobox', { name: 'Width', exact: true });
                const apply = page.getByRole('button', { name: 'Review & apply', exact: true });
                const initial = await width.inputValue();
                assert.equal(initial, 'default');
                await width.selectOption('wide');
                await apply.click();
                const review = page.getByRole('dialog', { name: 'Review changes' });
                await review.getByText('Editor fixture · Width').waitFor();
                await screenshot(page, label + '-review.png');
                const [applied] = await Promise.all([
                    page.waitForResponse(response => response.url() === origin + transactions && response.request().method() === 'POST'),
                    review.getByRole('button', { name: 'Apply changes', exact: true }).click(),
                ]);
                assert.match(applied.request().postDataJSON().requestId, /^[0-9a-f]{32}$/);
                assert.equal((await applied.json()).outcome, 'activated');
                const status = page.locator('[data-inspector-status]');
                await status.filter({ hasText: 'Changes applied.' }).waitFor();
                assert.equal(await fs.readFile(root, 'utf8'), original.replace('width: default', 'width: wide'));
                const runtime = await context.newPage();
                await runtime.goto(origin);
                await runtime.locator('.content-bounds.grow.content-bounds-wide').waitFor();
                await runtime.close();
                await width.selectOption(initial);
                await submitReview(page, apply);
                await status.filter({ hasText: 'Changes applied.' }).waitFor();
                assert.equal(await fs.readFile(root, 'utf8'), original);
                await context.clearCookies();
                assert.equal(await statusOf(page, capabilityRoute), 401);
                console.log(label + ': Preview, activation, runtime width, exact YAML restoration, and session loss passed.');
            }
            console.log(label + ': cross-site dashboard, menu, direct workspace, capabilities, and cookie attributes passed.');
        } finally {
            await context.close();
        }
    }
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        const directPage = await context.newPage();
        await signInFromPage(directPage, direct, 'fixture-reader');
        assert.equal(await statusOf(directPage, snapshot), 200);
        assert.equal(await statusOf(directPage, capabilityRoute), 403);
        await context.clearCookies();
        await directPage.goto(direct);
        await directPage.getByRole('button', { name: 'CONTINUE AS GUEST' }).click();
        await directPage.waitForURL(url => !url.pathname.endsWith('/login'));
        assert.equal(await statusOf(directPage, capabilityRoute), 403);
        const unapproved = await context.newPage();
        await signInFromPage(unapproved, 'http://127.0.0.1:18080', 'fixture-writer');
        assert.equal(await statusOf(unapproved, capabilityRoute), 403);
        await unapproved.close();
        await signInFromPage(directPage, direct, 'fixture-writer');
        const securePage = await context.newPage();
        await signInFromPage(securePage, base, 'fixture-writer');
        const httpsOnly = original.replace('allow-insecure: true', 'allow-insecure: false')
            .replace(', ' + direct, '');
        try {
            await fs.writeFile(root, httpsOnly);
            let denied = false;
            for (let attempt = 0; attempt < 50 && !denied; attempt++) {
                denied = await statusOf(directPage, availabilityRoute) === 403;
                if (!denied) await delay(200);
            }
            assert.equal(denied, true);
            assert.equal(await statusOf(directPage, capabilityRoute), 403);
            assert.equal(await statusOf(securePage, availabilityRoute), 200);
            assert.equal(await statusOf(directPage, snapshot), 200);
        } finally {
            await fs.writeFile(root, original);
        }
        assert.equal(await fs.readFile(root, 'utf8'), original);
        console.log('Reader, guest, unapproved origin, live removal of HTTP editing, and preserved HTTPS/inspection passed.');
    } finally {
        await context.close();
    }
}

async function filesystemCapabilityRefresh(browser, directory) {
    const root = path.join(directory, "config/glance.yml");
    const original = await fs.readFile(root);
    const mode = (await fs.stat(root)).mode & 0o777;
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await signIn(context, "fixture-writer");
        const page = await context.newPage();
        const url = base + workspace + "?dashboard=0&page=1";
        const status = page.locator("[data-inspector-mode]");
        const capability = action => Promise.all([
            page.waitForResponse(isCapabilityResponse),
            action(),
        ]).then(async ([response]) => {
            assert.equal(response.status(), 200);
            return response.json();
        });

        await fs.chmod(root, 0o444);
        const before = await capability(() => page.goto(url));
        assert.equal(before.fields.length, 0);
        assert.ok(before.sourceProven > 0);
        await status.filter({ hasText: /^Read only$/ }).waitFor();

        await fs.chmod(root, mode);
        const refreshed = await capability(() =>
            page.getByRole("button", { name: "Refresh", exact: true }).click());
        assert.equal(refreshed.scope, before.scope);
        assert.equal(refreshed.revision, before.revision);
        assert.ok(refreshed.fields.length > 0);
        await status.filter({ hasText: /^Editable$/ }).waitFor();

        await fs.chmod(root, 0o444);
        const revoked = await capability(() => page.reload());
        assert.equal(revoked.scope, before.scope);
        assert.equal(revoked.fields.length, 0);
        await status.filter({ hasText: /^Read only$/ }).waitFor();

        await fs.chmod(root, mode);
        const recovered = await capability(() => page.reload());
        assert.equal(recovered.scope, before.scope);
        assert.equal(recovered.fields.length, refreshed.fields.length);
        await status.filter({ hasText: /^Editable$/ }).waitFor();
        assert.deepEqual(await fs.readFile(root), original);
        console.log("Same-scope editor Refresh and reload restored and revoked filesystem capabilities correctly.");
    } finally {
        await fs.chmod(root, mode);
        await context.close();
    }
}

async function retiredIntegrationCompatibility(browser, directory) {
    const root = path.join(directory, 'config/glance.yml');
    const original = await fs.readFile(root, 'utf8');
    const legacy = original.replace('widget-defaults:\n  types:\n',
        'widget-defaults:\n  types:\n    reddit:\n      cache: 30m\n') +
        '\nplaywright:\n  reddit:\n    password: ${GLANCE_EDITOR_RETIRED_MISSING_PASSWORD}\n';
    assert.notEqual(legacy, original);
    assert.ok(legacy.includes('    reddit:\n      cache: 30m'));
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    const waitForLegacy = async expected => {
        for (let attempt = 0; attempt < 50; attempt++) {
            const response = await context.request.get(base + snapshot);
            if (response.ok()) {
                const projection = (await response.json()).snapshot;
                const retired = (projection.diagnostics || []).filter(label => label.includes('Retired configuration entry'));
                if (expected ? retired.length === 2 : retired.length === 0) return;
            }
            await delay(200);
        }
        assert.fail('The watcher did not accept the expected retirement diagnostic state');
    };
    try {
        await signIn(context, 'fixture-retirement-writer');
        await fs.writeFile(root, legacy);
        await waitForLegacy(true);
        const page = await context.newPage();
        await page.goto(base);
        const editorLinks = page.locator('[data-check-config-editor]');
        await editorLinks.filter({ hasText: /^Edit config$/ }).first().waitFor({ state: 'attached' });
        await page.goto(base + workspace + '?dashboard=0&page=0');
        await page.locator('[data-inspector-mode]').filter({ hasText: /^Editable$/ }).waitFor();
        await openProperties(page, false);
        const width = page.getByRole('combobox', { name: 'Width', exact: true });
        const apply = page.getByRole('button', { name: 'Review & apply', exact: true });
        const status = page.locator('[data-inspector-status]');
        assert.equal(await width.inputValue(), 'default');
        await width.selectOption('wide');
        await submitReview(page, apply);
        await status.filter({ hasText: 'Changes applied.' }).waitFor();
        assert.equal(await fs.readFile(root, 'utf8'), legacy.replace('width: default', 'width: wide'));
        await width.selectOption('default');
        await submitReview(page, apply);
        await status.filter({ hasText: 'Changes applied.' }).waitFor();
        assert.equal(await fs.readFile(root, 'utf8'), legacy);
        console.log('Retired configuration: missing credentials, Edit config, editable workspace, Apply, and exact legacy YAML preservation passed.');
    } finally {
        await fs.writeFile(root, original);
        // Do not return to the normal suite until the original generation is active.
        try { await waitForLegacy(false); } finally { await context.close(); }
    }
}

async function main() {
    if (process.argv[2] === '--production-derived') {
        await require('./config-editor-acceptance.js').run({ chromium, signIn, openManagement, submitReview });
        return;
    }
    const directory = process.argv[2];
    const galleryPath = process.env.GLANCE_EDITOR_GALLERY;
    if (galleryPath) evidence = require("./config-editor-gallery.js").gallery(galleryPath, process.env.GLANCE_EDITOR_REVISION);
    const origins = process.argv.includes('--origins');
    const tlsProxy = process.argv.includes('--external-proxy') ? undefined : await startProxy(directory, origins ? '127.0.0.2' : undefined);
    let directProxy, browser;
    try {
        const args = ['--no-sandbox'];
        if (origins) {
            directProxy = await startDirectFixtureProxy();
            args.push('--proxy-server=http://127.0.0.1:' + directProxy.address().port);
        }
        browser = await chromium.launch({
            executablePath: process.env.GLANCE_VISUAL_CHROME || '/usr/bin/google-chrome',
            args,
        });
        if (origins) return await originWorkflows(browser, directory);
        if (process.argv.includes('--rss-filter')) {
            return await require('./config-editor-rss-filter.js').run({ browser, directory, base, workspace, signIn, selectItem, treeAdd, submitReview });
        }
        if (process.argv.includes('--registry')) {
            return await require('./config-editor-registry.js').run({ browser, directory, base, workspace, signIn, selectItem, treeAdd, submitReview });
        }
        if (process.argv.includes("--final")) {
            return await require("./config-editor-final.js").run({ browser, directory, base, workspace, signIn, selectItem, submitReview });
        }
        if (process.argv.includes('--dashboard-creation')) {
            return await dashboardInitialPageChoices(browser, directory);
        }
        if (process.argv.includes('--ux')) {
            return await recordWorkflow(browser, 'workspace-and-keyboard', recorded =>
                require('./config-editor-ux.js').run({ browser: recorded, directory, base, workspace, signIn, selectItem, screenshot, submitReview }));
        }
        if (process.argv.includes('--refinement')) {
            return await recordWorkflow(browser, 'usability-and-draft-recovery', recorded =>
                require('./config-editor-refinement.js').run({ browser: recorded, directory, base, workspace, signIn,
                    selectItem, submitReview, isCapabilityResponse }));
        }
        if (process.argv.includes('--read-only')) {
            const context = await browser.newContext({ ignoreHTTPSErrors: true });
            try {
                await signIn(context, 'fixture-writer');
                const page = await context.newPage();
                const dashboardCapability = page.waitForResponse(response => response.url() === base + '/api/config-inspector/editor/availability');
                await openDashboardFromAnotherSite(page);
                const dashboardReply = await dashboardCapability;
                if (dashboardReply.ok()) assert.equal((await dashboardReply.json()).writable, 0);
                else assert.equal(dashboardReply.status(), 503);
                const editorLinks = await page.locator('[data-check-config-editor]').allTextContents();
                assert.deepEqual(editorLinks, ['Inspect config', 'Inspect config']);
                const capability = page.waitForResponse(response => isCapabilityResponse(response));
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
        await filesystemCapabilityRefresh(browser, directory);
        await dashboardEditorEntry(browser);
        if (process.argv.includes('--dashboard-entry')) return;
        if (!galleryPath) await retiredIntegrationCompatibility(browser, directory);
        const missingTypes = evidence ? await exploreEditorGallery(browser, directory, evidence) : undefined;
        await recordWorkflow(browser, 'responsive-navigation', recorded => responsiveWorkspace(recorded, evidence));
        for (const [name, exercise, ...args] of [
            ['draft-review-apply-desktop', writer, false],
            ['draft-review-apply-phone', writer, true],
            ['widget-creation-and-removal', propertyLifecycle],
            ['dashboard-page-order', pageOrder],
            ['footer-and-status-bar-phone', microWidgetLifecycle],
            ['page-column-and-dashboard-management', configurationStructure],
            ['bookmark-collection-settings', collectionWorkspace],
            ['files-includes-and-templates', includeAndTemplateLifecycle],
            ['global-theme-defaults-and-root-files', globalSettingsAndFiles],
            ['shortcuts-and-nested-settings', navigationAndContainerSettings],
            ['custom-api-subrequest-settings', customAPISubrequestTimeout],
            ['mountpoint-display-settings', mountpointDisplaySettings],
            ['monitor-and-extension-settings', sourceConditionedProperties],
            ['mountpoint-profile-management', mountpointProfileSettings],
            ['widget-move-and-copy', widgetTransferLifecycle],
            ['approved-provider-profiles', providerProfileLifecycle],
            ['rooted-file-profile', rootedFileProfileLifecycle],
        ]) {
            await recordWorkflow(browser, name, recorded => exercise(recorded, directory, ...args));
        }
        const reader = await browser.newContext({ ignoreHTTPSErrors: true });
        try {
            await signIn(reader, 'fixture-reader');
            const page = await reader.newPage();
            await openDashboardFromAnotherSite(page);
            assert.equal(await page.locator('[data-check-config-editor]').count(), 0);
            const readerLinks = await page.locator('a[href^="' + workspace + '?"]').allTextContents();
            assert.ok(readerLinks.length > 0 && readerLinks.every(label => label === 'Inspect config'));
            assert.equal((await page.goto(base + workspace)).status(), 200);
            await page.locator('[data-inspector-mode]').filter({ hasText: 'Read only' }).waitFor();
            assert.equal(await page.locator('[data-config-editor]').count(), 0);
            assert.equal(await page.getByRole('checkbox').count(), 0);
            assert.equal(await page.getByRole('combobox', { name: 'Width', exact: true }).count(), 0);
            await screenshot(page, "inspector-read-only.png");
            assert.equal((await reader.request.get(base + snapshot)).status(), 200);
            assert.equal((await reader.request.get(base + '/api/config-inspector/editor')).status(), 403);
        } finally {
            await reader.close();
        }
        console.log('Read-only inspector behavior passed.');
        await recordWorkflow(browser, 'approved-stylesheet-profile', recorded => stylesheetProfileLifecycle(recorded, directory));
        await recordWorkflow(browser, 'page-route-with-access-migration', recorded => accessRouteMigration(recorded, directory));
        if (evidence) {
            await require('./config-editor-registry.js').captureProviderSettings(
                { browser, directory, base, workspace, signIn, selectItem, treeAdd, submitReview }, missingTypes, evidence);
        }
        await dashboardInitialPageChoices(browser, directory);
    } catch (error) {
        if (evidence) await evidence.finish().catch(reportError => console.error(reportError));
        throw error;
    } finally {
        if (browser) await browser.close();
        for (const proxy of [directProxy, tlsProxy]) {
            if (proxy) {
                proxy.closeAllConnections();
                await new Promise(resolve => proxy.close(resolve));
            }
        }
    }
    if (evidence) assert.deepEqual(await evidence.finish(), [], "Missing required gallery captures");
}

main().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
