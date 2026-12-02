'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');

async function prepare(directory) {
    const config = path.join(directory, 'config');
    const file = path.join(config, 'glance.yml');
    const pages = [];
    for (let page = 1; page <= 4; page++) {
        pages.push('- name: Scale page ' + page, '  columns:', '    - size: full', '      widgets:');
        for (let group = 1; group <= 10; group++) {
            pages.push('        - type: group', '          title: Scale group ' + group, '          widgets:');
            for (let clock = 1; clock <= 20; clock++) {
                pages.push('            - type: clock', '              title: Scale clock ' + page + '-' + group + '-' + clock);
            }
        }
    }
    pages.push('- name: Large collections', '  columns:', '    - size: full', '      widgets:',
        '        - type: bookmarks', '          title: Collection bookmarks', '          groups:',
        '            - title: Documentation', '              links:');
    for (let index = 1; index <= 32; index++) {
        pages.push('                - title: "Reference ' + index + '"', '                  url: https://example.test/reference/' + index);
    }
    pages.push('        - type: monitor', '          title: Collection monitor', '          sites:');
    for (let index = 1; index <= 16; index++) {
        pages.push('            - title: "Service ' + index + '"', '              url: https://example.test/service/' + index,
            '              check-url: http://127.0.0.1:18089/visual-test-extension');
    }
    pages.push('        - type: clock', '          title: Collection clock', '          timezones:',
        '            - timezone: UTC', '              label: Primary clock',
        '            - timezone: America/Chicago', '              label: Secondary clock');
    pages.push('- name: Review transfer target', '  bottom-widgets:', '    - type: clock',
        '      title: Original target clock', '  columns:', '    - size: full', '      widgets: []');
    pages.push('- name: Reorder sources', '  columns:', '    - size: full', '      widgets:',
        '        $include: reorder-first.yml', '', '        $include: reorder-second.yml');
    await fs.writeFile(path.join(config, 'reorder-first.yml'), '- type: clock\n  title: Reorder first\n', { mode: 0o600 });
    await fs.writeFile(path.join(config, 'reorder-second.yml'), '- type: clock\n  title: Reorder second\n', { mode: 0o600 });
    const original = await fs.readFile(file, 'utf8');
    await fs.writeFile(path.join(config, 'editor-refinement.yml'), pages.join('\n') + '\n', { mode: 0o600 });
    await fs.writeFile(file, original.replace(/^dashboards:\n/m, '  $include: editor-refinement.yml\ndashboards:\n')
        .replace('  Default:\n', '  Default:\n    - review-transfer-target\n')
        .replace('      Default: [second-fixture] # keep the page grant comment\n',
            '      Default: [second-fixture] # keep the page grant comment\n      Protected: [second-fixture]\n') +
        '  Scale: [scale-page-1, scale-page-2, scale-page-3, scale-page-4, large-collections, reorder-sources]\n  Protected: [second-fixture]\n');
}

const ui = (page, name) => page.locator('[data-inspector-' + name + ']');
const button = (page, name) => page.getByRole('button', { name, exact: true });
const afterPaint = page => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
const editable = page => ui(page, 'mode').filter({ hasText: /^Editable$/ }).waitFor();

async function capture(page, id) {
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, id + ' overflow');
    const unresolved = await page.evaluate(() => [...document.querySelectorAll('[aria-controls], [aria-labelledby], [aria-describedby]')]
        .filter(node => node.getClientRects().length)
        .flatMap(node => ['aria-controls', 'aria-labelledby', 'aria-describedby'].flatMap(name =>
            (node.getAttribute(name) ?? '').split(/\s+/).filter(value => value && !document.getElementById(value)))));
    assert.deepEqual(unresolved, [], id + ' unresolved references');
    const directory = process.env.GLANCE_EDITOR_SCREENSHOTS;
    if (directory) await page.screenshot({ path: path.join(directory, id + '.png') });
    if (process.env.GLANCE_EDITOR_AXE) {
        const violations = await page.evaluate(async () => (await window.axe.run()).violations
            .map(({ id, nodes }) => ({ id, targets: nodes.map(node => node.target) })));
        console.log('Refinement accessibility', JSON.stringify({ id, violations }));
    }
}

async function choose(page, dashboard, label) {
    const navigation = ui(page, 'dashboard');
    const pages = ui(page, 'page');
    if (await navigation.locator('option:checked').textContent() !== dashboard) {
        await navigation.selectOption({ label: dashboard });
    }
    if (label && await pages.locator('option:checked').textContent() !== label) {
        await pages.selectOption({ label });
    }
    await editable(page);
}

async function discard(page) {
    await button(page, 'Discard').click();
    await button(page.getByRole('dialog', { name: 'Discard draft?' }), 'Discard draft').click();
    await ui(page, 'pending-count').waitFor({ state: 'hidden' });
}

async function draftRecovery(page, directory, helpers) {
    const root = path.join(directory, 'config/glance.yml');
    const hearth = path.join(directory, 'config/hearth.yml');
    const shared = path.join(directory, 'config/hearth-shared.yml');
    const original = await Promise.all([root, hearth, shared].map(file => fs.readFile(file, 'utf8')));
    const verifySources = async (expected = original) => {
        assert.deepEqual(await Promise.all([root, hearth, shared].map(file => fs.readFile(file, 'utf8'))), expected);
    };
    const dashboard = ui(page, 'dashboard');
    const width = page.getByRole('combobox', { name: 'Width', exact: true });
    const review = button(page, 'Review & apply');
    const retry = button(page, 'Retry editing');
    const capabilityURL = '**/api/config-inspector/editor?scope=**';
    const operations = [];
    page.on('request', request => {
        if (request.method() === 'POST' && request.url().endsWith('/editor/transactions')) operations.push(request.postDataJSON().operations);
    });
    await choose(page, 'Default', 'Editor fixture');
    await helpers.selectItem(page, 'Editor fixture');
    await width.selectOption('wide');
    let release;
    const delayed = new Promise(resolve => { release = resolve; });
    await page.route(capabilityURL, async route => {
        await delayed;
        await route.abort('connectionreset');
    }, { times: 1 });
    await dashboard.selectOption({ label: 'Global' });
    try {
        await ui(page, 'mode').filter({ hasText: /^Loading$/ }).waitFor();
        assert.equal(await review.isDisabled(), true);
        await capture(page, 'draft-capability-loading');
    } finally {
        release();
    }
    await retry.waitFor();
    assert.equal(await ui(page, 'mode').textContent(), 'Editing paused');
    assert.equal(await ui(page, 'pending-count').textContent(), '1 pending');
    assert.equal(await review.isVisible(), false);
    await dashboard.selectOption({ label: 'Default' });
    await dashboard.selectOption({ label: 'Global' });
    await capture(page, 'draft-paused-and-retained');
    await verifySources();
    await retry.click();
    await editable(page);
    assert.match(await ui(page, 'edit-status').textContent(), /Editing resumed/);
    await review.click();
    await capture(page, 'draft-recovered-review');
    assert.match(await ui(page, 'review').textContent(), /Default.*Wide/i);
    await button(ui(page, 'review'), 'Apply changes').click();
    await page.getByText('Changes applied.', { exact: true }).waitFor();
    await editable(page);
    assert.equal(operations.length, 1);
    await verifySources([original[0].replace('width: default', 'width: wide'), ...original.slice(1)]);
    await choose(page, 'Default', 'Editor fixture');
    await helpers.selectItem(page, 'Editor fixture');
    await width.selectOption('default');
    await helpers.submitReview(page, review);
    await page.getByText('Changes applied.', { exact: true }).waitFor();
    await editable(page);
    await verifySources();
    for (const status of [403, 409, 'discard']) {
        await choose(page, 'Default', 'Editor fixture');
        await helpers.selectItem(page, 'Editor fixture');
        await width.selectOption('wide');
        await page.route(capabilityURL, route => route.fulfill({ status: 503, json: { outcome: 'unavailable' } }), { times: 1 });
        await dashboard.selectOption({ label: 'Global' });
        await retry.waitFor();
        if (status === 'discard') {
            await discard(page);
            await retry.click();
            await editable(page);
        } else {
            await page.route(capabilityURL, route => route.fulfill({ status, json: { outcome: 'unavailable' } }), { times: 1 });
            await retry.click();
            await retry.waitFor({ state: 'hidden' });
            await ui(page, 'edit-status').filter({ hasText: /draft could not be verified and was cleared/ }).waitFor();
            await capture(page, 'draft-denied-' + status);
            await button(page, 'Refresh').click();
            await editable(page);
        }
        assert.equal(await review.isVisible(), false);
        assert.equal(operations.length, 2);
        await verifySources();
    }
}

async function managementRestrictions(page, helpers) {
    const open = async kind => {
        const menu = ui(page, kind + '-menu');
        if (!await menu.evaluate(node => node.open)) await menu.locator('summary').click();
        return menu;
    };
    const close = async menu => {
        if (await menu.evaluate(node => node.open)) await menu.locator('summary').click();
    };
    await choose(page, 'Default', 'Hearth review');
    let menu = await open('dashboard');
    assert.equal(await button(menu, 'Remove dashboard').count(), 0);
    assert.equal(await button(menu, 'Duplicate dashboard').count(), 0);
    await close(menu);
    menu = await open('page');
    assert.equal(await menu.getByRole('combobox', { name: 'Reference existing page', exact: true }).count(), 0);
    await close(menu);
    await helpers.selectItem(page, 'Default');
    assert.equal(await ui(page, 'properties').getByRole('combobox', { name: 'Reference existing page', exact: true, includeHidden: true }).count(), 0);
    await choose(page, 'Protected', 'Second fixture');
    menu = await open('dashboard');
    const unavailable = button(menu, 'Remove dashboard');
    await unavailable.waitFor();
    assert.equal(await unavailable.isDisabled(), true);
    assert.equal(await unavailable.getAttribute('data-editor-handle'), null);
    assert.match(await menu.innerText(), /referenced by access or guest rules/);
    await close(menu);
    await choose(page, 'Workbench', 'Second fixture');
    menu = await open('dashboard');
    assert.equal(await button(menu, 'Remove dashboard').isEnabled(), true);
    assert.equal(await button(menu, 'Duplicate dashboard').count(), 0);
    await close(menu);
    menu = await open('page');
    await menu.getByRole('combobox', { name: 'Reference existing page', exact: true }).waitFor();
    await close(menu);
    await choose(page, 'Default', 'Hearth review');
}

async function workspaceInteractions(page, helpers, mobile) {
    await choose(page, 'Default', 'Hearth review');
    const layout = ui(page, 'layout');
    const tree = page.getByRole('tree', { name: 'Configuration structure' });
    const pane = name => page.locator('[data-panel-target="' + name + '"]');
    const disclosure = page.getByRole('group', { name: 'Layout disclosure' });
    const treeControls = page.getByRole('group', { name: 'Tree controls' });
    if (mobile) await pane('layout').click();
    const group = layout.getByRole('button', { name: 'Recipes and routines, group', exact: true });
    const child = layout.getByRole('button', { name: 'Morning clock, clock', exact: true });
    const groupDetails = group.locator('xpath=../following-sibling::details[1]');
    assert.equal(await groupDetails.getAttribute('open'), null);
    await button(disclosure, 'Expand all').press('Space');
    await child.waitFor();
    await capture(page, mobile ? 'phone-layout-expanded' : 'desktop-layout-expanded');
    if (!mobile) {
        for (const [panelName, name] of [['structure', 'Structure'], ['layout', 'Layout'], ['properties', 'Settings']]) {
            const panel = page.locator('[data-panel-name="' + panelName + '"]');
            const heading = panel.getByRole('heading', { name, level: 2, exact: true });
            assert.equal(await panel.count(), 1, panelName);
            assert.equal(await heading.count(), 1, name);
            assert.equal(await heading.getAttribute('id'), 'inspector-' + panelName + '-title');
            assert.equal(await panel.getAttribute('aria-labelledby'), await heading.getAttribute('id'));
        }
        // A search that excludes the selected card must not prevent the other
        // navigator from highlighting and revealing it.
        await ui(page, 'tree-search').fill('no such item');
        assert.equal(await tree.getByRole('treeitem', { name: 'Morning clock, clock', exact: true }).count(), 0);
    }
    await child.click();
    if (!mobile) {
        assert.equal(await ui(page, 'tree-search').inputValue(), '');
        const selected = tree.getByRole('treeitem', { name: 'Morning clock, clock', exact: true });
        assert.equal(await selected.getAttribute('aria-selected'), 'true');
        assert.equal(await selected.locator(':scope > .inspector-tree-line').evaluate(row => {
            const pane = row.closest('[data-inspector-outline]').getBoundingClientRect();
            const bounds = row.getBoundingClientRect();
            return bounds.top >= pane.top - 1 && bounds.bottom <= pane.bottom + 1;
        }), true);
        const treeGroup = tree.getByRole('treeitem', { name: 'Recipes and routines, group', exact: true });
        assert.equal(await treeGroup.locator(':scope > .inspector-tree-line .inspector-member-count').textContent(),
            await group.locator('.inspector-member-count').textContent());
    }
    assert.equal(await ui(page, 'properties').getByRole('combobox', { name: 'Group consecutive widgets', exact: true }).count(), 0);
    if (mobile) {
        await capture(page, 'phone-settings-return');
        await button(page, 'Back to Layout').click();
        assert.equal(await child.evaluate(node => document.activeElement === node), true);
        assert.equal(await child.getAttribute('aria-pressed'), 'true');
    }
    await button(disclosure, 'Collapse all').click();
    await child.waitFor({ state: 'hidden' });
    assert.equal(await ui(page, 'pending-count').isVisible(), false);
    assert.equal(await disclosure.getByRole('button', { name: 'Reveal selection', exact: true }).count(), 0);
    await button(disclosure, 'Expand all').click();
    await child.waitFor();
    assert.equal(await child.getAttribute('aria-pressed'), 'true');
    if (mobile) await pane('structure').click();
    await button(treeControls, 'Collapse all').click();
    assert.equal(await tree.getByRole('treeitem', { name: 'Morning clock, clock', exact: true }).count(), 0);
    assert.equal(await treeControls.getByRole('button', { name: 'Reveal selection', exact: true }).count(), 0);
    assert.deepEqual(await treeControls.getByRole('button').allTextContents(), ['Expand all', 'Collapse all']);
    await button(treeControls, 'Expand all').click();
    assert.equal(await tree.getByRole('treeitem', { name: 'Morning clock, clock', exact: true }).getAttribute('aria-selected'), 'true');
    if (mobile) await pane('layout').click();

    const trigger = group.locator('..').getByRole('button', { name: 'Actions for Recipes and routines', exact: true });
    await trigger.press('Space');
    const menu = page.getByRole('group', { name: 'Recipes and routines', exact: true });
    await menu.waitFor();
    assert.equal(await menu.getByRole('combobox', { name: 'Group consecutive widgets', exact: true }).count(), 0);
    const bounds = await menu.boundingBox();
    assert.ok(bounds.x >= 0 && bounds.y >= 0 && bounds.x + bounds.width <= page.viewportSize().width &&
        bounds.y + bounds.height <= page.viewportSize().height, JSON.stringify(bounds));
    assert.equal(await trigger.getAttribute('aria-expanded'), 'true');
    assert.equal(await group.locator('..').locator(':scope > .inspector-context-trigger').count(), 1);
    assert.equal(await group.locator('..').getByRole('button', { name: 'Add member', exact: true }).count(), 0);
    for (const removed of ['Show settings', 'Focus in layout', 'Close', 'Move widget to',
        'Move consecutive widgets', 'Duplicate widget', 'Duplicate widget to']) {
        assert.equal(await button(menu, removed).count(), 0);
    }
    await button(menu, 'Add member').waitFor();
    assert.equal(await button(menu, 'Add member').evaluate(node => getComputedStyle(node).borderTopColor), 'rgba(0, 0, 0, 0)');
    await capture(page, mobile ? 'phone-row-actions' : 'desktop-row-actions');
    await page.keyboard.press('Escape');
    assert.equal(await trigger.evaluate(node => document.activeElement === node), true);
    if (mobile) return;

    await button(page, 'Focus Column 2 · medium').click();
    await button(disclosure, 'Expand all').click();
    await layout.getByRole('button', { name: 'Family quiet hours, clock', exact: true }).waitFor();
    await button(disclosure, 'Collapse all').click();
    await button(page, 'All columns').click();
    await child.waitFor();
    await button(page, 'Focus Column 2 · medium').click();
    await layout.getByRole('button', { name: 'Family quiet hours, clock', exact: true }).waitFor({ state: 'hidden' });
    await button(page, 'All columns').click();

    const groupRow = tree.getByRole('treeitem', { name: 'Recipes and routines, group', exact: true });
    const treeTrigger = groupRow.locator(':scope > .inspector-tree-line > .inspector-context-trigger');
    assert.equal(await treeTrigger.count(), 1);
    await trigger.click();
    const layoutActions = await menu.locator('[data-editor-action]').evaluateAll(nodes => nodes.map(node => node.getAttribute('aria-label')));
    await page.keyboard.press('Escape');
    await treeTrigger.click();
    assert.deepEqual(await menu.locator('[data-editor-action]').evaluateAll(nodes => nodes.map(node => node.getAttribute('aria-label'))), layoutActions);
    await page.keyboard.press('Escape');
    await groupRow.locator(':scope > .inspector-tree-line .inspector-tree-label').click();
    assert.equal(await groupRow.getAttribute('aria-selected'), 'true');
    assert.equal(await group.getAttribute('aria-pressed'), 'true');

    const toggles = page.getByRole('group', { name: 'Visible panels' });
    const names = ['structure', 'layout', 'properties'];
    const toggle = name => toggles.locator('[data-inspector-side="' + name + '"]');
    const panel = name => page.locator('[data-panel-name="' + name + '"]');
    const assertVisible = async expected => {
        for (const name of names) {
            assert.equal(await panel(name).isVisible(), expected.includes(name), name);
            assert.equal(await toggle(name).getAttribute('aria-pressed'), String(expected.includes(name)));
            assert.equal(await toggle(name).isDisabled(), expected.length === 1 && expected.includes(name));
        }
        const geometry = await page.locator('[data-inspector-workspace]').evaluate(workspace => {
            const children = [...workspace.children].filter(node => node.getClientRects().length);
            const bounds = children.map(node => node.getBoundingClientRect());
            const outer = workspace.getBoundingClientRect();
            return { used: bounds.reduce((sum, box) => sum + box.width, 0), width: outer.width,
                aligned: bounds.every(box => Math.abs(box.top - outer.top) < 2),
                contiguous: bounds.every((box, i) => !i || Math.abs(box.left - bounds[i - 1].right) < 2) };
        });
        assert.ok(Math.abs(geometry.used - geometry.width) < 3 && geometry.aligned && geometry.contiguous, JSON.stringify(geometry));
    };
    // Every nonempty combination, without rebuilding the workspace.
    await assertVisible(names);
    await toggle('layout').click();
    await assertVisible(['structure', 'properties']);
    await toggle('structure').click();
    await assertVisible(['properties']);
    await toggle('layout').click();
    await assertVisible(['layout', 'properties']);
    await toggle('properties').click();
    await assertVisible(['layout']);
    await child.click();
    await capture(page, 'layout-only');
    await toggle('properties').click();
    assert.equal(await page.locator('#inspector-selection').textContent(), 'Morning clock');
    assert.equal(await child.getAttribute('aria-pressed'), 'true');
    await toggle('structure').click();
    await toggle('properties').click();
    await assertVisible(['structure', 'layout']);
    await toggle('layout').click();
    await assertVisible(['structure']);
    await toggle('layout').click();
    await toggle('properties').click();
    await assertVisible(names);

    // A layout-only preference must not hide global configuration settings.
    await toggle('structure').click();
    await toggle('properties').click();
    await choose(page, 'Global');
    await page.locator('[data-inspector-workspace][data-layout-unavailable]').waitFor();
    assert.equal(await toggle('layout').isDisabled(), true);
    assert.equal(await panel('properties').isVisible(), true);
    assert.equal(await panel('structure').isVisible(), true);
    await choose(page, 'Default', 'Hearth review');
    await assertVisible(['layout']);
    await toggle('structure').click();
    await toggle('properties').click();
    await assertVisible(names);

    await helpers.selectItem(page, 'Head widgets', ['Hearth review']);
    await button(ui(page, 'properties'), 'Add widget').click();
    const library = page.getByRole('dialog', { name: 'Widget library' });
    const search = library.getByRole('searchbox');
    await search.fill('timezones');
    await library.getByRole('combobox', { name: 'Category', exact: true }).selectOption({ label: 'Time and planning' });
    await capture(page, 'library-description-and-category');
    await button(library, 'Clock').click();
    await button(library, 'Back to types').click();
    assert.equal(await search.inputValue(), 'timezones');
    assert.equal(await library.getByRole('combobox', { name: 'Category', exact: true }).inputValue(), 'Time and planning');
    await button(library, 'Cancel').click();
    await helpers.selectItem(page, 'Afternoon clock, clock', ['Hearth review', 'Column 1 · medium']);
    const clock = layout.getByRole('button', { name: 'Afternoon clock, clock', exact: true });
    await clock.locator('..').getByRole('button', { name: 'Actions for Afternoon clock', exact: true }).click();
    const clockMenu = page.getByRole('group', { name: 'Afternoon clock', exact: true });
    assert.equal(await clockMenu.getByRole('combobox', { name: 'Group consecutive widgets', exact: true }).count(), 0);
    for (const removed of ['Move widget to', 'Move consecutive widgets', 'Duplicate widget', 'Duplicate widget to']) {
        assert.equal(await button(clockMenu, removed).count(), 0);
    }
    await button(clockMenu, 'Add widget after').click();
    await button(library, 'Clock').click();
    await button(library, 'Stage creation').click();
    await button(page, 'Review & apply').click();
    assert.match(await ui(page, 'review').innerText(), /Add clock directly after Afternoon clock/);
    await capture(page, 'review-add-widget-after');
    await page.keyboard.press('Escape');
    await discard(page);
    assert.equal(await page.getByRole('combobox', { name: 'Group consecutive widgets', exact: true }).count(), 0);
    await page.getByRole('searchbox', { name: 'Find properties', exact: true }).fill('missing test field');
    await helpers.selectItem(page, 'Evening clock, clock', ['Hearth review', 'Column 1 · medium']);
    assert.equal(await ui(page, 'property-search').inputValue(), '');
}

async function crossPageCopy(page, directory, helpers) {
    const config = path.join(directory, 'config');
    const files = ['glance.yml', 'hearth.yml', 'editor-refinement.yml'].map(file => path.join(config, file));
    const read = () => Promise.all(files.map(file => fs.readFile(file, 'utf8')));
    const original = await read();
    await choose(page, 'Default', 'Hearth review');
    await helpers.selectItem(page, 'Afternoon clock, clock', ['Hearth review', 'Column 1 · medium']);
    await button(ui(page, 'properties'), 'Duplicate widget to').click();
    const destination = ui(page, 'destination');
    await destination.getByRole('searchbox').fill('Review transfer target');
    await button(destination, 'Review transfer target / Bottom widgets').click();
    await button(destination, 'Stage copy').click();
    await button(page, 'Review & apply').click();
    const review = ui(page, 'review');
    assert.match(await review.innerText(), /Copy Afternoon clock from Default \/ Hearth review \/ Column 1 to the end of Default \/ Review transfer target \/ Bottom widgets/);
    assert.match(await review.innerText(), /original widgets stay in place/);
    assert.deepEqual(await read(), original);
    await capture(page, 'review-cross-page-copy');
    await button(review, 'Apply changes').click();
    await page.getByText('Changes applied.', { exact: true }).waitFor();
    await editable(page);
    const copied = original[2].replace('      title: Original target clock\n',
        '      title: Original target clock\n    - type: clock\n      title: Afternoon clock\n');
    assert.deepEqual(await read(), [...original.slice(0, 2), copied]);
    await choose(page, 'Default', 'Review transfer target');
    await helpers.selectItem(page, 'Afternoon clock, clock', ['Review transfer target', 'Bottom widgets']);
    await button(ui(page, 'properties'), 'Remove widget').click();
    await helpers.submitReview(page, button(page, 'Review & apply'));
    await page.getByText('Changes applied.', { exact: true }).waitFor();
    await editable(page);
    assert.deepEqual(await read(), original);
}

async function structuralOrder(page, directory, helpers) {
    const config = path.join(directory, 'config');
    const root = path.join(config, 'glance.yml');
    const included = path.join(config, 'editor-refinement.yml');
    const first = path.join(config, 'reorder-first.yml');
    const second = path.join(config, 'reorder-second.yml');
    const baseline = await fs.readFile(root, 'utf8');
    const parent = await fs.readFile(included, 'utf8');
    const leaves = await Promise.all([first, second].map(file => fs.readFile(file, 'utf8')));
    const apply = async () => {
        await helpers.submitReview(page, button(page, 'Review & apply'));
        await page.getByText('Changes applied.', { exact: true }).waitFor();
        await editable(page);
    };
    const menuAction = async (scope, name, action) => {
        await scope.getByRole('button', { name: 'Actions for ' + name, exact: true }).click();
        await page.locator('[data-inspector-item-actions]:popover-open').getByRole('button', { name: action, exact: true }).click();
        await apply();
    };
    await choose(page, 'Scale', 'Scale page 1');
    await helpers.selectItem(page, 'Scale');
    const members = page.getByRole('region', { name: 'Pages in this dashboard' });
    await members.getByRole('button', { name: 'Add page', exact: true }).waitFor();
    await menuAction(members, 'Scale page 2', 'Move page up');
    assert.equal(await fs.readFile(root, 'utf8'), baseline.replace('[scale-page-1, scale-page-2,', '[scale-page-2, scale-page-1,'));
    await helpers.selectItem(page, 'Scale');
    await menuAction(members, 'Scale page 2', 'Move page down');
    assert.equal(await fs.readFile(root, 'utf8'), baseline);
    await helpers.selectItem(page, 'Scale');
    await members.getByRole('combobox', { name: 'Reference existing page', exact: true }).selectOption({ label: 'Review transfer target' });
    await apply();
    assert.equal(await fs.readFile(root, 'utf8'), baseline.replace('large-collections, reorder-sources]', 'large-collections, reorder-sources, "review-transfer-target"]'));
    await helpers.selectItem(page, 'Scale');
    await menuAction(members, 'Review transfer target', 'Remove from dashboard');
    assert.equal(await fs.readFile(root, 'utf8'), baseline);
    await choose(page, 'Scale', 'Reorder sources');
    await menuAction(ui(page, 'layout'), 'Reorder first', 'Move down');
    assert.equal(await fs.readFile(included, 'utf8'), parent.replace('$include: reorder-first.yml\n\n        $include: reorder-second.yml', '$include: reorder-second.yml\n\n        $include: reorder-first.yml'));
    await menuAction(ui(page, 'layout'), 'Reorder first', 'Move up');
    assert.equal(await fs.readFile(included, 'utf8'), parent);
    assert.deepEqual(await Promise.all([first, second].map(file => fs.readFile(file, 'utf8'))), leaves);
    assert.equal(await fs.readFile(root, 'utf8'), baseline);
    console.log('Dashboard membership and included widget reordering restored exact source bytes.');
}

async function collectionInteractions(page, directory, helpers) {
    await choose(page, 'Scale', 'Large collections');
    const targetFile = path.join(directory, 'config/editor-refinement.yml');
    const original = await fs.readFile(targetFile, 'utf8');
    const applyAction = async (choice, expected, wording) => {
        await choice.click();
        await button(page, 'Review & apply').click();
        const review = ui(page, 'review');
        assert.match(await review.innerText(), wording);
        const confirmation = review.getByRole('checkbox');
        if (await confirmation.count()) await confirmation.check();
        await button(review, 'Apply changes').click();
        await page.getByText('Changes applied.', { exact: true }).waitFor();
        await editable(page);
        assert.equal(await fs.readFile(targetFile, 'utf8'), expected);
    };
    const showActions = async row => {
        const trigger = row.locator(':scope > summary > .inspector-context-trigger');
        const wasOpen = await row.evaluate(node => node.open);
        await trigger.click();
        assert.equal(await row.evaluate(node => node.open), wasOpen, 'Action trigger changed collection disclosure');
        const menu = ui(page, 'item-actions');
        await menu.waitFor();
        return menu;
    };
    for (const [name, kind, collection, target] of [
        ['Collection bookmarks', 'bookmarks', 'links', 'Reference 32'],
        ['Collection monitor', 'monitor', 'sites', 'Service 16'],
    ]) {
        await helpers.selectItem(page, name + ', ' + kind, ['Large collections', 'Column 1 · full']);
        const filter = page.getByRole('searchbox', { name: 'Find ' + collection, exact: true });
        const section = filter.locator('..');
        assert.equal(await section.locator('[data-editor-handle]:not([data-editor-action])').count(), 0);
        await filter.fill(target);
        assert.equal(await section.locator(':scope > details:visible').count(), 1);
        const item = section.locator(':scope > details:visible');
        await item.locator('summary').click();
        const title = item.getByRole('textbox', { name: 'Title', exact: true });
        await title.fill(target + ' updated');
        await title.press('Tab');
        assert.equal(await ui(page, 'pending-count').textContent(), '1 pending');
        await capture(page, 'collection-filter-' + kind);
        await discard(page);
        await title.waitFor();
        assert.equal(await title.inputValue(), target);
        assert.equal(await filter.inputValue(), target);
        assert.equal(await fs.readFile(targetFile, 'utf8'), original);
        for (const value of [target + ' updated', target]) {
            await title.fill(value);
            await title.press('Tab');
            await helpers.submitReview(page, button(page, 'Review & apply'));
            await page.getByText('Changes applied.', { exact: true }).waitFor();
            await editable(page);
            await title.waitFor();
            assert.equal(await fs.readFile(targetFile, 'utf8'),
                original.replace('title: "' + target + '"\n', 'title: "' + value + '"\n'));
        }
        if (kind === 'bookmarks') {
            const source = index => '                - title: "Reference ' + index + '"\n' +
                '                  url: https://example.test/reference/' + index + '\n';
            await applyAction(button(await showActions(item), 'Move up · Reference 32'),
                original.replace(source(31) + source(32), source(32) + source(31)), /Place Reference 32 before Reference 31/);
            await applyAction(button(await showActions(item), 'Move down · Reference 32'), original, /Place Reference 32 after Reference 31/);
            const actions = await showActions(item);
            // Reordering can preserve an opaque URL verbatim. Duplicating
            // would create a new value and is unavailable for that source.
            assert.equal(await button(actions, 'Duplicate item · Reference 32').count(), 0);
            await page.keyboard.press('Escape');
        }
    }
    await helpers.selectItem(page, 'Collection clock, clock', ['Large collections', 'Column 1 · full']);
    const timezones = page.getByRole('region', { name: 'Timezones', exact: true });
    const entries = timezones.locator(':scope > details').filter({ hasText: 'Primary clock' });
    assert.equal(await entries.first().evaluate(node => node.open), false);
    const primary = '            - timezone: UTC\n              label: Primary clock\n';
    await applyAction(button(await showActions(entries.first()), 'Duplicate item · Primary clock'),
        original.replace(primary, primary + primary), /Copy Primary clock directly after the original/);
    const actions = await showActions(entries.last());
    await capture(page, 'collection-duplicate-timezone');
    await applyAction(button(actions, 'Remove item · Primary clock'), original, /Remove Primary clock/);
}

async function timeAction(action, page) {
    const before = performance.now();
    await action();
    await afterPaint(page);
    return Math.round(performance.now() - before);
}

async function measure(page, mobile, helpers) {
    const rows = [];
    await choose(page, 'Scale', 'Scale page 1');
    for (let index = 0; index < 6; index++) {
        const label = index % 2 ? 'Scale page 1' : 'Scale page 2';
        const response = page.waitForResponse(reply => reply.url().includes('/editor?scope='));
        const from = performance.now();
        await choose(page, 'Scale', label);
        const reply = await response;
        await afterPaint(page);
        const timing = reply.request().timing();
        const { fields } = await reply.json();
        const total = Math.round(performance.now() - from);
        rows.push({ operation: 'page transition', total,
            requestMs: Math.round(timing.responseEnd - timing.requestStart),
            firstByteMs: Math.round(timing.responseStart - timing.requestStart),
            fields: fields.length, bytes: (await reply.body()).length });
    }
    const treeTools = page.getByRole('group', { name: 'Tree controls' });
    const pane = name => page.locator('[data-panel-target="' + name + '"]');
    if (mobile) await pane('structure').click();
    for (let index = 0; index < 5; index++) {
        for (const name of ['Expand all', 'Collapse all']) {
            rows.push({ operation: 'Tree ' + name.toLowerCase(), total: await timeAction(() => button(treeTools, name).click(), page) });
        }
    }
    const search = ui(page, 'tree-search');
    for (let index = 1; index <= 5; index++) {
        if (mobile) await pane('structure').click();
        const name = 'Scale clock 1-2-' + index;
        rows.push({ operation: 'Tree search', total: await timeAction(() => search.fill(name), page) });
        const match = page.getByRole('treeitem', { name: name + ', clock', exact: true });
        rows.push({ operation: 'Select search result', total: await timeAction(() => match.press('Enter'), page) });
    }
    if (mobile) await pane('structure').click();
    await search.fill('');
    if (mobile) await pane('layout').click();
    const disclosure = page.getByRole('group', { name: 'Layout disclosure' });
    if (await disclosure.isVisible()) {
        const last = ui(page, 'layout').getByRole('button', { name: 'Scale clock 1-10-20, clock', exact: true });
        for (let index = 0; index < 5; index++) {
            rows.push({ operation: 'Layout expand all', total: await timeAction(async () => {
                await button(disclosure, 'Expand all').click();
                await last.waitFor();
            }, page) });
            if (!index && process.env.GLANCE_EDITOR_SCREENSHOTS) {
                await capture(page, 'editable-scale-' + page.viewportSize().width);
            }
            rows.push({ operation: 'Layout collapse all', total: await timeAction(async () => {
                await button(disclosure, 'Collapse all').click();
                await last.waitFor({ state: 'hidden' });
            }, page) });
        }
    }
    const branch = ui(page, 'layout').getByRole('button', { name: 'Scale group 2, group', exact: true })
        .locator('xpath=../following-sibling::details[1]');
    if (await branch.getAttribute('open') !== null) await branch.locator('summary').click();
    for (let index = 0; index < 5; index++) {
        rows.push({ operation: 'Layout expand one group', total: await timeAction(async () => {
            await branch.locator('summary').click();
            await branch.getByRole('button', { name: 'Scale clock 1-2-20, clock', exact: true }).waitFor();
        }, page) });
        await branch.locator('summary').click();
    }
    await choose(page, 'Scale', 'Large collections');
    for (const [name, kind, collection, target] of [
        ['Collection bookmarks', 'bookmarks', 'links', 'Reference 32'],
        ['Collection monitor', 'monitor', 'sites', 'Service 16'],
    ]) {
        for (let index = 0; index < 5; index++) {
            await helpers.selectItem(page, 'Large collections');
            rows.push({ operation: 'Select large ' + kind, total: await timeAction(() =>
                helpers.selectItem(page, name + ', ' + kind, ['Large collections', 'Column 1 · full']), page) });
            const scope = ui(page, 'properties').getByRole('region', { name: collection[0].toUpperCase() + collection.slice(1), exact: true });
            const filter = page.getByRole('searchbox', { name: 'Find ' + collection, exact: true });
            const mounted = await scope.locator('[data-editor-handle]').count();
            rows.push({ operation: 'Mounted ' + kind + ' controls', count: mounted });
            if (await filter.isVisible()) {
                rows.push({ operation: 'Filter ' + kind, total: await timeAction(() => filter.fill(target), page) });
                await filter.clear();
            }
        }
    }
    await choose(page, 'Default', 'Editor fixture');
    await helpers.selectItem(page, 'Editor fixture');
    for (let index = 0; index < 5; index++) {
        rows.push({ operation: 'Stage and open Review', total: await timeAction(async () => {
            await page.getByRole('combobox', { name: 'Width', exact: true }).selectOption('wide');
            await button(page, 'Review & apply').click();
            await ui(page, 'review').waitFor();
        }, page) });
        await button(ui(page, 'review'), 'Back to settings').click();
        await discard(page);
    }
    console.log('Editable scale samples', JSON.stringify({ viewport: page.viewportSize(), samples: rows }));
}

async function run({ browser, directory, base, workspace, signIn, ...helpers }) {
    const measureOnly = process.env.GLANCE_EDITOR_MEASURE_ONLY === '1';
    for (const mobile of [false, true]) {
        const context = await browser.newContext({ ignoreHTTPSErrors: true, hasTouch: mobile,
            viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 900 } });
        try {
            if (process.env.GLANCE_EDITOR_AXE) await context.addInitScript({ path: process.env.GLANCE_EDITOR_AXE });
            await signIn(context, 'fixture-layout-writer', base);
            const page = await context.newPage();
            const errors = [];
            page.on('pageerror', error => errors.push(error.message));
            assert.equal((await page.goto(base + workspace)).status(), 200);
            await editable(page);
            if (measureOnly) await measure(page, mobile, helpers);
            else {
                if (!mobile) await draftRecovery(page, directory, helpers);
                await managementRestrictions(page, helpers);
                await workspaceInteractions(page, helpers, mobile);
                if (!mobile) {
                    await crossPageCopy(page, directory, helpers);
                    await collectionInteractions(page, directory, helpers);
                    await structuralOrder(page, directory, helpers);
                }
            }
            assert.deepEqual(errors, []);
        } finally {
            await context.close();
        }
    }
    console.log(measureOnly ? 'Editable 800-widget scale measurements complete.' :
        'Scoped draft recovery, structural review, collection filtering and responsive navigator acceptance passed.');
}

if (require.main === module) prepare(process.argv[2]).catch(error => {
    console.error(error);
    process.exitCode = 1;
});

module.exports = { run };
