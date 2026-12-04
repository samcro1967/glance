'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require('playwright');

const [base, current, upgrade] = process.argv.slice(2);
const namespace = '/api/personal-state/release-announcement/installed';
const fixture = name => ({ 'X-Glance-Release-Fixture': name });
const dialog = page => page.getByRole('dialog', { name: "What's new" });
const button = (page, name) => page.getByRole('button', { name, exact: true });
const menuTrigger = (page, mobile) => mobile
    ? page.getByRole('checkbox', { name: 'Dashboard menu' })
    : page.getByRole('button', { name: /^(Switch dashboard|Application menu)$/ });
const openMenu = (page, mobile) => menuTrigger(page, mobile).press(mobile ? 'Space' : 'Enter');
const menu = (page, mobile) => mobile
    ? page.locator('.mobile-navigation-actions')
    : page.locator('.dashboard-switcher-menu').filter({ visible: true });

async function load(page, name) {
    await page.setExtraHTTPHeaders(fixture(name));
    assert.equal((await page.goto(base)).status(), 200);
    await page.locator('#page[data-enhancements-ready="true"]').waitFor();
}

async function signIn(context, user) {
    const response = await context.request.post(base + '/api/authenticate', {
        headers: fixture('current'), data: { username: user, password: 'fixture-password' },
    });
    assert.equal(response.status(), 200);
}

async function stored(context, name, expected) {
    const response = await context.request.get(base + namespace, { headers: fixture(name) });
    assert.equal(response.status(), expected ? 200 : 404);
    if (expected) assert.equal(await response.json(), expected);
}

async function manual(page, mobile) {
    await openMenu(page, mobile);
    await button(menu(page, mobile), "What's new").press('Enter');
    await dialog(page).waitFor();
}

async function acknowledge(page, code) {
    const [response] = await Promise.all([
        page.waitForResponse(response => response.url().endsWith(namespace) && response.request().method() === 'POST'),
        button(dialog(page), 'Got it').click(),
    ]);
    assert.equal(response.status(), code);
}

async function capture(page, label, state) {
    const directory = process.env.GLANCE_RELEASE_SCREENSHOTS;
    if (!directory) return;
    await fs.mkdir(directory, { recursive: true });
    await page.screenshot({ path: path.join(directory, label + '-' + state + '.png'), animations: 'disabled' });
}

async function checkFocusRestored(page, mobile) {
    await dialog(page).waitFor({ state: 'hidden' });
    await page.waitForFunction(narrow => document.activeElement === document.querySelector(
        narrow ? '.mobile-navigation-page-links-input' : '.dashboard-switcher'), mobile, { timeout: 5000 });
}

const failSave = route => route.request().method() === 'POST'
    ? route.fulfill({ status: 503 }) : route.continue();

async function checkResponsiveAnnouncement(browser, device, viewport, scheme) {
    const mobile = device !== 'desktop';
    const label = device + '-' + scheme;
    const context = await browser.newContext({ viewport, hasTouch: mobile });
    try {
        await context.addCookies([{ name: 'theme', value: scheme === 'light' ? 'daylight' : 'evening', url: base }]);
        const page = await context.newPage();
        await load(page, 'dev');
        assert.equal(await page.locator('html').getAttribute('data-scheme'), scheme);
        assert.equal(await dialog(page).isVisible(), false);
        await openMenu(page, mobile);
        assert.equal(await menu(page, mobile).getByRole('link', { name: 'Star on GitHub' }).getAttribute('href'),
            'https://github.com/samcro1967/glance');
        await button(menu(page, mobile), "What's new").press('Enter');
        await dialog(page).getByText(/development build/).waitFor();
        assert.equal(await button(dialog(page), 'Got it').count(), 0);
        await page.keyboard.press('Escape');
        await checkFocusRestored(page, mobile);

        await load(page, 'no-star');
        await manual(page, mobile);
        assert.equal(await dialog(page).getByRole('link', { name: /Star on GitHub/ }).count(), 0);
        await load(page, 'no-announcement');
        assert.equal(await page.locator('#release-announcement, [data-release-announcement-open]').count(), 0);
        await openMenu(page, mobile);
        assert.equal(await menu(page, mobile).getByRole('link', { name: 'Star on GitHub' }).isVisible(), true);
        await load(page, 'no-notes');
        assert.equal(await dialog(page).isVisible(), false);
        await manual(page, mobile);
        await dialog(page).getByText(/currently unavailable/).waitFor();

        await signIn(context, 'alice');
        await load(page, 'long');
        const release = dialog(page);
        await release.waitFor();
        await stored(context, 'long', null);
        const withinViewport = async () => {
            const box = await release.boundingBox();
            assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= viewport.width &&
                box.y + box.height <= viewport.height, JSON.stringify(box));
            assert.ok(await release.evaluate(node => node.scrollWidth <= node.clientWidth));
        };
        await withinViewport();
        await capture(page, label, 'automatic');
        const scroll = release.locator('.release-announcement-content');
        assert.ok(await scroll.evaluate(node => node.scrollHeight > node.clientHeight));
        await scroll.hover();
        await page.mouse.wheel(0, 900);
        await page.waitForFunction(() => document.querySelector('.release-announcement-content').scrollTop > 0);
        await withinViewport();
        await capture(page, label, 'scrolled');
        await page.keyboard.press('Escape');
        await release.waitFor({ state: 'hidden' });
        await stored(context, 'long', null);

        await manual(page, mobile);
        assert.ok(await button(release, 'Close').evaluate(node => document.activeElement === node));
        await page.keyboard.press('Tab');
        assert.ok(await button(release, 'Got it').evaluate(node => document.activeElement === node));
        await page.route('**' + namespace, failSave);
        await acknowledge(page, 503);
        await release.getByRole('status').getByText(/could not be loaded or saved/).waitFor();
        assert.equal(await button(release, 'Got it').isEnabled(), true);
        await withinViewport();
        await capture(page, label, 'acknowledgment-failed');
        await page.evaluate(narrow => new Promise(resolve => {
            const release = document.getElementById('release-announcement');
            const visibleMenu = narrow ? '.mobile-navigation' : '.dashboard-switcher';
            release.addEventListener('close', resolve, { once: true });
            release.close();
            document.querySelector(visibleMenu + ' [data-release-announcement-open]').click();
        }), mobile);
        await release.waitFor();
        await page.keyboard.press('Escape');
        await checkFocusRestored(page, mobile);
        await stored(context, 'long', null);
        console.log(label + ': branding, automatic announcement, keyboard reopening, Escape, focus restoration, long scrolling, containment and failed acknowledgment passed.');
    } finally {
        await context.close();
    }
}

async function run() {
    const browser = await chromium.launch({
        executablePath: process.env.GLANCE_VISUAL_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox'],
    });
    try {
        for (const [device, width, height] of [
            ["desktop", 1440, 900], ["tablet", 820, 1024], ["mobile", 390, 844],
        ]) {
            for (const scheme of ["light", "dark"]) {
                await checkResponsiveAnnouncement(browser, device, { width, height }, scheme);
            }
        }

        const visitor = await browser.newContext();
        const visitorPage = await visitor.newPage();
        let automaticExternalReads = 0;
        let serverReads = 0;
        await visitorPage.route('https://external.invalid/**', route => {
            automaticExternalReads++;
            return route.abort();
        });
        visitorPage.on('request', request => { if (request.url().endsWith(namespace)) serverReads++; });
        await load(visitorPage, 'browser');
        await dialog(visitorPage).waitFor();
        assert.equal(await dialog(visitorPage).getByRole('link', { name: 'Full release on GitHub' }).getAttribute('href'),
            'https://github.com/samcro1967/glance/releases/tag/' + current);
        assert.equal(await dialog(visitorPage).locator('img, script, [href^="javascript:"]').count(), 0);
        await dialog(visitorPage).getByText('Fixture image').waitFor();
        assert.equal(automaticExternalReads, 0);
        await button(dialog(visitorPage), 'Close').click();
        await load(visitorPage, 'browser');
        await dialog(visitorPage).waitFor();
        await button(dialog(visitorPage), 'Got it').click();
        await dialog(visitorPage).waitFor({ state: 'hidden' });
        await load(visitorPage, 'browser');
        assert.equal(await dialog(visitorPage).isVisible(), false);
        assert.equal(serverReads, 0);
        await manual(visitorPage, false);
        await visitor.close();
        console.log('Safe Markdown, browser acknowledgment, Close, Got it and manual reopening passed.');

        const first = await browser.newContext();
        const firstPage = await first.newPage();
        await signIn(first, 'alice');
        await load(firstPage, 'current');
        await dialog(firstPage).waitFor();
        await stored(first, 'current', null);
        await firstPage.route('**' + namespace, failSave);
        await acknowledge(firstPage, 503);
        await dialog(firstPage).getByRole('status').waitFor();
        assert.equal(await dialog(firstPage).isVisible(), true);
        await firstPage.unroute('**' + namespace, failSave);
        await acknowledge(firstPage, 204);
        await dialog(firstPage).waitFor({ state: 'hidden' });
        await stored(first, 'current', current);
        assert.equal(await firstPage.evaluate(() => Object.keys(localStorage).some(key => key.includes('release-announcement'))), false);

        const second = await browser.newContext();
        await signIn(second, 'alice');
        const secondPage = await second.newPage();
        await load(secondPage, 'current');
        await manual(secondPage, false);
        await button(dialog(secondPage), 'Close').click();
        await load(secondPage, 'upgrade');
        await dialog(secondPage).waitFor();
        await acknowledge(secondPage, 204);
        await dialog(secondPage).waitFor({ state: 'hidden' });
        await load(firstPage, 'current');
        await manual(firstPage, false);
        await acknowledge(firstPage, 204);
        await dialog(firstPage).waitFor({ state: 'hidden' });
        await stored(first, 'current', upgrade);
        await load(firstPage, 'upgrade');
        await manual(firstPage, false);
        await button(dialog(firstPage), 'Close').click();
        assert.equal((await first.request.post(base + '/logout', {
            headers: fixture('current'), maxRedirects: 0,
        })).status(), 303);
        await signIn(first, 'bob');
        await stored(first, 'current', null);
        await load(firstPage, 'current');
        await dialog(firstPage).waitFor();
        await first.close();
        await second.close();
        console.log('Server-only persistence, cross-context sessions, identity changes, failure recovery, rollback and re-upgrade passed.');
    } finally {
        await browser.close();
    }
}

run().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
