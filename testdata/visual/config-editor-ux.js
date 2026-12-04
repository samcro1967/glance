const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');

async function run({ browser, directory, base, workspace, signIn, selectItem, screenshot, submitReview }) {
    const baseline = process.env.GLANCE_EDITOR_UX_BASELINE === '1';
    const previous = process.env.GLANCE_EDITOR_UX_PRECORRECTION === '1';
    const fixture = path.join(directory, 'config/hearth.yml');
    const original = await fs.readFile(fixture, 'utf8');
    const sharedPath = path.join(directory, 'config/hearth-shared.yml');
    const shared = await fs.readFile(sharedPath, 'utf8');
    const viewports = [
        ['desktop-wide', 1920, 1032], ['desktop-compact', 1280, 800],
        ['tablet-landscape', 1024, 768], ['tablet-portrait', 820, 1010], ['mobile', 390, 844],
    ].flatMap(([name, width, height]) => [false, true].map(light => [name + (light ? '-light' : '-dark'), width, height, light]));
    // The 1440px dark run edits the fixture. Keep it last so comparisons use the same accepted configuration.
    viewports.push(['desktop-light', 1440, 900, true], ['desktop-dark', 1440, 900, false]);
    for (const [name, width, height, light] of viewports) {
        const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width, height }, hasTouch: width < 1100 });
        try {
            assert.equal(await fs.readFile(fixture, 'utf8'), original);
            await signIn(context, 'fixture-layout-writer');
            if (light) await context.addCookies([{ name: 'theme', value: 'daylight', url: base }]);
            const page = await context.newPage();
            const samples = {};
            const started = performance.now();
            await page.goto(base + workspace);
            const response = await context.request.get(base + '/api/config-inspector/snapshot');
            assert.equal(response.status(), 200);
            const { snapshot } = await response.json();
            assert.ok(!JSON.stringify(snapshot).includes('synthetic-hearth-marker'), 'Protected provider value leaked in the snapshot');
            const hearth = snapshot.pages.findIndex(item => item.label === 'Hearth review');
            assert.notEqual(hearth, -1, 'Hearth page is absent from ' + snapshot.pages.map(item => item.label).join(', '));
            const dashboard = snapshot.dashboards.findIndex(item => item.pages.includes(hearth));
            assert.notEqual(dashboard, -1, 'Hearth dashboard membership is missing');
            await page.getByLabel('Configuration', { exact: true }).selectOption(String(dashboard));
            await page.getByLabel('Page', { exact: true }).selectOption(String(hearth));
            const mode = page.locator('[data-inspector-mode][data-display="editable"]');
            await mode.waitFor();
            samples.readyMs = Math.round(performance.now() - started);
            const layout = page.locator('[data-inspector-layout]');
            const pane = section => page.locator('[data-panel-target="' + section + '"]');
            const showLayout = async () => { if (width < 1100) await pane('layout').click(); };
            const capture = id => screenshot(page, 'hearth-' + name + '-' + id + '.png');
            const review = page.getByRole('button', { name: 'Review & apply', exact: true });
            const apply = async captureName => {
                await submitReview(page, review, captureName);
                await page.getByText('Changes applied.', { exact: true }).waitFor();
                await mode.waitFor();
            };
            await showLayout();
            assert.equal(await page.locator('meta[name="color-scheme"]').getAttribute('content'), light ? 'light' : 'dark');
            assert.deepEqual(await layout.locator('.inspector-columns > [data-width]').evaluateAll(columns =>
                columns.map(column => column.dataset.width)), ['medium', 'medium', 'medium']);
            const geometry = await page.locator('[data-inspector-workspace]').evaluate(workspace => {
                const widths = [...workspace.querySelectorAll('[data-panel-name]')].map(panel => Math.round(panel.getBoundingClientRect().width));
                return { workspace: workspace.clientWidth, widths };
            });
            if (!baseline && !previous && width >= 1100) {
                const [structure, layoutWidth, properties] = geometry.widths;
                const total = structure + layoutWidth + properties;
                assert.ok(Math.abs(structure / total - 0.18) < 0.03, JSON.stringify(geometry));
                assert.ok(Math.abs(layoutWidth / total - 0.60) < 0.03, JSON.stringify(geometry));
                assert.ok(Math.abs(properties / total - 0.22) < 0.03, JSON.stringify(geometry));
            }
            if (!baseline && !previous && width >= 740) {
                assert.equal(await layout.locator('.inspector-columns').evaluate(element =>
                    getComputedStyle(element).flexDirection), width >= 1100 ? 'row' : 'column');
            }
            if (!baseline && !previous) {
                const chrome = await page.evaluate(() => {
                    const style = (node, keys) => {
                        const computed = getComputedStyle(node);
                        return keys.map(key => computed[key]);
                    };
                    const samples = (selector, keys) => [...document.querySelectorAll(selector)].map(node => style(node, keys));
                    const controls = ['borderTopColor', 'borderTopWidth', 'borderTopStyle', 'borderTopLeftRadius',
                        'fontSize', 'lineHeight', 'paddingTop', 'paddingLeft', 'minHeight'];
                    // Layout intentionally has its own canvas surface; Structure and
                    // Settings share the ordinary panel surface. Resolve each theme
                    // token through the browser rather than compare color spellings.
                    const surfaces = [...document.querySelectorAll('.inspector-panel[data-panel-name]')].map(panel => {
                        const probe = document.createElement('span');
                        const name = panel.dataset.panelName;
                        probe.hidden = true;
                        probe.style.backgroundColor = name === 'layout' ? 'var(--editor-canvas)' : 'var(--editor-surface)';
                        panel.append(probe);
                        const actual = getComputedStyle(panel).backgroundColor;
                        const expected = getComputedStyle(probe).backgroundColor;
                        probe.remove();
                        return { name, actual, expected };
                    });
                    return {
                        toolbar: samples('.inspector-structure-tools button, .inspector-layout-disclosure button', controls.concat('backgroundColor')),
                        // The two pane searches reserve leading space for their glyph.
                        // Other shared input styling must still match the dialog fields.
                        fields: samples('#inspector-tree-search, #inspector-property-search, #inspector-widget-search, #inspector-include-name',
                            controls.filter(key => key !== 'paddingLeft').concat('backgroundColor')),
                        searchPadding: samples('#inspector-tree-search, #inspector-property-search', ['paddingInlineStart']),
                        surfaces,
                        headings: samples('.inspector-panel-title', ['fontSize', 'fontWeight', 'color', 'paddingTop', 'paddingLeft']),
                        touch: Number.parseFloat(getComputedStyle(document.querySelector('[data-inspector-refresh]')).minHeight),
                    };
                });
                for (const [kind, values] of Object.entries(chrome)) {
                    if (kind === 'touch' || kind === 'surfaces') continue;
                    assert.ok(values.length > 1, name + ' missing ' + kind + ' style samples');
                    assert.ok(values.every(value => JSON.stringify(value) === JSON.stringify(values[0])),
                        name + ' inconsistent ' + kind + ': ' + JSON.stringify(values));
                }
                assert.deepEqual(chrome.surfaces.map(surface => surface.name).sort(), ['layout', 'properties', 'structure']);
                for (const { name: paneName, actual, expected } of chrome.surfaces) {
                    assert.notEqual(expected, 'rgba(0, 0, 0, 0)', name + ' unresolved ' + paneName + ' surface token');
                    assert.equal(actual, expected, name + ' incorrect ' + paneName + ' surface');
                }
                assert.equal(chrome.searchPadding.length, 2);
                assert.ok(chrome.searchPadding.every(([padding]) => Number.parseFloat(padding) >= 26),
                    name + ' search glyph overlaps text');
                if (width < 740) assert.ok(chrome.touch >= 44, name + ' touch target too small');
            }
            await capture('workspace');
            if (width < 740) {
                await pane('structure').click();
                await capture('structure');
            }
            const longTitle = 'A long family schedule title that should remain readable in a very narrow nested panel';
            const selectionStart = performance.now();
            await selectItem(page, longTitle + ', clock', [
                'Hearth review', 'Column 1 · medium', 'Recipes and routines, group',
                'Morning routine, group', 'Daily reading and notes, group',
            ]);
            if (!baseline && width >= 1100) {
                assert.equal(await page.locator('[data-inspector-properties] .inspector-icon-preview').textContent(), '🕒');
            }
            await showLayout();
            if (!baseline) {
                if (width < 1100) await pane('structure').click();
                await page.getByRole('group', { name: 'Tree controls' }).getByRole('button', { name: 'Expand all', exact: true }).click();
                await showLayout();
                // Open the busy column's other branches in YAML order, as in the operator recording.
                for (const title of ['Meal planning and household notes', 'Family calendar and routines',
                    'Evening reading and the week ahead', 'Household scheduling tools',
                    'Outdoors, hobbies and family projects', 'Reference material and long-running projects']) {
                    const card = layout.getByRole('button', { name: new RegExp('^' + title + ', ') });
                    const details = card.locator('xpath=../following-sibling::details[1]');
                    if (await details.getAttribute('open') === null) await details.locator('summary').click();
                }
                await layout.evaluate(pane => {
                    pane.scrollTop = 0;
                    window.scrollTo({ top: 0, behavior: 'instant' });
                });
            }
            const longCard = layout.getByRole('button', { name: longTitle + ', clock', exact: true });
            await longCard.waitFor();
            samples.selectionMs = Math.round(performance.now() - selectionStart);
            assert.equal(await longCard.getAttribute('title'), baseline ? null : longTitle);
            if (!baseline) {
                assert.equal(await longCard.locator('.inspector-card-title').evaluate(element =>
                    getComputedStyle(element).whiteSpace), 'nowrap');
                if (!previous) {
                    assert.equal(await longCard.locator('.inspector-card-title').evaluate(element =>
                        getComputedStyle(element).textOverflow), 'ellipsis');
                }
                if (!previous) {
                    const contrast = await longCard.locator('small').evaluate(label => {
                        const card = label.closest('button');
                        const canvas = document.createElement('canvas').getContext('2d');
                        const luminance = color => {
                            canvas.clearRect(0, 0, 1, 1);
                            canvas.fillStyle = color;
                            canvas.fillRect(0, 0, 1, 1);
                            const pixels = [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3);
                            return pixels.map(channel => channel / 255)
                                .map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4)
                                .reduce((sum, value, i) => sum + value * [0.2126, 0.7152, 0.0722][i], 0);
                        };
                        const text = luminance(getComputedStyle(label).color);
                        const surface = luminance(getComputedStyle(card).backgroundColor);
                        return (Math.max(text, surface) + 0.05) / (Math.min(text, surface) + 0.05);
                    });
                    assert.ok(contrast >= 4.5, name + ' selected type contrast: ' + contrast);
                    samples.selectedTypeContrast = Number(contrast.toFixed(2));
                }
                assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
                if (!previous && width >= 1100) {
                    const treeTitle = page.getByRole('treeitem', { name: longTitle + ', clock', exact: true }).locator('.inspector-tree-text').first();
                    const titleWidth = (await treeTitle.boundingBox()).width;
                    assert.ok(titleWidth >= 96, 'Nested title has only ' + titleWidth + ' px to wrap by words');
                }
                if (width < 740) assert.equal(await layout.locator('.inspector-columns').evaluate(element =>
                    getComputedStyle(element).flexDirection), 'column');
            }
            if (!baseline && !previous) {
                assert.equal(await layout.locator('.inspector-layout-row > .inspector-context-trigger').count(), 0, 'Ordinary rows use the selected-item toolbar');
                assert.equal(await page.locator('[data-inspector-outline] .inspector-tree-row[data-tree-container]').evaluateAll(rows => rows.every(row => getComputedStyle(row, '::before').content === 'none')), true, 'Structure must not repeat Layout container surfaces');
            }
            await capture('nested');
            const layoutMetrics = await layout.evaluate(pane => ({ height: pane.scrollHeight,
                fullRows: [...pane.querySelectorAll('.inspector-card')].filter(card => {
                    const box = card.getBoundingClientRect();
                    const bounds = pane.getBoundingClientRect();
                    return box.height && box.top >= Math.max(bounds.top, 0) && box.bottom <= Math.min(bounds.bottom, innerHeight);
                }).length,
            }));
            console.log('Hearth layout', JSON.stringify({ baseline, previous, viewport: name, geometry, layoutMetrics, ...samples }));
            if (baseline) continue;
            if (width >= 740) {
                if (width >= 1100) {
                    const structure = page.locator('[data-inspector-side="structure"]');
                    const settings = page.locator('[data-inspector-side="properties"]');
                    await structure.click();
                    await settings.click();
                    assert.equal(await layout.locator('.inspector-columns').evaluate(element =>
                        getComputedStyle(element).flexDirection), 'row');
                    await capture('maximized');
                    assert.equal(await page.locator('#inspector-properties-panel').isVisible(), false);
                    if (name === 'desktop-dark') {
                        await page.setViewportSize({ width: 390, height: 844 });
                        await pane('properties').click();
                        await page.locator('#inspector-properties-panel').waitFor();
                        await page.setViewportSize({ width, height });
                        await settings.waitFor();
                        assert.equal(await settings.getAttribute('aria-pressed'), 'false');
                    }
                    await structure.click();
                    await settings.click();
                    assert.equal(await page.locator('#inspector-properties-panel').isVisible(), true);
                }
            } else {
                await pane('properties').click();
                await page.getByRole('searchbox', { name: 'Find properties', exact: true }).fill('title');
                if (!previous && !baseline) assert.equal(await page.getByRole('combobox', { name: 'Group consecutive widgets', exact: true }).count(), 0);
                await capture('property-search');
            }
            if (previous) continue;
            if (name !== 'desktop-dark') continue;
            const settings = page.locator('[data-inspector-properties]');
            const structurePanel = page.locator('#inspector-structure-panel');
            const settingsPanel = page.locator('#inspector-properties-panel');
            const visiblePanels = page.getByRole('group', { name: 'Visible panels' });
            const structureToggle = visiblePanels.getByRole('button', { name: 'Structure pane', exact: true });
            const propertiesToggle = visiblePanels.getByRole('button', { name: 'Settings pane', exact: true });
            const structureDivider = page.getByRole('separator', { name: 'Resize Structure' });
            const settingsDivider = page.getByRole('separator', { name: 'Resize settings' });
            await structureDivider.press('ArrowRight');
            await settingsDivider.press('Home');
            assert.equal(await settingsDivider.getAttribute('aria-valuenow'), '250');
            const splitter = await structureDivider.boundingBox();
            await page.mouse.move(splitter.x + splitter.width / 2, splitter.y + splitter.height / 2);
            await page.mouse.down();
            await page.mouse.move(splitter.x + splitter.width / 2 + 24, splitter.y + splitter.height / 2);
            await page.mouse.up();
            const sizedStructure = (await structurePanel.boundingBox()).width;
            assert.ok(sizedStructure > geometry.widths[0] + 16);
            await structureToggle.press('Space');
            assert.equal(await structurePanel.isVisible(), false);
            assert.equal(await settingsPanel.isVisible(), true);
            assert.equal(await structureDivider.isVisible(), false);
            await propertiesToggle.press('Space');
            assert.equal(await settingsPanel.isVisible(), false);
            await propertiesToggle.press('Space');
            await capture('layout-with-narrow-properties');
            await propertiesToggle.click();
            await propertiesToggle.click();
            assert.equal(await structurePanel.isVisible(), false);
            assert.equal(await settingsPanel.isVisible(), true);
            await page.reload();
            await mode.waitFor();
            assert.equal(await structureToggle.getAttribute('aria-pressed'), 'false');
            assert.equal(await propertiesToggle.getAttribute('aria-pressed'), 'true');
            assert.equal(await settingsDivider.getAttribute('aria-valuenow'), '250');
            await structureToggle.click();
            assert.equal((await structurePanel.boundingBox()).width, sizedStructure);
            const groupCard = layout.getByRole('button', { name: 'Recipes and routines, group', exact: true });
            const management = page.locator('[data-layout-management]');
            await groupCard.click();
            await management.getByRole('button', { name: 'Add member', exact: true }).click();
            await page.getByRole('dialog', { name: 'Widget library', exact: true }).getByRole('button', { name: 'Cancel' }).click();
            assert.equal(await fs.readFile(fixture, 'utf8'), original);
            await propertiesToggle.click();
            assert.equal(await settingsPanel.isVisible(), false);
            await groupCard.click();
            assert.equal(await settingsPanel.isVisible(), false);
            await propertiesToggle.click();
            assert.equal(await settingsPanel.isVisible(), true);
            assert.equal(await page.locator('#inspector-selection').textContent(), 'Recipes and routines');
            for (const [label, id] of [['Recipes and routines, group', 'group-menu'],
                ['Column 1 · medium', 'column-menu']]) {
                await layout.getByRole('button', { name: label, exact: true }).click();
                await management.waitFor();
                await capture(id);
            }
            const focusColumn = page.getByRole('button', { name: 'Focus Column 1 · medium', exact: true });
            await focusColumn.click();
            assert.equal(await focusColumn.getAttribute('aria-pressed'), 'true');
            await capture('focused-column');
            await page.getByRole('button', { name: 'Focus Column 3 · medium', exact: true }).click();
            assert.equal(await layout.locator('[data-column-focus] .inspector-region[data-width]').count(), 1);
            assert.equal(await layout.getByText('Empty region', { exact: true }).count(), 1);
            assert.equal(await layout.evaluate(pane => pane.scrollTop), 0);
            await page.getByRole('button', { name: 'All columns', exact: true }).click();
            assert.equal(await layout.locator('.inspector-columns > [data-width]').count(), 3);
            const split = layout.locator('details[data-layout-kind="split-column"]');
            await split.locator('summary').click();
            // Nested members are populated asynchronously by the disclosure toggle.
            const memberBlocks = split.locator('[data-columns] > .inspector-card-block');
            await memberBlocks.nth(0).waitFor({ state: 'visible' });
            await memberBlocks.nth(1).waitFor({ state: 'visible' });
            const splitMembers = await split.locator('[data-columns] > .inspector-card-block').evaluateAll(blocks =>
                blocks.map(block => ({ x: block.offsetLeft, y: block.offsetTop })));
            assert.equal(splitMembers.length, 2);
            assert.ok(splitMembers[0].x < splitMembers[1].x && splitMembers[0].y === splitMembers[1].y);
            await capture('split-members');
            await selectItem(page, 'Afternoon clock, clock', ['Hearth review', 'Column 1 · medium']);
            await layout.getByRole('button', { name: 'Afternoon clock, clock', exact: true }).click();
            await management.getByRole('button', { name: 'Add widget after', exact: true }).waitFor();
            assert.equal(await management.getByRole('button', { name: 'Add to Timezones', exact: true }).count(), 0);
            await capture('widget-menu');
            await focusColumn.click();
            assert.equal(await settings.getByRole('combobox', { name: 'Group consecutive widgets', exact: true }).count(), 0);
            // Retired cross-container transfers must never reappear in either pane.
            for (const removed of ['Move consecutive widgets', 'Move widget to',
                'Duplicate widget', 'Duplicate widget to']) {
                assert.equal(await settings.getByRole('button', { name: removed, exact: true }).count(), 0);
                assert.equal(await management.getByRole('button', { name: removed, exact: true }).count(), 0);
            }
            await layout.getByRole('button', { name: 'Afternoon clock, clock', exact: true }).click();
            const draftStarted = performance.now();
            await management.getByRole('button', { name: 'Add widget after', exact: true }).click();
            const library = page.getByRole('dialog', { name: 'Widget library' });
            await library.getByRole('button', { name: 'Clock', exact: true }).click();
            await library.getByRole('button', { name: 'Stage creation', exact: true }).click();
            await layout.locator('[data-draft-widget]').first().waitFor();
            samples.draftMs = Math.round(performance.now() - draftStarted);
            await capture('add-after-draft');
            await page.getByRole('button', { name: 'Undo', exact: true }).click();
            assert.equal(await layout.locator('[data-draft-widget]').count(), 0);
            await page.getByRole('button', { name: 'Redo', exact: true }).click();
            await layout.locator('[data-draft-widget]').first().waitFor();
            await capture('redo');
            assert.equal(await fs.readFile(fixture, 'utf8'), original);
            await page.getByRole('button', { name: 'Discard', exact: true }).click();
            await page.getByRole('dialog', { name: 'Discard draft?' })
                .getByRole('button', { name: 'Discard draft', exact: true }).click();
            assert.equal(await fs.readFile(fixture, 'utf8'), original);
            // Ungrouping remains available independently of the retired bulk grouping action.
            const moved = await fs.readFile(fixture, 'utf8');
            const wrapper = '        - type: group\n          title: Household links and quiet evening tools\n          widgets:\n';
            const children = '            - type: clock\n              title: Evening activity planner\n            - type: calendar\n            - type: clock\n              title: Family quiet hours\n';
            const ungrouped = moved.replace(wrapper + children, children.replace(/^ {4}/gm, ''));
            assert.notEqual(ungrouped, moved);
            await selectItem(page, 'Household links and quiet evening tools, group', ['Hearth review', 'Column 2 · medium']);
            await management.getByRole('button', { name: 'Ungroup', exact: true }).click();
            await capture('ungroup-draft');
            await apply();
            assert.equal(await fs.readFile(fixture, 'utf8'), ungrouped);
            assert.equal(await fs.readFile(sharedPath, 'utf8'), shared);
            console.log('Hearth draft timings', JSON.stringify(samples));
        } finally {
            await context.close();
        }
    }
    console.log('Hearth layout qualified at twelve viewport/theme combinations.' +
        (baseline || previous ? '' : ' Reversible previews and ungrouping preserved source bytes.'));
}

module.exports = { run };
