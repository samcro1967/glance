'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { gallery, verifyCaptures } = require('./config-editor-gallery.js');

async function temporaryDirectory(t) {
    const output = await fs.mkdtemp(path.join(os.tmpdir(), 'glance-gallery-'));
    t.after(() => fs.rm(output, { recursive: true, force: true }));
    return output;
}

test('gallery reports missing scenarios and keeps exclusions distinct', async t => {
    const output = await temporaryDirectory(t);
    await fs.writeFile(path.join(output, 'properties.json'), JSON.stringify({
        Widgets: 1, MicroWidgets: 1, ScalarProbes: 1, Properties: [{ Status: 'supported' }],
    }));
    await fs.writeFile(path.join(output, 'creation.json'), JSON.stringify([{ Status: 'candidate-accepted' }]));
    const review = gallery(output, '1'.repeat(40));
    review.expect('fixture-extra', 'Pages');
    review.exclude('blocked-type', 'Required input is protected.');
    assert.throws(() => review.expect('fixture-extra', 'Pages'), /Duplicate capture/);
    const missing = await review.finish();
    assert.ok(missing.some(item => item.id === 'fixture-extra'));
    const manifest = JSON.parse(await fs.readFile(path.join(output, 'manifest.json')));
    assert.deepEqual(manifest.propertyStatus, { supported: 1 });
    assert.deepEqual(manifest.candidateCreationStatus, { 'candidate-accepted': 1 });
    assert.deepEqual(manifest.excluded, [{ id: 'blocked-type', reason: 'Required input is protected.' }]);
    assert.equal(manifest.missing.some(item => item.id === 'blocked-type'), false);
});

test('gallery verifies image paths, uniqueness and viewport dimensions', async t => {
    const output = await temporaryDirectory(t);
    await fs.mkdir(path.join(output, 'pages'));
    const header = Buffer.from('89504e470d0a1a0a0000000d494844520000000100000001', 'hex');
    await fs.writeFile(path.join(output, 'pages/page.png'), header);
    const capture = { id: 'fixture', files: ['pages/page.png'], viewport: { width: 1, height: 1 } };
    await verifyCaptures(output, [capture]);
    await assert.rejects(verifyCaptures(output, [capture, capture]), /Repeated screenshot path/);
    await assert.rejects(verifyCaptures(output, [{ ...capture, viewport: { width: 2, height: 1 } }]), /viewport width/);
    await assert.rejects(verifyCaptures(output, [{ ...capture, files: ['pages/missing.png'] }]), /ENOENT/);
    await assert.rejects(verifyCaptures(output, [{ ...capture, files: ['../escape.png'] }]), /did not match/);
});
