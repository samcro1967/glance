'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require('playwright');
const base = process.argv[2];
const target = process.env.GLANCE_PROJECT_ANNOUNCEMENT_SCREENSHOTS;
const button = (scope, name) => scope.getByRole('button', { name, exact: typeof name === 'string' });
const dialog = page => page.getByRole('dialog', { name: 'Announcements', exact: true });
const rows = page => dialog(page).locator('li');
const status = page => dialog(page).locator('[data-project-announcements-status]');
const unread = page => rows(page).locator('button[data-project-read]');
const roundtrip = '/api/personal-state/project-announcement/read';

async function context(browser, name, width = 1440, height = 900, light = false) {
    const value = await browser.newContext({ viewport: { width, height },
        extraHTTPHeaders: { 'X-Glance-Project-Fixture': name }, timezoneId: 'America/Chicago', locale: 'en-US' });
    if (light) await value.addCookies([{ name: 'theme', value: 'daylight', url: base }]);
    await value.route(url => url.origin !== new URL(base).origin, route => route.fulfill({ body: 'External link fixture' }));
    return value;
}

async function load(ctx) {
    const page = await ctx.newPage();
    page.setDefaultTimeout(8000);
    assert.equal((await page.goto(base)).status(), 200);
    await page.locator('#page[data-enhancements-ready="true"]').waitFor();
    return page;
}

function trigger(page, mobile) {
    return mobile ? page.getByRole('checkbox', { name: /^Dashboard menu/ }) :
        page.getByRole('button', { name: /^(Switch dashboard|Application menu)/ });
}

async function openMenu(page, mobile) {
    await trigger(page, mobile).press(mobile ? 'Space' : 'Enter');
    const menu = page.locator('[data-dashboard-menu-section="actions"]').filter({ visible: true });
    await menu.waitFor();
    assert.deepEqual(await menu.locator(':scope > :nth-child(-n+2)').allTextContents().then(items => items.map(item => item.trim())),
        ['Docs', 'Announcements']);
    return menu;
}

async function open(page, mobile = false) {
    await button(await openMenu(page, mobile), /^Announcements/).press('Enter');
    await dialog(page).waitFor();
}

async function capture(page, name) {
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, name);
    if (await dialog(page).isVisible()) {
        const box = await dialog(page).boundingBox();
        const viewport = page.viewportSize();
        assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= viewport.width && box.y + box.height <= viewport.height, name);
    }
    if (target) await page.screenshot({ path: path.join(target, name + '.png'), animations: 'disabled' });
}

async function authenticate(ctx, name) {
    const response = await ctx.request.post(base + '/api/authenticate', { data: { username: name, password: 'fixture-password' } });
    assert.equal(response.status(), 200);
}

async function responsive(browser) {
    for (const [device, width, height] of [['desktop', 1440, 900], ['tablet', 820, 1024], ['mobile', 390, 844]]) {
        for (const light of [false, true]) {
            const id = device + (light ? '-light' : '-dark');
            const mobile = device !== 'desktop';
            const ctx = await context(browser, 'normal', width, height, light);
            try {
                const page = await load(ctx);
                const failures = [];
                page.on('pageerror', error => failures.push(error.message));
                const selector = mobile ? '.mobile-navigation-page-links-input' : '.dashboard-switcher';
                const menuControl = mobile ? page.getByRole('checkbox', { name: 'Dashboard menu', exact: true }) :
                    button(page, 'Switch dashboard');
                await menuControl.and(page.locator('[aria-description="Unread announcements"]')).waitFor();
                assert.equal(await dialog(page).count(), 0, 'announcement opened automatically');
                const triggerSurface = mobile ? page.locator(selector).locator('..') : page.locator(selector);
                assert.equal(await triggerSurface.locator('[data-project-announcement-dot]:visible').count(), 1);
                const menu = await openMenu(page, mobile);
                await button(menu, 'Announcements').and(menu.locator('[aria-description="Unread announcements"]')).waitFor();
                assert.equal(await menu.locator('[data-project-announcement-dot]:visible').count(), 1);
                await capture(page, id + '-menu-unread');
                await button(menu, /Announcements/).press('Enter');
                await unread(page).last().waitFor();
                assert.equal(await unread(page).count(), 2);
                assert.match(await rows(page).first().innerText(), /4:00 PM/);
                await capture(page, id + '-dialog-unread');
                await page.keyboard.press('Escape');
                await dialog(page).waitFor({ state: 'hidden' });
                await page.waitForFunction(selector => document.activeElement === document.querySelector(selector), selector);
                await open(page, mobile);
                assert.equal(await unread(page).count(), 2);
                await button(dialog(page), 'Close').click();
                await open(page, mobile);
                assert.equal(await unread(page).count(), 2);
                assert.equal(await rows(page).first().getByRole('link').getAttribute('rel'), 'noopener noreferrer');
                if (device === 'desktop' && !light) {
                    const popup = page.waitForEvent('popup');
                    await rows(page).first().getByRole('link').click();
                    const wiki = await popup;
                    await wiki.waitForLoadState();
                    assert.equal(await wiki.evaluate(() => window.opener), null);
                    await wiki.close();
                    assert.equal(await unread(page).count(), 2);
                }
                await unread(page).first().click();
                await rows(page).first().getByText('Read', { exact: true }).waitFor();
                await capture(page, id + '-dialog-mixed');
                await button(dialog(page), 'Mark all as read').click();
                await button(dialog(page), 'Mark all as read').waitFor({ state: 'hidden' });
                assert.equal(await rows(page).getByText('Read', { exact: true }).count(), 2);
                await capture(page, id + '-dialog-read');
                await button(dialog(page), 'Close').click();
                await openMenu(page, mobile);
                assert.equal(await page.locator('[data-project-announcement-dot]:visible').count(), 0);
                assert.equal(await menuControl.getAttribute('aria-description'), null);
                assert.equal(await page.locator('[data-project-announcements-open]:visible').getAttribute('aria-description'), null);
                await capture(page, id + '-menu-read');
                // Mobile remembers its toggled menu state on reload.
                await trigger(page, mobile).press(mobile ? 'Space' : 'Enter');
                await page.reload();
                await open(page, mobile);
                await rows(page).first().getByText('Read', { exact: true }).waitFor();
                assert.equal(await unread(page).count(), 0);
                assert.deepEqual(failures, []);
            } finally { await ctx.close(); }
            console.log('PASS responsive local acknowledgment', id);
        }
    }
}

async function specialStates(browser) {
    for (const name of ['empty', 'unavailable', 'maximum', 'custom-image', 'custom-text', 'hidden', 'disabled']) {
        const ctx = await context(browser, name);
        try {
            const page = await load(ctx);
            if (name === 'disabled') {
                assert.equal((await ctx.request.get(base + '/api/project-announcements')).status(), 404);
                assert.equal(await page.locator('[data-project-announcements-open], #project-announcements, [data-project-announcement-dot]').count(), 0);
            } else if (name === 'hidden') {
                assert.equal(await page.locator('.dashboard-switcher').count(), 0);
                const action = button(page.locator('.release-announcement-hidden-nav'), 'Announcements');
                await action.and(page.locator('[aria-description="Unread announcements"]')).click();
                await rows(page).last().waitFor();
                await capture(page, name);
            } else if (name.startsWith('custom-')) {
                const menu = await openMenu(page, false);
                assert.equal(await button(page, 'Application menu').getAttribute('aria-description'), 'Unread announcements');
                await button(menu, 'Announcements').and(menu.locator('[aria-description="Unread announcements"]')).waitFor();
                if (name === 'custom-text') {
                    assert.match(await trigger(page, false).innerText(), /Glance Fixture/);
                    assert.equal(await button(menu, "What's new").count(), 0);
                    assert.equal(await menu.getByRole('link', { name: 'Star on GitHub' }).count(), 0);
                } else {
                    assert.equal(await trigger(page, false).locator('img').evaluate(img => img.complete && img.naturalWidth > 0), true);
                }
                await capture(page, name);
            } else {
                await open(page);
                if (name === 'maximum') {
                    await rows(page).last().waitFor();
                    assert.equal(await rows(page).count(), 20);
                    const scroll = dialog(page).locator('.release-announcement-content');
                    assert.equal(await scroll.evaluate(node => node.scrollHeight > node.clientHeight), true);
                    await capture(page, name);
                } else {
                    await status(page).filter({ hasText: name === 'empty' ? 'No announcements to display.' : 'temporarily unavailable' }).waitFor();
                    await capture(page, name);
                }
            }
        } finally { await ctx.close(); }
        console.log('PASS scenario', name);
    }
}

async function liveUpdates(browser) {
    const live = await context(browser, 'live');
    try {
        await authenticate(live, 'alice');
        const page = await load(live);
        const navigate = page.url();
        await open(page);
        await unread(page).last().waitFor();
        const pending = Promise.withResolvers();
        const release = Promise.withResolvers();
        await page.route('**' + roundtrip, async route => {
            if (route.request().method() === 'POST') {
                pending.resolve(route.request().postDataJSON());
                await release.promise;
            }
            await route.continue();
        });
        try {
            await button(dialog(page), 'Mark all as read').click();
            assert.deepEqual(await pending.promise, ['2026-12-03-welcome', 'maintenance-window']);
            assert.equal((await live.request.post(base + '/fixture-project/arrival')).status(), 204);
        } finally {
            release.resolve();
        }
        await rows(page).first().getByRole('button', { name: /Live news arrival/ }).waitFor();
        assert.equal(await unread(page).count(), 1);
        assert.equal(page.url(), navigate);
        assert.equal((await live.request.post(base + '/fixture-project/rename')).status(), 204);
        await rows(page).first().getByText('Updated welcome title').waitFor();
        assert.equal(await unread(page).count(), 0);
        assert.equal((await live.request.post(base + '/fixture-project/withdraw')).status(), 204);
        await status(page).filter({ hasText: 'No announcements to display.' }).waitFor();
        await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })));
        assert.equal((await live.request.post(base + '/fixture-project/arrival')).status(), 204);
        await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })));
        await rows(page).first().getByRole('button', { name: /Live news arrival/ }).waitFor();
        assert.equal(page.url(), navigate);
        console.log('PASS SSE arrival, changed title, withdrawal and retained read state without reload');

        const fallback = await live.newPage();
        await fallback.addInitScript(() => { delete window.EventSource; });
        await fallback.clock.install();
        assert.equal((await fallback.goto(base)).status(), 200);
        assert.equal(await fallback.evaluate(() => typeof EventSource), 'undefined');
        await open(fallback);
        await rows(fallback).first().getByText('Live news arrival').waitFor();
        assert.equal((await live.request.post(base + '/fixture-project/withdraw')).status(), 204);
        await fallback.clock.fastForward(60_000);
        await status(fallback).filter({ hasText: 'No announcements to display.' }).waitFor();
        assert.equal(await fallback.locator('[data-project-announcement-dot]:visible').count(), 0);
        assert.equal(fallback.url(), navigate);
        console.log('PASS visible-page reconciliation and indicator cleanup without EventSource');
    } finally { await live.close(); }
}

async function serverStorage(browser) {
    const alice = await context(browser, 'authenticated');
    const aliceAgain = await context(browser, 'authenticated');
    const bob = await context(browser, 'authenticated');
    try {
        await authenticate(alice, 'alice');
        await authenticate(aliceAgain, 'alice');
        await authenticate(bob, 'bob');
        await bob.route('**' + roundtrip, route => route.fulfill({ status: 503 }));
        const unavailable = await load(bob);
        await open(unavailable);
        await dialog(unavailable).getByText('Read status could not be loaded.').waitFor();
        assert.equal(await unread(unavailable).count(), 0);
        assert.equal(await unavailable.locator('[data-project-announcement-dot]:visible').count(), 0);
        await unavailable.close();
        await bob.unrouteAll({ behavior: 'wait' });
        const page = await load(alice);
        await open(page);
        await unread(page).last().waitFor();
        await page.route('**' + roundtrip, route => route.request().method() === 'POST' ?
            route.fulfill({ status: 503 }) : route.continue());
        await unread(page).first().click();
        await dialog(page).getByText('Read status could not be saved. Try again.').waitFor();
        assert.equal(await unread(page).count(), 2);
        await capture(page, 'save-failure');
        await page.unrouteAll({ behavior: 'wait' });
        const other = await load(aliceAgain);
        await open(other);
        await unread(other).last().waitFor();
        const successfulWrite = candidate => candidate.waitForResponse(response =>
            response.url().endsWith(roundtrip) && response.request().method() === 'POST' && response.status() === 204);
        await Promise.all([successfulWrite(page), successfulWrite(other), unread(page).first().click(), unread(other).last().click()]);
        await page.bringToFront();
        await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
        await button(dialog(page), 'Mark all as read').waitFor({ state: 'hidden' });
        const fresh = await load(aliceAgain);
        await open(fresh);
        await rows(fresh).last().getByText('Read', { exact: true }).waitFor();
        assert.equal(await unread(fresh).count(), 0);
        const separate = await load(bob);
        await open(separate);
        await unread(separate).last().waitFor();
        assert.equal(await unread(separate).count(), 2);
        await bob.clearCookies();
        await button(dialog(separate), 'Mark all as read').click();
        await dialog(separate).waitFor({ state: 'hidden' });
        assert.equal(await separate.locator('[data-project-announcements-open]:visible').count(), 0);
        console.log('PASS server-only state, independent identities, concurrent contexts, persistence failure and expired session');
    } finally { await Promise.all([alice.close(), aliceAgain.close(), bob.close()]); }
    const guest = await context(browser, 'authenticated');
    try {
        assert.equal((await guest.request.post(base + '/api/auth/guest', { maxRedirects: 0 })).status(), 303);
        const page = await load(guest);
        assert.equal((await guest.request.get(base + '/api/project-announcements')).status(), 404);
        assert.equal(await page.locator('[data-project-announcements-open], #project-announcements, [data-project-announcement-dot]').count(), 0);
        console.log('PASS guest isolation');
    } finally { await guest.close(); }
}

async function restrictedBrowserStorage(browser) {
    const ctx = await context(browser, 'normal');
    try {
        await ctx.addInitScript(() => {
            Object.defineProperty(window, 'indexedDB', { get() { throw new Error('Storage blocked by fixture'); } });
        });
        const page = await load(ctx);
        await open(page);
        await dialog(page).getByText('Read status could not be loaded.').waitFor();
        assert.equal(await unread(page).count(), 0);
        assert.equal(await rows(page).getByText('Read status unavailable', { exact: true }).count(), 2);
        console.log('PASS blocked browser storage and unavailable server reads');
    } finally { await ctx.close(); }
}

async function releaseCoexistence(browser) {
    const ctx = await context(browser, 'formal');
    const requested = Promise.withResolvers();
    const allow = Promise.withResolvers();
    try {
        await authenticate(ctx, 'alice');
        await ctx.route('**/api/personal-state/release-announcement/installed', async route => {
            requested.resolve();
            await allow.promise;
            await route.continue();
        });
        const page = await load(ctx);
        await requested.promise;
        await open(page);
        const read = page.waitForResponse(response => response.url().endsWith('/api/personal-state/release-announcement/installed'));
        allow.resolve();
        await read;
        assert.equal(await page.getByRole('dialog', { name: "What's new", exact: true }).count(), 0);
        await button(dialog(page), 'Close').click();
        const release = page.getByRole('dialog', { name: "What's new", exact: true });
        await release.getByText('Formal release fixture notes.').waitFor();
        assert.equal(await page.locator('dialog[open]').count(), 1);
        await button(release, 'Close').click();
        console.log('PASS delayed automatic release notes and manually opened project dialog coexist');
    } finally {
        allow.resolve();
        await ctx.close();
    }
}

async function main() {
    if (target) await fs.mkdir(target, { recursive: true });
    const browser = await chromium.launch({ executablePath: process.env.GLANCE_VISUAL_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox'] });
    try {
        await responsive(browser);
        await specialStates(browser);
        await liveUpdates(browser);
        await serverStorage(browser);
        await restrictedBrowserStorage(browser);
        await releaseCoexistence(browser);
    } finally { await browser.close(); }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
