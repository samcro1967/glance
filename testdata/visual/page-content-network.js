// Exercise real browser Fetch + HTTP body streaming against the canonical
// Glance test instance. Only the selected page-content response is shaped;
// the shell, CSP, JavaScript, CSS and widget HTML come from the test runtime.
'use strict';

const assert = require('node:assert/strict');
const http = require('node:http');
const { randomBytes } = require('node:crypto');
const { gzipSync } = require('node:zlib');

const TARGET = '/api/pages/layout-composition/content/';
const HOP_HEADERS = new Set(['connection', 'keep-alive', 'transfer-encoding', 'upgrade', 'proxy-connection']);
const cleanHeaders = headers => Object.fromEntries(Object.entries(headers).filter(([key]) => !HOP_HEADERS.has(key)));

async function runPageContentNetworkChecks(browser, baseURL) {
    const base = new URL(baseURL);
    assert.equal(base.protocol, 'http:', 'Network test requires the canonical local HTTP test runtime');
    assert.ok(['127.0.0.1', 'localhost'].includes(base.hostname), 'Network test must not target production');
    let mode = 'slow', attempts = 0, cancelled = false, expectedBytes = 0, fragmentTarget = '';

    const proxy = http.createServer((req, res) => {
        const target = new URL(req.url, base);
        if (target.origin !== base.origin) { res.writeHead(400); res.end(); return; }
        const scenario = mode;
        const selected = target.pathname === TARGET ||
            (scenario === 'fragments' && target.pathname === fragmentTarget);
        const attempt = selected ? ++attempts : 0;
        let timer;
        const upstream = http.request(target, {
            method: req.method,
            headers: { ...cleanHeaders(req.headers), host: base.host, 'accept-encoding': 'identity' },
            agent: false,
        }, incoming => {
            incoming.on('error', () => res.destroy());
            if (!selected || incoming.statusCode !== 200 || scenario === 'normal') {
                res.writeHead(incoming.statusCode, cleanHeaders(incoming.headers));
                incoming.pipe(res);
                return;
            }
            const chunks = [];
            incoming.on('data', chunk => chunks.push(chunk));
            incoming.on('end', () => {
                if (res.destroyed) return;
                let body = Buffer.concat(chunks);
                if (scenario === 'slow') {
                    const padding = Buffer.from('<!--' + randomBytes(1294968).toString('hex') + '-->');
                    body = Buffer.concat([body, padding]);
                }
                expectedBytes = body.length;
                const compressed = gzipSync(body);
                const sendHeaders = () => {
                    if (res.destroyed) return;
                    const headers = cleanHeaders(incoming.headers);
                    res.writeHead(200, { ...headers, 'cache-control': 'no-store', 'content-encoding': 'gzip', 'content-length': compressed.length });
                    if (scenario === 'interrupted' && attempt === 1) {
                        res.write(compressed.subarray(0, Math.max(1, Math.floor(compressed.length / 4))));
                        timer = setTimeout(() => res.destroy(), 300);
                    } else if (scenario === 'slow') {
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
                    } else if (scenario === 'navigation') {
                        res.write(compressed.subarray(0, 1));
                    } else res.end(compressed);
                };
                if (scenario === 'headers' || scenario === 'fragments') timer = setTimeout(sendHeaders, 6000);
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
        page.on('pageerror', error => errors.push(error.message));
        const start = async scenario => {
            mode = scenario;
            attempts = 0;
            const response = page.waitForResponse(r => new URL(r.url()).pathname === TARGET && r.status() === 200);
            await page.goto(`${origin}/layout-composition`, { waitUntil: 'domcontentloaded' });
            return response;
        };
        const ready = async () => {
            await page.locator('#page[data-enhancements-ready="true"]').waitFor({ timeout: 45000 });
            assert.equal(await page.locator('.page-load-error').isVisible(), false);
            assert.ok(await page.locator('#page-content [data-widget-id]').count());
            return page.evaluate(path => {
                const entry = performance.getEntriesByName(location.origin + path).at(-1);
                return { headersMS: entry.responseStart - entry.startTime,
                    bodyMS: entry.responseEnd - entry.responseStart,
                    encodedBytes: entry.encodedBodySize, decodedBytes: entry.decodedBodySize,
                    readyMS: performance.now() };
            }, TARGET);
        };

        await start('slow');
        await page.waitForTimeout(6000);
        assert.equal(await page.locator('.page-loading-container').isVisible(), true);
        const slow = await ready();
        assert.ok(slow.bodyMS >= 30000, `Expected >30 seconds of real body delivery: ${JSON.stringify(slow)}`);
        assert.equal(slow.decodedBytes, expectedBytes);
        assert.ok(slow.encodedBytes > 0 && slow.encodedBytes < slow.decodedBytes);
        assert.equal(attempts, 1);
        console.log(`PASS slow compressed page-content download ${JSON.stringify(slow)}`);

        await start('headers');
        const headers = await ready();
        assert.ok(headers.headersMS >= 5000);
        assert.equal(attempts, 1);
        console.log(`PASS delayed page-content headers ${JSON.stringify(headers)}`);

        await start('interrupted');
        await ready();
        assert.equal(attempts, 2);
        console.log('PASS interrupted page-content automatic recovery');

        await start('navigation');
        await page.goto(`${origin}/feeds-content`, { waitUntil: 'domcontentloaded' });
        await page.locator('#page[data-enhancements-ready="true"]').waitFor({ timeout: 10000 });
        // Give the proxy time to observe cancellation without slowing the suite.
        for (let i = 0; i < 20 && !cancelled; i++) await page.waitForTimeout(50);
        assert.equal(cancelled, true);
        assert.equal(attempts, 1);
        assert.deepEqual(errors, []);
        console.log('PASS page-content cancellation on navigation');

        // Qualification of the page-scoped delivery protocol, before the
        // production page loader consumes it. The first fragment is delayed
        // independently of its siblings and the page layout.
        mode = 'normal';
        await start('normal');
        await ready();
        const layoutPath = '/api/pages/layout-composition/layout/';
        const inventory = await page.evaluate(async path => {
            const started = performance.now();
            const response = await fetch(path);
            if (!response.ok) throw new Error(`Layout HTTP ${response.status}`);
            const html = await response.text();
            const template = document.createElement('template');
            template.innerHTML = html;
            const ids = [...template.content.querySelectorAll('[data-page-widget-slot]')]
                .map(slot => slot.dataset.pageWidgetSlot);
            return { ids, layoutMS: performance.now() - started,
                layoutBytes: new TextEncoder().encode(html).length };
        }, layoutPath);
        assert.ok(inventory.ids.length > 1);
        assert.equal(new Set(inventory.ids).size, inventory.ids.length);
        const paths = inventory.ids.map(id => `/api/pages/layout-composition/widgets/${id}/content/`);
        fragmentTarget = paths[0];
        mode = 'fragments';
        const fragments = await page.evaluate(async urls => {
            const started = performance.now();
            return Promise.all(urls.map(async url => {
                const response = await fetch(url);
                if (!response.ok) throw new Error(`Fragment HTTP ${response.status}`);
                const html = await response.text();
                const timing = performance.getEntriesByName(location.origin + url).at(-1);
                return { url, completeMS: performance.now() - started,
                    decodedBytes: new TextEncoder().encode(html).length,
                    encodedBytes: timing?.encodedBodySize ?? 0 };
            }));
        }, paths);
        const firstSibling = Math.min(...fragments.slice(1).map(item => item.completeMS));
        assert.ok(fragments[0].completeMS >= 5000, 'Selected fragment was not delayed');
        assert.ok(firstSibling < fragments[0].completeMS, 'An unrelated fragment did not complete independently');
        console.log(`PASS independent page-fragment protocol ${JSON.stringify({
            slots: inventory.ids.length,
            layoutMS: inventory.layoutMS,
            layoutBytes: inventory.layoutBytes,
            firstSiblingMS: firstSibling,
            delayedFragmentMS: fragments[0].completeMS,
            totalDecodedBytes: inventory.layoutBytes + fragments.reduce((total, item) => total + item.decodedBytes, 0),
            largestFragments: [...fragments].sort((a, b) => b.decodedBytes - a.decodedBytes).slice(0, 5),
        })}`);

    } finally {
        await context.close();
        proxy.closeAllConnections();
        await new Promise(resolve => proxy.close(resolve));
    }
}

module.exports = { runPageContentNetworkChecks };
