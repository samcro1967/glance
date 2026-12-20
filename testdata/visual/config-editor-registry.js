'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');

const catalogLabels = {
    widget: ['Head widgets', 'Add widget', 'Widget library'],
    'status-bar': ['Status bar, status-bar', 'Add micro-widget', 'Micro-widget library'],
    footer: ['Footer left', 'Add micro-widget', 'Micro-widget library'],
};

const collectionKinds = new Set(['mapping', 'collection', 'scalar-list', 'widget-list', 'named-list']);

// Each successful round trip generates two receipts. Use explicit fixture
// principals to stay within the editor's 64-receipt capacity per principal.
const casesPerPrincipal = 28;
const registryWriter = index => 'fixture-registry-writer-' + (index + 1);
const profileWriter = 'fixture-profile-writer';
const profileAction = 'Add widget from provider profile';
const profileCredentialNames = ['ARR', 'MEDIA', 'SEERR'].map(name => 'GLANCE_EDITOR_PROVIDER_FIXTURE_' + name);

function assertCredentialsHidden(value) {
    for (const name of profileCredentialNames) {
        assert.ok(process.env[name], 'Missing fixture credential ' + name);
        assert.ok(!value.includes(process.env[name]), 'Resolved fixture credential exposed: ' + name);
    }
}

async function readProfileAudit(directory) {
    const data = await fs.readFile(path.join(directory, 'provider-cases.json'), 'utf8');
    return JSON.parse(data).map(({ catalog, type, profile }) => ({ Catalog: catalog, Type: type, Profile: profile }));
}

async function readAudit(directory) {
    const audit = JSON.parse(await fs.readFile(path.join(directory, 'creation.json'), 'utf8'));
    const expected = new Set(audit.map(row => row.Catalog + '/' + row.Type));
    assert.equal(expected.size, audit.length, 'Duplicate registry audit case');
    assert.ok(audit.length > 0, 'Registry audit is empty');
    return audit;
}

async function prepare(directory, gallery = false) {
    const profiles = await fs.readFile(path.join(directory, 'provider-profiles.yml'), 'utf8');
    const root = path.join(directory, 'config', 'glance.yml');
    let yaml = await fs.readFile(root, 'utf8');
    const replace = (before, after) => {
        assert.equal(yaml.split(before).length, 2, 'Registry fixture anchor changed');
        yaml = yaml.replace(before, after);
    };
    if (!gallery) {
        const audit = await readAudit(directory);
        const writers = Array.from({ length: Math.ceil(audit.length / casesPerPrincipal) }, (_, index) => registryWriter(index));
        replace('\n  users:\n', '\n  users:\n' + writers
            .map(writer => '    ' + writer + ': {password: editor-fixture-password}\n').join(''));
        replace(/^  config-inspector-writers: \{local-users: \[[^\]\n]+\]\}$/m,
            line => line.slice(0, -2) + ', ' + writers.join(', ') + ']}');
        // Preserve a footer anchor on removal, like the canonical registry audit.
        replace('  left: [] # keep the region comment', '  left:\n    - type: clock\n      position: 1');
    }
    assert.ok(profiles.startsWith('provider-profiles:\n'), 'Generated profile map is missing');
    replace('\n      provider-profiles:\n', '\n' + profiles.trimEnd().split('\n').map(line => '      ' + line).join('\n') + '\n');
    await fs.writeFile(root, yaml);
}

function asPairs(values) {
    assert.ok(Array.isArray(values) && values.length % 2 === 0, 'Expected generated name/value pairs');
    const pairs = new Map();
    for (let i = 0; i < values.length; i += 2) {
        assert.equal(typeof values[i], 'string');
        assert.ok(!pairs.has(values[i]), 'Duplicate fixture field ' + values[i]);
        pairs.set(values[i], values[i + 1]);
    }
    return pairs;
}

async function fillScalar(control, value) {
    const type = await control.evaluate(input => input.tagName === 'SELECT' ? 'select' : input.type);
    if (type === 'select') {
        await control.selectOption(String(value));
    } else if (type === 'checkbox') {
        assert.equal(typeof value, 'boolean');
        await control.setChecked(value);
    } else {
        assert.ok(typeof value === 'string' || typeof value === 'number', 'Expected bounded synthetic scalar');
        await control.fill(String(value));
    }
}

async function fillFields(scope, fields, values, creation) {
    for (const [name, value] of asPairs(values)) {
        const field = fields.find(entry => entry.name === name);
        assert.ok(field, 'Live form is missing generated field ' + name);
        const label = name.replaceAll('-', ' ');
        const fieldLabel = label + (field.required ? ' (required)' : '');
        const direct = scope.locator(':scope > [data-creation-featured="' + name + '"]');
        const parent = field.required || await direct.count() ? scope : scope.locator(':scope > details:not(.inspector-creation-storage)');
        if (parent !== scope && !await parent.evaluate(details => details.open)) {
            await parent.locator(':scope > summary').click();
        }
        if (!collectionKinds.has(field.kind)) {
            const isSelect = field.options?.length || field.kind === 'boolean' && !field.required;
            const control = isSelect ? parent.getByRole('combobox', { name: fieldLabel, exact: true })
                : parent.getByLabel(fieldLabel, { exact: true });
            await fillScalar(control, value);
            continue;
        }
        const group = parent.getByRole('group', { name: fieldLabel, exact: true });
        if (!field.required) await parent.getByLabel('Set ' + label, { exact: true }).check();
        const contents = group.locator(':scope > .inspector-creation-contents');
        if (field.kind === 'mapping') {
            await fillFields(contents, field.children, value, creation);
            continue;
        }
        assert.ok(Array.isArray(value), 'Expected collection values for ' + name);
        const rows = contents.locator(':scope > div > fieldset');
        for (const [index, item] of value.entries()) {
            if (await rows.count() <= index) {
                await contents.getByRole('button', { name: 'Add ' + label + ' item', exact: true }).click();
            }
            const row = rows.nth(index);
            if (field.kind === 'widget-list') {
                const [kind, ...settings] = item;
                const childFields = creation[field.catalog + ':' + kind];
                assert.ok(childFields, 'Missing live nested widget metadata for ' + kind);
                await row.getByRole('combobox', { name: 'Widget type (required)', exact: true }).selectOption(kind);
                await fillFields(row.locator(':scope > div'), childFields, settings, creation);
            } else {
                await fillFields(row, field.children, field.kind === 'scalar-list' ? ['value', item] : item, creation);
            }
        }
        assert.equal(await rows.count(), value.length, 'Creation form contains unexpected rows for ' + name);
    }
}

function requiredBlockMessage(fields) {
    for (const field of fields) {
        if (!field.required) continue;
        if (field.kind === 'unavailable') return field.reason || 'This setting is unavailable in the editor.';
        const child = requiredBlockMessage(field.children ?? []);
        if (child) return child;
    }
}

async function snapshotFiles(directory) {
    const files = new Map();
    for (const entry of await fs.readdir(directory, { recursive: true, withFileTypes: true })) {
        if (entry.isDirectory()) continue;
        assert.ok(entry.isFile(), 'Unexpected non-regular fixture source ' + entry.name);
        const filename = path.join(entry.parentPath ?? entry.path, entry.name);
        files.set(path.relative(directory, filename), await fs.readFile(filename));
    }
    return files;
}

function assertRootInsertion(before, after) {
    assert.ok(after.length > before.length, 'Create did not add source bytes');
    let offset = 0;
    while (offset < before.length && before[offset] === after[offset]) offset++;
    assert.deepEqual(after.subarray(offset + after.length - before.length), before.subarray(offset),
        'Create modified bytes outside the insertion');
}

async function runBatch({ browser, directory, base, workspace, signIn, selectItem, treeAdd, submitReview, captureSettings }, actor, batch) {
    const { widgetDisplayLabel } = await import('../../internal/glance/static/js/config-inspector-editor.js');
    const expected = new Set(batch.map(row => row.Catalog + '/' + row.Type));
    const report = [];
    const context = await browser.newContext({ ignoreHTTPSErrors: true,
        ...(captureSettings ? { viewport: { width: 1440, height: 980 } } : {}) });
    try {
        await signIn(context, actor);
        const page = await context.newPage();
        page.setDefaultTimeout(15000);
        let capability;
        page.on('response', response => {
            const route = new URL(response.url());
            if (route.origin === base && route.pathname === '/api/config-inspector/editor' &&
                response.request().method() === 'GET' && response.ok()) {
                capability = response.json();
            }
        });
        const editable = page.locator('[data-inspector-mode]').getByText('Editable', { exact: true });
        const tree = page.getByRole('tree', { name: 'Configuration structure' });
        const stage = page.getByRole('button', { name: 'Review & apply', exact: true });
        const applied = page.locator('[data-inspector-status]').getByText('Changes applied.', { exact: true });
        const properties = page.locator('[data-inspector-properties]');
        const apply = async () => {
            const [result] = await Promise.all([
                page.waitForResponse(response => response.url() === base + '/api/config-inspector/editor/transactions' &&
                    response.request().method() === 'POST', { timeout: 45000 }),
                submitReview(page, stage),
            ]);
            const status = await result.json();
            assertCredentialsHidden(JSON.stringify(status));
            assert.equal(status.outcome, 'activated', JSON.stringify(status));
            await applied.waitFor();
            await editable.waitFor();
        };
        const sourceDir = path.join(directory, 'config');
        const original = await snapshotFiles(sourceDir);
        for (const [catalog, [parent, add, dialog]] of Object.entries(catalogLabels)) {
            const rows = batch.filter(entry => entry.Catalog === catalog);
            if (!rows.length) continue;
            assert.equal((await page.goto(base + workspace + (catalog === 'footer' ? '?dashboard=global' : '?dashboard=0&page=1'))).status(), 200);
            await editable.waitFor();
            const ancestors = catalog === 'footer' ? [] : catalog === 'widget'
                ? ['Second fixture'] : ['Second fixture', 'Head widgets'];
            const parentRow = tree.getByRole('treeitem', { name: parent, exact: true });
            const directItems = parentRow.locator(':scope > [role="group"] > [role="treeitem"]');
            for (const row of rows) {
                const caseName = catalog + '/' + row.Type;
                try {
                    assert.ok(expected.delete(caseName), 'Unknown audit case');
                    await selectItem(page, parent, ancestors);
                    if (await parentRow.getAttribute('aria-expanded') === 'false') {
                        await parentRow.locator(':scope > .inspector-tree-line [data-tree-toggle]').click();
                    }
                    const before = await directItems.count();
                    assert.ok(before > 0, 'Expected a registry anchor');
                    const profile = page.locator('[data-layout-management]').getByRole('combobox', { name: profileAction, exact: true });
                    if (row.Profile) {
                        assertCredentialsHidden(JSON.stringify(await capability));
                        await profile.selectOption(row.Profile);
                    } else {
                        assert.equal(await profile.count(), 0, 'Ordinary writers can see the provider profile action');
                        await (await treeAdd(page, parent, add)).click();
                        const library = page.getByRole('dialog', { name: dialog, exact: true });
                        await library.getByRole('button', { name: widgetDisplayLabel(row.Type, true), exact: true }).click();
                        const create = library.getByRole('button', { name: 'Stage creation', exact: true });
                        await create.waitFor();
                        const live = await capability;
                        const fields = live?.creation?.[(catalog === 'widget' ? 'widget:' : 'micro:') + row.Type];
                        assert.ok(fields, 'Live capability is missing registry metadata');
                        if (row.Status === 'required-input-blocked') {
                            assert.equal(await create.isDisabled(), true, 'Required protected control unexpectedly became usable');
                            const explanation = requiredBlockMessage(fields);
                            assert.ok(explanation, 'Blocked form is missing required-input metadata');
                            await library.getByText(explanation, { exact: false }).first().waitFor({ state: 'attached' });
                            await library.getByRole('button', { name: 'Cancel', exact: true }).click();
                            await library.waitFor({ state: 'hidden' });
                            report.push({ case: caseName, outcome: 'blocked-in-form', reason: row.Reason });
                            continue;
                        }
                        assert.equal(row.Status, 'candidate-accepted', row.Reason);
                        assert.equal(row.Restored, true, 'Canonical audit did not establish inverse operation');
                        await fillFields(library.locator('form.inspector-creation-form'), fields, row.Pairs ?? [], live.creation);
                        await create.click();
                        await library.waitFor({ state: 'hidden' });
                    }
                    assert.deepEqual(await snapshotFiles(sourceDir), original, 'Staging changed configuration bytes');
                    await apply();
                    const written = await snapshotFiles(sourceDir);
                    assertRootInsertion(original.get('glance.yml'), written.get('glance.yml'));
                    assertCredentialsHidden(written.get('glance.yml').toString());
                    written.set('glance.yml', original.get('glance.yml'));
                    assert.deepEqual(written, original, 'Creation changed an unrelated source');

                    // Reload through the same route so the tree is rebuilt
                    // from the active runtime rather than the pre-Apply UI.
                    await page.reload();
                    await editable.waitFor();
                    await selectItem(page, parent, ancestors);
                    if (await parentRow.getAttribute('aria-expanded') === 'false') {
                        await parentRow.locator(':scope > .inspector-tree-line [data-tree-toggle]').click();
                    }
                    assert.equal(await directItems.count(), before + 1, 'Activated tree did not contain the new entry');
                    const added = directItems.last();
                    assert.equal(await added.getAttribute('data-widget-type'), row.Type, 'Activated tree showed an unexpected widget type');
                    await added.locator(':scope > .inspector-tree-line .inspector-tree-label').click();
                    const removeLabel = row.Profile ? 'Remove profiled widget' : 'Remove widget';
                    const management = page.locator('[data-layout-management]');
                    const footerActions = management.getByRole('button', { name: /^More actions for / });
                    const actionScope = catalog === 'footer' ? page.locator('[data-inspector-item-actions]:popover-open') : management;
                    const remove = actionScope.getByRole('button', { name: removeLabel, exact: true });
                    if (captureSettings) {
                        await (catalog === 'footer' ? footerActions : remove).waitFor();
                        const more = properties.locator('.inspector-more-settings > summary');
                        if (await more.isVisible()) await more.click();
                        assertCredentialsHidden(await properties.innerText());
                        await captureSettings(page, row);
                    }
                    if (catalog === 'footer') await footerActions.click();
                    await remove.click();
                    await apply();
                    assert.deepEqual(await snapshotFiles(sourceDir), original, 'Removal did not restore every source byte');
                    report.push({ case: caseName, outcome: row.Profile ? 'profile-created-activated-removed' : 'created-activated-removed' });
                } catch (error) {
                    throw new Error(caseName + ': ' + error.message, { cause: error });
                }
            }
        }
        assert.equal(expected.size, 0, 'Unknown registry placement in the canonical audit');
        return report;
    } finally {
        await context.close();
    }
}

async function captureProviderSettings(options, missingTypes, evidence) {
    const profiles = await readProfileAudit(options.directory);
    const rows = profiles.filter(row => row.Catalog !== 'footer' && missingTypes.has(
        (row.Catalog === 'widget' ? 'widget:' : 'micro:') + row.Type));
    assert.equal(rows.length, missingTypes.size, 'Missing approved profile fixture for settings gallery');
    const ordinary = await options.browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await options.signIn(ordinary, 'fixture-writer');
        const page = await ordinary.newPage();
        await page.goto(options.base + options.workspace + '?dashboard=0&page=1');
        await page.locator('[data-inspector-mode]').getByText('Editable', { exact: true }).waitFor();
        await options.selectItem(page, 'Head widgets', ['Second fixture']);
        assert.equal(await page.getByRole('combobox', { name: profileAction, exact: true }).count(), 0);
    } finally {
        await ordinary.close();
    }
    const captureSettings = async (page, row) => {
        const catalog = row.Catalog === 'widget' ? 'widget' : 'micro';
        const id = 'settings-' + catalog + '-' + row.Type;
        evidence.expect(id, 'Provider settings');
        await evidence.capture(page, id, { walk: true, catalog, type: row.Type, approvedFixture: row.Profile });
    };
    const outcomes = await runBatch({ ...options, captureSettings }, profileWriter, rows);
    assert.ok(outcomes.every(row => row.outcome === 'profile-created-activated-removed'));
    console.log('Verified ' + outcomes.length + ' approved-provider settings captures with byte-exact restoration.');
}

async function run(options) {
    const audit = await readAudit(options.directory);
    const profiles = await readProfileAudit(options.directory);
    const keys = rows => rows.map(row => row.Catalog + '/' + row.Type).sort();
    assert.deepEqual(keys(profiles), keys(audit.filter(row => row.Status === 'required-input-blocked')),
        'Provider profile fixtures must cover the ordinarily blocked registry cases');
    let passed = 0;
    let blocked = 0;
    for (let offset = 0; offset < audit.length; offset += casesPerPrincipal) {
        const report = await runBatch(options, registryWriter(offset / casesPerPrincipal), audit.slice(offset, offset + casesPerPrincipal));
        for (const row of report) {
            console.log(JSON.stringify(row));
            if (row.outcome === 'created-activated-removed') passed++;
            else blocked++;
        }
    }
    const privileged = await runBatch(options, profileWriter, profiles);
    for (const row of privileged) console.log(JSON.stringify(row));
    console.log(`Registry lifecycle passed for ${passed} ordinary cases and ${privileged.length} provider profile cases. Verified ${blocked} creation forms remain blocked for ordinary writers.`);
}

if (require.main === module) {
    prepare(process.argv[2], process.argv.includes('--gallery')).catch(error => {
        console.error(error);
        process.exitCode = 1;
    });
}

module.exports = { run, captureProviderSettings, fillFields };
