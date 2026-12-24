import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import test from 'node:test';
import { createServer } from 'node:http';
import { gzipSync } from 'node:zlib';

const source = await fs.readFile('internal/glance/static/js/content-fetch.js', 'utf8');
const { fetchHTMLContent } = await import(`data:text/javascript;base64,${Buffer.from(source).toString('base64')}`);

async function withServer(handler, run) {
    const server = createServer(handler);
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    try {
        await run(`http://127.0.0.1:${server.address().port}/`);
    } finally {
        server.closeAllConnections();
        await new Promise(resolve => server.close(resolve));
    }
}

function stream(res, chunks, delay) {
    let timer;
    res.once('close', () => clearTimeout(timer));
    const next = () => {
        if (res.destroyed) return;
        if (!chunks.length) return res.end();
        res.write(chunks.shift());
        timer = setTimeout(next, delay);
    };
    next();
}

test('normal compressed large HTML preserves UTF-8 exactly', async () => {
    const html = '⚽ café 東京'.repeat(220000);
    const encoded = gzipSync(html);
    await withServer((req, res) => {
        res.writeHead(200, { 'Content-Encoding': 'gzip', 'Content-Length': encoded.length });
        res.end(encoded);
    }, async url => {
        assert.equal(await fetchHTMLContent(url), html);
    });
});

test('active body progress extends the inactivity deadline beyond the original headers deadline', async () => {
    const bytes = Buffer.from('A⚽B');
    await withServer((req, res) => {
        res.writeHead(200);
        stream(res, [...bytes].map(byte => Buffer.from([byte])), 80);
    }, async url => {
        assert.equal(await fetchHTMLContent(url, { headersTimeoutMS: 250, bodyIdleTimeoutMS: 250, overallTimeoutMS: 3000 }), 'A⚽B');
    });
});

test('delayed headers time out independently and are not retried', async () => {
    let requests = 0;
    await withServer((req, res) => { requests++; }, async url => {
        await assert.rejects(fetchHTMLContent(url, { headersTimeoutMS: 100 }), { name: 'TimeoutError', message: /headers/ });
        assert.equal(requests, 1);
    });
});

test('stalled body times out independently and is not retried', async () => {
    let requests = 0;
    await withServer((req, res) => {
        requests++;
        res.writeHead(200);
        res.write('partial');
    }, async url => {
        await assert.rejects(fetchHTMLContent(url, { bodyIdleTimeoutMS: 100 }), { name: 'TimeoutError', message: /body inactivity/ });
        assert.equal(requests, 1);
    });
});

test('overall deadline bounds a continuously progressing response', async () => {
    await withServer((req, res) => {
        res.writeHead(200);
        stream(res, Array(100).fill('a'), 50);
    }, async url => {
        await assert.rejects(fetchHTMLContent(url, { bodyIdleTimeoutMS: 300, overallTimeoutMS: 400 }), { name: 'TimeoutError', message: /overall deadline/ });
    });
});

test('network failures before headers retry once', async () => {
    let requests = 0;
    const events = [];
    await withServer((req, res) => {
        if (++requests === 1) return req.socket.destroy();
        res.end('recovered');
    }, async url => {
        assert.equal(await fetchHTMLContent(url, { retryDelayMS: 10, report: event => events.push(event) }), 'recovered');
        assert.equal(requests, 2);
        assert.deepEqual(events, ['start', 'retry', 'start', 'response', 'complete']);
    });
});

test('interrupted body is discarded and a single retry returns only the complete replacement', async () => {
    let requests = 0;
    await withServer((req, res) => {
        if (++requests === 1) {
            res.writeHead(200, { 'Content-Length': 1000 });
            res.write('partial');
            const timer = setTimeout(() => res.destroy(), 50);
            res.once('close', () => clearTimeout(timer));
        } else res.end('complete');
    }, async url => {
        assert.equal(await fetchHTMLContent(url, { retryDelayMS: 10 }), 'complete');
        assert.equal(requests, 2);
    });
});

test('repeated transport failures are bounded to two attempts', async () => {
    let requests = 0;
    await withServer((req) => { requests++; req.socket.destroy(); }, async url => {
        await assert.rejects(fetchHTMLContent(url, { retryDelayMS: 10 }), /transport failed/);
        assert.equal(requests, 2);
    });
});

for (const status of [401, 403, 404, 500]) {
    test(`HTTP ${status} does not retry or return an error body`, async () => {
        let requests = 0;
        await withServer((req, res) => { requests++; res.writeHead(status); res.end('not content'); }, async url => {
            await assert.rejects(fetchHTMLContent(url), { message: new RegExp(`HTTP ${status}`), status });
            assert.equal(requests, 1);
        });
    });
}

test('external cancellation during body consumption does not retry', async () => {
    const controller = new AbortController();
    let requests = 0;
    await withServer((req, res) => {
        requests++;
        res.writeHead(200);
        res.write('partial');
    }, async url => {
        const work = fetchHTMLContent(url, { signal: controller.signal, report: event => {
            if (event === 'response') controller.abort();
        } });
        await assert.rejects(work, { name: 'AbortError' });
        assert.equal(requests, 1);
    });
});

test('external cancellation during retry backoff prevents the next request', async () => {
    const controller = new AbortController();
    let requests = 0;
    await withServer(req => { requests++; req.socket.destroy(); }, async url => {
        const work = fetchHTMLContent(url, { signal: controller.signal, report: event => {
            if (event === 'retry') controller.abort();
        } });
        await assert.rejects(work, { name: 'AbortError' });
        assert.equal(requests, 1);
    });
});
