const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');

const scenarios = {
    'editor-global': 'Global settings',
    'editor-desktop': 'Pages',
    'editor-mobile': 'Responsive layouts',
    'editor-nested': 'Widgets',
    'desktop-multi-file-review': 'Editing workflows',
    'mobile-multi-file-review': 'Editing workflows',
    'widget-library-narrow': 'Creation forms',
    'widget-library': 'Creation forms',
    'review-staged-change': 'Editing workflows',
    'mobile-empty-footer': 'Global settings',
    'mobile-status-bar': 'Widgets',
    'editor-widget': 'Widgets',
    'desktop-structured-creation': 'Creation forms',
    'page-management': 'Pages',
    'dashboard-management': 'Dashboards',
    'mobile-bookmark-item': 'Widgets',
    'desktop-bookmark-item': 'Widgets',
    'mobile-include-review': 'Files and includes',
    'desktop-include-review': 'Files and includes',
    'inspector-read-only': 'Restrictions and errors',
    'include-rejected': 'Restrictions and errors',
    "root-include-create": "Files and includes",
    "root-include-attach": "Files and includes",
    "root-include-replace": "Files and includes",
    "root-include-detach-review": "Files and includes",
    "apply-unresolved": "Restrictions and errors",
    "revision-conflict": "Restrictions and errors",
    'shared-template-references': 'Files and includes',
};

const e = value => String(value).replace(/[&<>"']/g, character =>
    ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[character]);


async function verifyCaptures(output, captures) {
    const used = new Set();
    for (const item of captures) {
        assert.ok(item.files.length, item.id + ': no screenshot files');
        for (const file of item.files) {
            assert.match(file, /^[a-z0-9-]+\/[a-z0-9-]+\.png$/);
            assert.ok(!used.has(file), 'Repeated screenshot path: ' + file);
            used.add(file);
            const data = await fs.readFile(path.join(output, file));
            assert.equal(data.subarray(0, 8).toString('hex'), '89504e470d0a1a0a', 'Invalid PNG: ' + file);
            assert.equal(data.subarray(12, 16).toString(), 'IHDR', 'PNG has no image header: ' + file);
            assert.equal(data.readUInt32BE(16), item.viewport.width, file + ': viewport width');
            assert.equal(data.readUInt32BE(20), item.viewport.height, file + ': viewport height');
        }
    }
}

function gallery(output, revision) {
    const expected = new Map();
    const captures = [];
    const attempted = new Set();
    const excluded = new Map();
    if (!/^[0-9a-f]{40}$/.test(revision ?? '')) throw new Error('Gallery requires a full source revision');
    for (const [id, section] of Object.entries(scenarios)) expected.set(id, { id, section });
    const expect = (id, section) => {
        assert.match(id, /^[a-z0-9-]+$/);
        assert.ok(!expected.has(id), 'Duplicate capture: ' + id);
        expected.set(id, { id, section });
    };

    async function capture(page, id, metadata = {}) {
        if (attempted.has(id)) throw new Error('Duplicate capture: ' + id);
        attempted.add(id);
        const item = expected.get(id) ?? { id, section: 'Failure diagnostics' };
        const theme = await page.locator('meta[name="color-scheme"]').getAttribute('content');
        const viewport = page.viewportSize() ?? await page.evaluate(() => ({ width: innerWidth, height: innerHeight }));
        const main = page.locator('[data-inspector-content]');
        const dialog = main.locator('dialog[open]');
        const settings = main.locator('[data-inspector-properties]').locator('..');
        const focus = await dialog.count()
            ? dialog.locator('.inspector-dialog-body, .inspector-library-list').or(dialog.locator(':scope:not(:has(.inspector-dialog-body, .inspector-library-list))'))
            : settings;
        const context = (await page.locator('#inspector-selection').textContent() ?? '').trim();
        const findings = await page.evaluate(() => {
            const visible = element => element.checkVisibility() && element.getClientRects().length > 0;
            const scope = document.querySelector('dialog[open]') ?? document.querySelector('[data-inspector-content]');
            const controls = [...scope.querySelectorAll('button, input, select, textarea, summary, a[href], [role="separator"], [data-tree-toggle]')]
                .filter(el => visible(el) && !el.disabled);
            const small = controls.filter(el => {
                const { width, height } = el.getBoundingClientRect();
                return width < 24 || height < 24;
            });
            const label = el => el.getAttribute('aria-label') || el.textContent.trim() ||
                (el.labels ? [...el.labels].map(label => label.textContent.trim()).join(' ') : '');
            return {
                horizontalOverflow: document.documentElement.scrollWidth > innerWidth + 1,
                smallTargets: small.slice(0, 20).map(el => ({
                    tag: el.localName, label: label(el),
                    width: Math.round(el.getBoundingClientRect().width), height: Math.round(el.getBoundingClientRect().height),
                })),
                clippedLabels: [...scope.querySelectorAll('button, summary, dt')].filter(el =>
                    visible(el) && el.scrollWidth > el.clientWidth + 2 &&
                    ['hidden', 'clip'].includes(getComputedStyle(el).overflowX))
                    .map(el => ({ tag: el.localName, label: label(el) })),
                unresolvedAriaReferences: [...scope.querySelectorAll('[aria-controls], [aria-labelledby], [aria-describedby]')]
                    .filter(visible).flatMap(el => ['aria-controls', 'aria-labelledby', 'aria-describedby']
                        .flatMap(attr => (el.getAttribute(attr) || '').split(/\s+/).filter(id => id && !document.getElementById(id))
                            .map(id => ({ tag: el.localName, attribute: attr, id })))),
            };
        });
        const files = [id + '.png'];
        const directory = item.section.toLowerCase().replace(/[^a-z0-9]+/g, '-');
        await fs.mkdir(path.join(output, directory), { recursive: true });
        const write = async name => {
            const relative = directory + '/' + name;
            await page.screenshot({ path: path.join(output, relative), animations: 'disabled' });
            return relative;
        };

        files[0] = await write(files[0]);
        if (await focus.isVisible()) {
            const metrics = await focus.evaluate(element => {
                const rect = element.getBoundingClientRect();
                return { internal: element.scrollHeight > element.clientHeight + 2 &&
                    ['auto', 'scroll'].includes(getComputedStyle(element).overflowY),
                height: rect.height, step: Math.floor(innerHeight * 0.65),
                windowTop: scrollY, top: rect.top + scrollY, original: element.scrollTop };
            });
            try {
                if (metrics.internal) {
                    await focus.evaluate(element => { element.scrollTop = 0; });
                    files[0] = await write(id + '.png');
                    const count = await focus.evaluate(element => Math.ceil(
                        (element.scrollHeight - element.clientHeight) / Math.max(1, element.clientHeight * 0.8)));
                    for (let index = 1; index <= count; index++) {
                        await focus.evaluate((element, i) => { element.scrollTop = i * element.clientHeight * 0.8; }, index);
                        files.push(await write(id + '-part-' + (index + 1) + '.png'));
                    }
                } else if (metadata.walk && metrics.height > metrics.step + 180) {
                    const bottom = await focus.evaluate(element => element.getBoundingClientRect().bottom + scrollY);
                    let previous = metrics.windowTop;
                    for (let y = metrics.top; y < bottom - 150; y += metrics.step) {
                        const actual = await page.evaluate(value => {
                            scrollTo({ top: value, behavior: 'instant' });
                            return scrollY;
                        }, y);
                        if (actual === previous) continue;
                        files.push(await write(id + '-part-' + (files.length + 1) + '.png'));
                        previous = actual;
                    }
                }
            } finally {
                await focus.evaluate((element, top) => { element.scrollTop = top; }, metrics.original);
                await page.evaluate(value => scrollTo({ top: value, behavior: 'instant' }), metrics.windowTop);
            }
        }
        captures.push({ ...item, context, viewport, theme, ...metadata, files, findings });
    }

    async function finish() {
        const done = new Set(captures.map(item => item.id));
        const missing = [...expected.values()].filter(item => !done.has(item.id));
        const properties = JSON.parse(await fs.readFile(path.join(output, 'properties.json')));
        const creation = JSON.parse(await fs.readFile(path.join(output, 'creation.json')));
        const counts = rows => rows.reduce((result, row) => {
            result[row.Status] = (result[row.Status] ?? 0) + 1;
            return result;
        }, {});
        const manifest = { schemaVersion: 1, revision, profile: 'deterministic-editor-fixture',
            registry: { widgets: properties.Widgets, microWidgets: properties.MicroWidgets, scalarProbes: properties.ScalarProbes },
            propertyStatus: counts(properties.Properties), candidateCreationStatus: counts(creation),
            expected: [...expected.values()], captures, missing, excluded: [...excluded.values()] };
        await fs.writeFile(path.join(output, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
        const grouped = Map.groupBy(captures, item => item.section);
        const sections = [...grouped].map(([section, items]) =>
            '<section><h2>' + e(section) + '</h2>' + items.map(item => {
                const detail = [item.context, item.theme, item.viewport.width + '×' + item.viewport.height].join(' · ');
                return '<article><h3>' + e(item.id) + '</h3><p>' + e(detail) + '</p>' +
                    item.files.map((file, i) => '<a href="' + e(file) + '"><img loading="lazy" src="' +
                        e(file) + '" alt="' + e(item.id + ' view ' + (i + 1)) + '"></a>').join(' ') + '</article>';
            }).join('') + '</section>').join('');
        await fs.writeFile(path.join(output, 'index.html'), '<!doctype html><html lang="en"><meta charset="utf-8">' +
            '<meta name="viewport" content="width=device-width"><title>Glance editor review</title>' +
            '<style>body{font:1rem system-ui;max-width:90rem;margin:auto;padding:1rem}article{margin-bottom:2rem}img{width:min(100%,32rem);vertical-align:top;border:1px solid #777}</style>' +
            '<h1>Glance editor review</h1><p>' + e(revision) + ' · ' + captures.length + ' captured · ' + missing.length + ' missing</p>' +
            '<p><a href="manifest.json">Manifest and findings</a> · <a href="properties.json">Property inventory</a> · <a href="creation.json">Creation audit</a></p>' +
            (missing.length ? '<h2>Missing states</h2><ul>' + missing.map(item => '<li>' + e(item.id) + '</li>').join('') + '</ul>' : '') +
            sections + '</html>');
        await verifyCaptures(output, captures);
        console.log('Editor gallery: ' + captures.length + ' captured; ' + missing.length + ' missing.');
        return missing;
    }
    const exclude = (id, why) => excluded.set(id, { id, reason: why });
    return { capture, expect, exclude, finish };
}

module.exports = { gallery, verifyCaptures };
