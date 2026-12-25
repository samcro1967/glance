// Exercise real browser Fetch + HTTP body streaming against the canonical
// Glance test instance. Only the selected page-content response is shaped;
// the shell, CSP, JavaScript, CSS and widget HTML come from the test runtime.
'use strict';

const assert = require('node:assert/strict');
const http = require('node:http');
const { randomBytes } = require('node:crypto');
const { gzipSync } = require('node:zlib');

const LAYOUT = '/api/pages/layout-composition/layout/';
const LEGACY = '/api/pages/layout-composition/content/';
const FRAGMENT = /^\/api\/pages\/layout-composition\/widgets\/\d+\/content\/$/;
const HOP_HEADERS = new Set(['connection', 'keep-alive', 'transfer-encoding', 'upgrade', 'proxy-connection']);
const cleanHeaders = headers => Object.fromEntries(Object.entries(headers).filter(([key]) => !HOP_HEADERS.has(key)));

async function runPageContentNetworkChecks(browser, baseURL) {
    const base = new URL(baseURL);
    assert.equal(base.protocol, 'http:', 'Network test requires the canonical local HTTP test runtime');
    assert.ok(['127.0.0.1', 'localhost'].includes(base.hostname), 'Network test must not target production');
    let mode = 'slow', attempts = 0, cancelled = false, expectedBytes = 0, fragmentTarget = '';
    let activeFragments = 0, peakFragments = 0;

    const proxy = http.createServer((req, res) => {
        const target = new URL(req.url, base);
        if (target.pathname === '/__glance-lazy-image-test') {
            const pixel = Buffer.from('R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7', 'base64');
            res.writeHead(200, { 'content-type': 'image/gif', 'cache-control': 'no-store' });
            res.end(pixel);
            return;
        }
        if (target.origin !== base.origin) { res.writeHead(400); res.end(); return; }
        const scenario = mode;
        const isFragment = FRAGMENT.test(target.pathname);
        if (isFragment && !fragmentTarget) fragmentTarget = target.pathname;
        const selected = scenario === 'headers'
            ? target.pathname === LAYOUT : target.pathname === fragmentTarget;
        const attempt = selected ? ++attempts : 0;
        const content = isFragment || target.pathname === LAYOUT || target.pathname === LEGACY;
        if (isFragment) {
            activeFragments++;
            peakFragments = Math.max(peakFragments, activeFragments);
            res.once('close', () => { activeFragments--; });
        }
        if (selected && scenario === 'failure' && attempt === 1) {
            res.writeHead(503, { 'content-type': 'text/plain' });
            res.end('PRIVATE_ERROR_BODY_MUST_NOT_RENDER');
            return;
        }
        let timer;
        const upstream = http.request({
            protocol: "http:",
            hostname: base.hostname,
            port: base.port || 80,
            path: target.pathname + target.search,
            method: req.method,
            headers: { ...cleanHeaders(req.headers), host: base.host, 'accept-encoding': 'identity' },
            agent: false,
        }, incoming => {
            incoming.on('error', () => res.destroy());
            if (!content || incoming.statusCode !== 200) {
                res.writeHead(incoming.statusCode, cleanHeaders(incoming.headers));
                incoming.pipe(res);
                return;
            }
            const chunks = [];
            incoming.on('data', chunk => chunks.push(chunk));
            incoming.on('end', () => {
                if (res.destroyed) return;
                let body = Buffer.concat(chunks);
                if (selected && scenario === 'slow') {
                    const padding = Buffer.from('<!--' + randomBytes(1294968).toString('hex') + '-->');
                    body = Buffer.concat([body, padding]);
                }
                if (selected) expectedBytes = body.length;
                const compressed = gzipSync(body);
                const sendHeaders = () => {
                    if (res.destroyed) return;
                    const headers = cleanHeaders(incoming.headers);
                    res.writeHead(200, { ...headers, 'cache-control': 'no-store', 'content-encoding': 'gzip', 'content-length': compressed.length });
                    if (selected && scenario === 'interrupted' && attempt === 1) {
                        res.write(compressed.subarray(0, Math.max(1, Math.floor(compressed.length / 4))));
                        timer = setTimeout(() => res.destroy(), 300);
                    } else if (selected && scenario === 'slow') {
                        let index = 0;
                        const sendChunk = () => {
                            if (res.destroyed) return;
                            const start = Math.floor(compressed.length * index / 34);
                            const end = Math.floor(compressed.length * ++index / 34);
                            res.write(compressed.subarray(start, end));
                            if (index === 34) res.end();
                            else timer = setTimeout(sendChunk, 1000);
                        };
                        sendChunk();
                    } else if (selected && scenario === 'navigation') {
                        res.write(compressed.subarray(0, 1));
                    } else res.end(compressed);
                };
                if (selected && scenario === 'headers') timer = setTimeout(sendHeaders, 6000);
                else sendHeaders();
            });
        });
        upstream.on('error', () => { if (!res.destroyed) res.destroy(); });
        res.on('close', () => {
            if (selected && scenario === 'navigation' && !res.writableFinished) cancelled = true;
            clearTimeout(timer);
            upstream.destroy();
        });
        req.pipe(upstream);
    });

    await new Promise(resolve => proxy.listen(0, '127.0.0.1', resolve));
    const origin = `http://127.0.0.1:${proxy.address().port}`;
    const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } });
    try {
        const page = await context.newPage();
        const errors = [];
        let lazyImageRequests = 0;
        page.on('request', request => {
            if (new URL(request.url()).pathname === '/__glance-lazy-image-test') lazyImageRequests++;
        });
        page.on('pageerror', error => errors.push(error.message));
        const start = async scenario => {
            mode = scenario;
            attempts = 0;
            fragmentTarget = '';
            peakFragments = 0;
            const response = page.waitForResponse(r => {
                const path = new URL(r.url()).pathname;
                return path === (scenario === 'headers' ? LAYOUT : fragmentTarget)
                    && r.status() === (scenario === 'failure' ? 503 : 200);
            });
            await page.goto(`${origin}/layout-composition`, { waitUntil: 'domcontentloaded' });
            return response;
        };
        const ready = async () => {
            await page.locator('#page[data-enhancements-ready="true"]').waitFor({ timeout: 45000 });
            assert.equal(await page.locator('.page-load-error').isVisible(), false);
            assert.ok(await page.locator('#page-content [data-widget-id]').count());
            if (mode !== 'failure') assert.equal(await page.locator('[data-page-widget-slot]').count(), 0);
            return page.evaluate(path => {
                const entry = performance.getEntriesByName(location.origin + path).at(-1);
                return { headersMS: entry.responseStart - entry.startTime,
                    bodyMS: entry.responseEnd - entry.responseStart,
                    encodedBytes: entry.encodedBodySize, decodedBytes: entry.decodedBodySize,
                    renderMS: entry.serverTiming.find(timing => timing.name === 'render')?.duration,
                    readyMS: performance.now() };
            }, mode === 'headers' ? LAYOUT : fragmentTarget);
        };
        const siblingVisible = async () => {
            await page.locator('#page-content .widget:visible').first().waitFor({ timeout: 10000 });
            return page.evaluate(() => performance.now());
        };

        await start('slow');
        const firstVisibleMS = await siblingVisible();
        const slowID = fragmentTarget.split('/').at(-3);
        const slowSlot = page.locator(`[data-page-widget-slot="${slowID}"]`);
        assert.equal(await slowSlot.getAttribute('aria-busy'), 'true');
        assert.equal(await page.locator('.page-loading-container').isVisible(), false);
        assert.equal(await page.locator('#page').getAttribute('data-enhancements-ready'), null);
        const group = page.locator('.visual-fixture-group');
        const secondTab = group.locator('[role="tab"]').nth(1);
        await secondTab.click({ timeout: 10000 });
        assert.equal(await secondTab.getAttribute('aria-selected'), 'true');
        assert.equal(await slowSlot.getAttribute('aria-busy'), 'true');
        const slow = await ready();
        assert.ok(slow.bodyMS >= 30000, `Expected >30 seconds of real body delivery: ${JSON.stringify(slow)}`);
        assert.equal(slow.decodedBytes, expectedBytes);
        assert.ok(slow.encodedBytes > 0 && slow.encodedBytes < slow.decodedBytes);
        assert.equal(attempts, 1);
        assert.ok(peakFragments <= 4, `Exceeded four fragment requests: ${peakFragments}`);
        console.log(`PASS progressive slow widget download and early interaction ${JSON.stringify({ ...slow, firstVisibleMS, peakFragments })}`);

        await start('headers');
        const headers = await ready();
        assert.ok(headers.headersMS >= 5000);
        assert.equal(attempts, 1);
        console.log(`PASS delayed page-layout headers ${JSON.stringify(headers)}`);

        await start('interrupted');
        await ready();
        assert.equal(attempts, 2);
        console.log('PASS interrupted widget-content automatic recovery');

        await start('failure');
        await ready();
        const failedSlot = page.locator(`[data-page-widget-slot="${fragmentTarget.split('/').at(-3)}"]`);
        assert.equal(await failedSlot.getAttribute('aria-busy'), 'false');
        assert.equal(await failedSlot.getByRole('button', { name: 'Retry' }).isVisible(), true);
        assert.equal(await page.locator('#page-content').innerText().then(text => text.includes('PRIVATE_ERROR_BODY_MUST_NOT_RENDER')), false);
        assert.equal(attempts, 1, 'HTTP failures must not be retried automatically');
        await failedSlot.getByRole('button', { name: 'Retry' }).click();
        await failedSlot.waitFor({ state: 'detached' });
        assert.equal(attempts, 2);
        console.log('PASS widget failure isolation and manual recovery');

        await start('navigation');
        await page.goto(`${origin}/feeds-content`, { waitUntil: 'domcontentloaded' });
        await page.locator('#page[data-enhancements-ready="true"]').waitFor({ timeout: 10000 });
        for (let i = 0; i < 20 && !cancelled; i++) await page.waitForTimeout(50);
        assert.equal(cancelled, true);
        assert.equal(attempts, 1);
        assert.deepEqual(errors, []);
        console.log('PASS progressive request cancellation on navigation');

        await start('normal');
        await ready();
        const hiddenImage = page.locator('.visual-lazy-image-fixture img');
        await hiddenImage.waitFor({ state: 'attached' });
        assert.equal(await hiddenImage.getAttribute('loading'), 'lazy');
        assert.equal(await hiddenImage.getAttribute('fetchpriority'), 'low');
        assert.equal(lazyImageRequests, 0, 'Hidden fixture must not compete with page HTML');
        await page.locator('.visual-lazy-image-fixture').evaluate(element => { element.hidden = false; });
        await hiddenImage.scrollIntoViewIfNeeded();
        await page.waitForFunction(() => {
            const image = document.querySelector('.visual-lazy-image-fixture img');
            return image?.complete && image.naturalWidth === 1;
        });
        assert.equal(lazyImageRequests, 1);
        console.log('PASS hidden widget image defers network request until visible');
        const metrics = await page.evaluate(async ({ layout, legacy }) => {
            const entries = performance.getEntriesByType('resource').filter(entry => {
                const path = new URL(entry.name).pathname;
                return path === layout || /^\/api\/pages\/layout-composition\/widgets\/\d+\/content\/$/.test(path);
            });
            const progressive = entries.map(entry => ({
                url: new URL(entry.name).pathname,
                headersMS: entry.responseStart - entry.startTime,
                bodyMS: entry.responseEnd - entry.responseStart,
                decodedBytes: entry.decodedBodySize,
                encodedBytes: entry.encodedBodySize,
                completeMS: entry.responseEnd,
                renderMS: entry.serverTiming.find(timing => timing.name === 'render')?.duration,
            }));
            const response = await fetch(legacy);
            if (!response.ok) throw new Error(`Legacy HTTP ${response.status}`);
            await response.text();
            const baseline = performance.getEntriesByName(location.origin + legacy).at(-1);
            return {
                progressive,
                legacy: { headersMS: baseline.responseStart - baseline.startTime,
                    bodyMS: baseline.responseEnd - baseline.responseStart,
                    decodedBytes: baseline.decodedBodySize, encodedBytes: baseline.encodedBodySize,
                    renderMS: baseline.serverTiming.find(timing => timing.name === 'render')?.duration },
            };
        }, { layout: LAYOUT, legacy: LEGACY });
        assert.ok(metrics.progressive.length > 2);
        assert.ok(peakFragments <= 4);
        console.log(`PASS progressive normal-load transfer metrics ${JSON.stringify({
            requests: metrics.progressive.length,
            decodedBytes: metrics.progressive.reduce((total, item) => total + item.decodedBytes, 0),
            encodedBytes: metrics.progressive.reduce((total, item) => total + item.encodedBytes, 0),
            renderMS: metrics.progressive.reduce((total, item) => total + (item.renderMS ?? 0), 0),
            largestFragments: metrics.progressive.sort((a,b) => b.decodedBytes - a.decodedBytes).slice(0,5),
            legacy: metrics.legacy,
        })}`);

    } finally {
        await context.close();
        proxy.closeAllConnections();
        await new Promise(resolve => proxy.close(resolve));
    }
}

module.exports = { runPageContentNetworkChecks };
