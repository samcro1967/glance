import assert from 'node:assert/strict';
import test from 'node:test';
import { columnLayoutLabel, collectionActionLabel, collectionItemName, createInspectorEditor, dashboardInitialPageLabels, editorFieldKey, globalSettingSection, isStructuralField, localIconPreview, projectFooterPositions, reviewScalar, settingsCollections, settingsGroups, stagedFormLabel, structuralPresentation, widgetDisplayLabel } from '../../internal/glance/static/js/config-inspector-editor.js';

test('widget catalogs and Layout share canonical acronyms and retain established titles', () => {
    for (const [id, label] of [['rss', 'RSS'], ['custom-api', 'Custom API'], ['dns-stats', 'DNS Stats']]) {
        assert.equal(widgetDisplayLabel(id), label);
        assert.equal(widgetDisplayLabel(id, true), label);
    }
    assert.equal(widgetDisplayLabel('status-bar', true), 'Status Bar');
    assert.equal(widgetDisplayLabel('status-bar'), 'Status bar');
});

test('footer preview swaps verified neighboring positions without changing accepted values', () => {
    const positions = [1, 3, 5];
    assert.deepEqual([...projectFooterPositions(positions, 0, 'move-down')], [[0, 3], [1, 1]]);
    assert.deepEqual([...projectFooterPositions(positions, 2, 'move-up')], [[2, 3], [1, 5]]);
    assert.deepEqual(positions, [1, 3, 5]);
    assert.equal(projectFooterPositions(positions, 0, 'move-up'), undefined);
    assert.equal(projectFooterPositions(positions, 2, 'move-down'), undefined);
    assert.equal(projectFooterPositions(positions, 0, 'remove-widget'), undefined);
    assert.equal(projectFooterPositions([1, undefined], 0, 'move-down'), undefined);
    assert.equal(projectFooterPositions([1, 1], 0, 'move-down'), undefined);
});

test('structural titles share display metadata without modifying authoritative labels', () => {
    const column = { kind: 'section', label: 'Column 3 · medium' };
    assert.deepEqual(structuralPresentation(column), { title: 'Column 3', width: 'medium' });
    assert.equal(column.label, 'Column 3 · medium');
    const widget = (type, label = type) => ({ node: { kind: 'widget', type, label }, children: [] });
    const children = [widget('monitor', 'Monitoring'), widget('bookmarks', 'Quick Links')];
    assert.deepEqual(structuralPresentation(widget('group').node, children), {
        title: 'Monitoring, Quick Links', count: 2, type: undefined,
    });
    assert.equal(structuralPresentation(widget('stack', 'Recipes').node, children).title, 'Recipes');
    assert.equal(structuralPresentation(widget('group').node, [...children, widget('rss'), widget('clock')]).title, 'Monitoring, Quick Links +2');
    const inherited = { ...widget('docker-containers').node, fields: [{ name: 'title', state: 'inherited', value: 'Television and movies' }] };
    assert.equal(structuralPresentation(inherited).title, 'Television and movies');
    assert.equal(structuralPresentation({ ...inherited, fields: [{ name: 'title', state: 'source ambiguous' }] }).title, 'Docker containers');
    assert.equal(structuralPresentation(widget('docker-containers').node).title, 'Docker containers');
    assert.equal(structuralPresentation(widget('rss').node).title, 'RSS');
    assert.equal(structuralPresentation({ ...widget('rss').node, fields: [{ name: 'title', state: 'configured', value: 'rss' }] }).title, 'rss');
    assert.equal(structuralPresentation(widget('custom-api', 'Custom Title').node).type, 'Custom API');
    assert.equal(structuralPresentation({ kind: 'section', scope: 'page-theme', label: 'Page theme override' }).title, 'Page theme');
});

test('icon previews can use same-origin assets and Unicode without loading remote icons', () => {
    const endpoint = '/dashboard/api/config-inspector/editor';
    assert.deepEqual(localIconPreview('auto-invert /assets/clock.svg', endpoint), { src: '/dashboard/assets/clock.svg' });
    assert.deepEqual(localIconPreview('/assets/clock.svg', '/dashboard/api/config-inspector/snapshot'), { src: '/dashboard/assets/clock.svg' });
    assert.deepEqual(localIconPreview('twemoji:1f552', endpoint), { text: '🕒' });
    for (const value of ['https://example.test/icon.svg', '//example.test/icon.svg', '/assets/../clock.svg',
        '/assets/%2e%2e/clock.svg', 'si:google', 'twemoji:110000', 'twemoji:d800']) {
        assert.equal(localIconPreview(value, endpoint), undefined);
    }
});

test('initial dashboard column layouts have readable ordered labels', () => {
    assert.equal(columnLayoutLabel('full'), 'Full');
    assert.equal(columnLayoutLabel('small,full,small'), 'Small / Full / Small');
});

test('initial page selection and review can distinguish pages with the same name', () => {
    assert.deepEqual(dashboardInitialPageLabels([{ label: 'Hearth' }, { label: 'Bookmarks' }, { label: 'Hearth' }]),
        ['Hearth · Page 1', 'Bookmarks', 'Hearth · Page 3']);
});

test('staged forms describe the requested operation without calling every change creation', () => {
    for (const [property, label] of Object.entries({
        'create-dashboard': 'Stage creation', 'rename-page': 'Stage rename', 'rename-dashboard': 'Stage rename',
        'change-page-route': 'Stage route change', 'add-page-include': 'Stage include',
        'retarget-page-include': 'Stage target change', 'replace-provider-profile': 'Stage replacement',
        'create-page-include': 'Stage creation', 'append-widget': 'Stage creation',
    })) assert.equal(stagedFormLabel(property), label);
});

test('review distinguishes a blank override from omitted, zero and disabled', () => {
    assert.equal(reviewScalar(''), 'Empty string');
    assert.equal(reviewScalar(null), 'Not set');
    assert.equal(reviewScalar(false), 'Disabled');
    assert.equal(reviewScalar(0), '0');
});

test('global sections keep named settings and decoration schedules identifiable', () => {
    assert.equal(globalSettingSection('widget-defaults.types.rss.limit'), 'widget-defaults.types.rss.');
    assert.equal(globalSettingSection('widget-defaults.global.new-tab'), 'widget-defaults.global.');
    assert.equal(globalSettingSection('theme.presets.evening.header.radius'), 'theme.presets.evening.');
    assert.equal(globalSettingSection('theme.presets.add-named-entry'), '');
    assert.equal(editorFieldKey({scope: 'root-page-file', property: 'page-include-up', includeReference: 4,
        kind: 'action', value: false}, {}), 'root-file.4:page-include-up');
    const path = 'decorations.schedule[1]';
    const fields = Object.entries({theme: 'winter', start: '01-06', end: '01-14'})
        .map(([key, value]) => ({property: path + '.' + key, state: 'configured', value}));
    assert.equal(collectionItemName({path, fields}), 'Winter · 01-06–01-14');
});

test('settings group by authoritative metadata or the nested property path', () => {
    const fields = [
        { property: 'center-vertically', group: 'Layout' },
        { property: 'width', group: 'Layout' },
        { property: 'timezones[2].label' },
        { property: 'theme.Light', scope: 'global' },
    ];
    assert.deepEqual([...settingsGroups(fields)].map(([group, rows]) => [group, rows.map(row => row.name)]), [
        ['Layout', ['center-vertically', 'width']], ['Timezones 2', ['label']], ['', ['Light']],
    ]);
});

test('collection items keep configured and default controls, nested lists, and actions together', () => {
    const fields = [
        { property: 'title', value: 'Tech Links' },
        { property: 'groups[1].links[5].url', value: 'https://example.org' },
        { property: 'groups[1].links[5].title', value: 'ChatGPT' },
        { property: 'groups[1].links[1].same-tab', state: 'default' },
        { property: 'groups[1].links[5].same-tab', state: 'default' },
        { property: 'groups[1].links[5].remove-item', kind: 'action' },
        { property: 'groups[1].links.append-collection', kind: 'add-widget' },
        { property: 'groups[1].title', value: 'Documentation' },
        { property: 'groups[2].links.append-collection', kind: 'add-widget' },
    ];
    const model = settingsCollections(fields);
    assert.deepEqual(model.fields, [fields[0]]);
    const groups = model.collections.get('groups');
    const group = groups.items.get(1);
    const links = group.collections.get('groups[1].links');
    const item = links.items.get(5);
    assert.equal(collectionItemName(group), 'Documentation');
    assert.equal(collectionItemName(item), 'ChatGPT');
    assert.equal(collectionItemName(links.items.get(1)), undefined);
    assert.deepEqual(item.fields, [fields[1], fields[2], fields[4], fields[5]]);
    assert.deepEqual(links.actions, [fields[6]]);
    assert.equal(groups.items.get(2).collections.get('groups[2].links').items.size, 0);
    assert.deepEqual(settingsGroups(item.fields, item.path + '.').get('').map(row => row.name),
        ['url', 'title', 'same-tab', 'remove-item']);
});

const view = {
    pages: [{ children: [{ label: 'Head widgets' }, { label: 'Column 1' }, { label: 'Bottom widgets' }] }],
};
const rootField = { page: 0, property: 'center-vertically', kind: 'boolean', value: false, handle: 'page-handle', file: 'page-file' };
const nestedField = {
    page: 0, region: 'widgets', column: 0, widgets: [1, 2], property: 'hide-header',
    kind: 'boolean', value: false, handle: 'clock-handle', file: 'clock-file',
};

function component(t, requests, contextScope) {
    const elements = new Map();
    const reloads = [];
    let inputs = [];
    const node = (tag, text) => {
        const handlers = new Map();
        return {
            tag, textContent: text, dataset: {}, children: [], setAttribute() {}, focus() {},
            get childElementCount() { return this.children.length; },
            append(...children) { this.children.push(...children); },
            prepend(...children) { this.children.unshift(...children); },
            replaceChildren(...children) { this.children = children; },
            showModal() { this.open = true; },
            close() { this.open = false; },
            addEventListener(event, callback) { handlers.set(event, callback); },
            dispatch(event) { return handlers.get(event)?.({ preventDefault() {} }); },
            querySelectorAll(selector) { return selector === '[data-editor-handle]' ? inputs : []; },
        };
    };
    function find(name) {
        if (!elements.has(name)) elements.set(name, node());
        return elements.get(name);
    }
    t.mock.method(globalThis, 'fetch', async (url, options) => {
        const handler = requests.shift();
        assert.ok(handler, 'unexpected editor request');
        return handler(url, options);
    });
    const editor = createInspectorEditor({
        endpoint: '/editor', find, contextScope, render() { inputs = []; },
        reload: async options => { reloads.push(options); }, focusSelection() {}, create: node,
    });
    t.after(() => editor.reset(true));
    return {
        editor, find, reloads,
        input(key, name) {
            const control = editor.control(key, name, name, node);
            if (!control) return undefined;
            const input = control.children[0];
            inputs.push(input);
            editor.update();
            return input;
        },
    };
}

function capability(revision = 'snapshot', fields = [rootField, nestedField]) {
    return new Response(JSON.stringify({
        revision: 'draft-revision', snapshotRevision: revision, csrf: 'csrf',
        expires: new Date(Date.now() + 60_000).toISOString(), fields,
    }));
}

test('a refresh closes existing dialogs and rejects old action handlers across capability replacement', async t => {
    const { editor, find, input } = component(t, [() => capability(), () => capability()]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const old = input('page.0', 'center-vertically');
    assert.equal(old.disabled, false);
    for (const name of ['review', 'discard-dialog', 'library', 'include-dialog']) find(name).showModal();
    editor.reset(false, true);
    assert.equal(find('mode').textContent, 'Refreshing');
    assert.equal(old.disabled, true);
    for (const name of ['review', 'discard-dialog', 'library', 'include-dialog']) assert.equal(find(name).open, false);
    old.checked = true;
    old.dispatch('change');
    assert.equal(find('pending-count').hidden, true);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    assert.equal(input('page.0', 'center-vertically').disabled, true);
    editor.finishRefresh();
    old.dispatch('change');
    assert.equal(find('pending-count').hidden, true);
    assert.equal(input('page.0', 'center-vertically').disabled, false);
});

test('editor fields use stable page, region and nested widget coordinates', () => {
    assert.equal(editorFieldKey(rootField, view), 'page.0:center-vertically');
    assert.equal(editorFieldKey(nestedField, view), 'page.0.1.1.2:hide-header');
    assert.equal(editorFieldKey({ ...nestedField, region: 'bottom-widgets', widgets: [1] }, view), 'page.0.2.1:hide-header');
    assert.equal(editorFieldKey({ ...nestedField, page: 7 }, view), undefined);
    assert.equal(editorFieldKey({ ...nestedField, property: 'protected', kind: 'opaque' }, view), undefined);
});

test('retired grouping, dashboard duplication and forbidden Default actions never map to controls', () => {
    const snapshot = { ...view, dashboards: [{ label: 'Default', pages: [0] }, { label: 'Office', pages: [0] }] };
    const attach = { scope: 'dashboard-layout', dashboard: 0, property: 'add-existing-page', kind: 'move-column', value: '', options: ['0'] };
    assert.equal(editorFieldKey(attach, snapshot), undefined);
    assert.equal(editorFieldKey({ ...attach, dashboard: 1 }, snapshot), 'dashboard-tools.1:add-existing-page');
    const remove = { ...attach, property: 'remove-dashboard', kind: 'action', value: false, options: undefined };
    assert.equal(editorFieldKey(remove, snapshot), undefined);
    for (const dashboard of [0, 1]) {
        assert.equal(editorFieldKey({ ...attach, dashboard, property: 'duplicate-dashboard', kind: 'add-widget', options: ['item'] }, snapshot), undefined);
    }
    assert.equal(editorFieldKey({ ...remove, dashboard: 1 }, snapshot), 'dashboard-tools.1:remove-dashboard');
    assert.equal(editorFieldKey({ ...nestedField, property: 'group-siblings', kind: 'move-column', value: '', options: ['2'] }, snapshot), undefined);
    assert.equal(editorFieldKey({ ...nestedField, property: 'ungroup', kind: 'action', value: false }, snapshot), 'page.0.1.1.2:ungroup');
});

test('generic controls use capability kinds for configured and omitted values', async t => {
    const cases = [
        { property: 'toggle', kind: 'boolean', value: null, state: 'default', control: 'checkbox' },
        { property: 'count', kind: 'integer', value: 2, control: 'number', step: '1' },
        { property: 'opacity', kind: 'decimal', value: null, state: 'default', control: 'number', step: 'any' },
        { property: 'caption', kind: 'text', value: '', control: 'text' },
        { property: 'width', kind: 'text', value: 'wide', options: ['default', 'slim', 'wide'], control: 'select' },
        { property: 'radius', kind: 'text', value: null, state: 'default', options: ['small', 'large'], control: 'select' },
        { property: 'timezone', kind: 'timezone', value: 'America/Chicago', control: 'text' },
        { property: 'cache', kind: 'duration', value: null, state: 'default', control: 'text' },
        { property: 'cache-cron', kind: 'cron', value: '@daily', control: 'text' },
        { property: 'background-image', kind: 'asset-image', value: '/assets/background.png', control: 'text' },
        { property: 'footer-left-icon', kind: 'decoration-icon', value: 'mdi:home', control: 'text' },
        { property: 'footer-right-icon', kind: 'decoration-icon', value: null, state: 'default', control: 'text' },
        { property: 'color', kind: 'color', value: null, state: 'default', control: 'text' },
        { property: 'icon', kind: 'icon', value: 'auto-invert di:plex.png', control: 'text' },
        { property: 'title-url', kind: 'url', value: null, state: 'default', control: 'url' },
        { property: 'link-url', kind: 'url', value: 'https://example.org/guide', control: 'url' },
    ];
    const fields = cases.map(entry => ({ ...rootField, ...entry, handle: entry.property }));
    const { editor, input } = component(t, [() => capability('snapshot', fields)]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    for (const { property, control, step } of cases) {
        const element = input('page.0', property);
        assert.ok(element, property);
        assert.equal(control === 'select' ? element.tag : element.type, control, property);
        assert.equal(element.step, step, property);
    }
    assert.equal(input('page.0', 'toggle').indeterminate, true);
    assert.equal(input('page.0', 'icon').value, 'auto-invert di:plex.png');
    assert.equal(input('page.0', 'link-url').value, 'https://example.org/guide');
    assert.equal(input('page.0', 'cache-cron').value, '@daily');
    assert.equal(input('page.0', 'background-image').value, '/assets/background.png');
});

test('one boolean control distinguishes omitted defaults from explicit on and off', async t => {
    const fields = [
        { property: 'default-off', value: false, state: 'default' },
        { property: 'default-on', value: true, state: 'default' },
        { property: 'explicit-off', value: false, state: 'configured' },
        { property: 'explicit-on', value: true, state: 'configured' },
    ].map(field => ({ ...rootField, ...field, handle: field.property }));
    const { editor, input } = component(t, [() => capability('snapshot', fields)]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    for (const field of fields) {
        const control = input('page.0', field.property);
        assert.equal(control.type, 'checkbox');
        assert.equal(control.checked, field.value);
        assert.equal(control.indeterminate, field.state === 'default');
    }
});

test('generated creation preserves explicit default values and omission', async t => {
    const action = { ...rootField, property: 'append-widget', kind: 'add-widget', value: '', options: ['item'],
        creationFields: [
            { name: 'title', kind: 'text', default: '' },
            { name: 'hide-header', kind: 'boolean', default: false },
            { name: 'count', kind: 'integer', default: 0 },
            { name: 'icon', kind: 'icon', default: '' },
            { name: 'title-url', kind: 'url', default: '' },
            { name: 'url', kind: 'url', required: true },
        ],
    };
    const { editor, find } = component(t, [
        () => capability('snapshot', [action]),
        (_url, request) => {
            const payload = JSON.parse(request.body);
            assert.deepEqual(payload.operations, [{ handle: action.handle,
                value: ['item', 'hide-header', false, 'count', 0, 'icon', '', 'url', 'https://example.org/guide'] }]);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const trigger = editor.control('page.0', 'Add item', 'append-widget', (tag, text) => ({
        tag, textContent: text, dataset: {}, setAttribute() {},
        addEventListener(_event, handler) { this.click = handler; },
    }));
    trigger.click();
    const form = find('library-list').children[0];
    const required = form.children.find(child => child.tag === 'label');
    required.children[0].value = 'https://example.org/guide';
    const optional = form.children.find(child => child.tag === 'details');
    const hideHeader = optional.children.find(child => child.tag === 'label' && child.textContent === 'hide header').children[0];
    assert.deepEqual(hideHeader.children.map(option => [option.value, option.textContent]),
        [['', 'Use default'], ['true', 'Enabled'], ['false', 'Disabled']]);
    assert.equal(hideHeader.value, '');
    hideHeader.value = 'false';
    for (const row of optional.children.filter(child => child.tag === 'div')) {
        const [label, includeLabel] = row.children;
        const input = label.children[0];
        const include = includeLabel.children[0];
        if (['count', 'icon'].includes(label.textContent)) include.checked = true;
        if (label.textContent === 'count') input.valueAsNumber = 0;
        if (label.textContent === 'title') {
            input.value = 'An optional title';
            input.dispatch('input');
            assert.equal(include.checked, true);
            include.checked = false; // user chose to omit the changed value
            include.dispatch('change');
            assert.equal(input.value, '');
        }
    }
    await form.dispatch('submit');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
});

test('nested creation uses typed pairs, omits disabled parents and removes collection rows', async t => {
    const action = { ...rootField, property: 'append-widget', kind: 'add-widget', value: '', options: ['item'],
        creationFields: [
            { name: 'settings', kind: 'mapping', children: [{ name: 'enabled', kind: 'boolean', default: false }, { name: 'count', kind: 'integer', default: 0 }] },
            { name: 'items', kind: 'collection', required: true, children: [{ name: 'url', kind: 'url', required: true }] },
            { name: 'omit', kind: 'mapping', children: [{ name: 'text', kind: 'text', required: true }] },
        ],
    };
    const { editor, find } = component(t, [
        () => capability('snapshot', [action]),
        (_url, request) => {
            assert.deepEqual(JSON.parse(request.body).operations, [{ handle: action.handle, value: [
                'item', 'settings', ['enabled', false, 'count', 0], 'items', [['url', 'https://example.org/guide']],
            ] }]);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const trigger = editor.control('page.0', 'Add item', 'append-widget', (tag, text) => ({
        tag, textContent: text, dataset: {}, setAttribute() {},
        addEventListener(_event, handler) { this.click = handler; },
    }));
    trigger.click();
    const form = find('library-list').children[0];
    const required = form.children.find(child => child.tag === 'fieldset');
    const [rows, add] = required.children[1].children;
    rows.children[0].children[0].children[0].value = 'https://example.org/guide';
    add.dispatch('click');
    assert.equal(rows.children.length, 2);
    rows.children[1].children.at(-1).dispatch('click');
    assert.equal(rows.children.length, 1);
    const optional = form.children.find(child => child.tag === 'details');
    const [settings, omitted] = optional.children.filter(child => child.tag === 'div');
    const include = settings.children[0].children[0];
    const contents = settings.children[1].children[1];
    assert.equal(contents.disabled, true);
    include.checked = true;
    include.dispatch('change');
    assert.equal(contents.disabled, false);
    for (const row of contents.children[0].children.filter(child => child.tag === 'div')) {
        const [label, includeLabel] = row.children;
        includeLabel.children[0].checked = true;
        if (label.textContent === 'count') label.children[0].valueAsNumber = 0;
    }
    assert.equal(omitted.children[1].children[1].disabled, true);
    await form.dispatch('submit');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
});

test('nested registry creation resolves child forms and submits typed entries', async t => {
    const action = { ...rootField, property: 'append-widget', kind: 'add-widget', value: '', options: ['item'],
        creationFields: [{ name: 'widgets', kind: 'widget-list', catalog: 'micro', options: ['clock', 'link'], required: true }],
    };
    const { editor, find } = component(t, [
        () => new Response(JSON.stringify({revision: 'draft-revision', snapshotRevision: 'snapshot', csrf: 'csrf',
            expires: new Date(Date.now() + 60_000).toISOString(), fields: [action], creation: {
                'micro:clock': [], 'micro:link': [{ name: 'title', kind: 'text', required: true }, {name: 'url', kind: 'url', required: true}],
            }})),
        (_url, request) => {
            assert.deepEqual(JSON.parse(request.body).operations, [{ handle: action.handle, value: [
                'item', 'widgets', [['link', 'title', 'Guide', 'url', 'https://example.org/guide']],
            ] }]);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const trigger = editor.control('page.0', 'Add item', 'append-widget', (tag, text) => ({
        tag, textContent: text, dataset: {}, setAttribute() {},
        addEventListener(_event, handler) { this.click = handler; },
    }));
    trigger.click();
    const form = find('library-list').children[0];
    const group = form.children.find(child => child.tag === 'fieldset');
    const row = group.children[1].children[0].children[0];
    const [label, settings] = row.children;
    const type = label.children[0];
    type.value = 'link';
    type.dispatch('change');
    settings.children[0].children[0].value = 'Guide';
    settings.children[1].children[0].value = 'https://example.org/guide';
    await form.dispatch('submit');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
});

test('scalar-list creation emits literal values, not nested mappings', async t => {
    const action = { ...rootField, property: 'append-widget', kind: 'add-widget', value: '', options: ['item'],
        creationFields: [
            { name: 'labels', kind: 'scalar-list', required: true, children: [{ name: 'value', kind: 'text', required: true }] },
            { name: 'flags', kind: 'scalar-list', required: true, children: [{ name: 'value', kind: 'boolean', required: true }] },
            { name: 'counts', kind: 'scalar-list', children: [{ name: 'value', kind: 'integer', required: true }] },
        ],
    };
    const { editor, find } = component(t, [
        () => capability('snapshot', [action]),
        (_url, request) => {
            assert.deepEqual(JSON.parse(request.body).operations, [{handle: action.handle, value: [
                'item', 'labels', ['true', 'null'], 'flags', [false], 'counts', [],
            ]}]);
            return new Response(JSON.stringify({outcome: 'activated', revision: 'accepted'}));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const trigger = editor.control('page.0', 'Add item', 'append-widget', (tag, text) => ({
        tag, textContent: text, dataset: {}, setAttribute() {},
        addEventListener(_event, handler) { this.click = handler; },
    }));
    trigger.click();
    const form = find('library-list').children[0];
    const [labels, flags] = form.children.filter(child => child.tag === 'fieldset');
    const [rows, add] = labels.children[1].children;
    rows.children[0].children[0].children[0].value = 'true';
    add.dispatch('click');
    rows.children[1].children[0].children[0].value = 'null';
    assert.equal(flags.children[1].children[0].children[0].children[0].children[0].checked, false);
    const optional = form.children.find(child => child.tag === 'details');
    const include = optional.children[1].children[0].children[0];
    include.checked = true;
    include.dispatch('change');
    await form.dispatch('submit');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
});

test('registered numeric widget names map to the global default settings', () => {
    const field = { scope: 'global', property: 'widget-defaults.types.2048.hide-header', kind: 'boolean', value: null, state: 'default' };
    assert.equal(editorFieldKey(field, {global: [{scope: 'widget-defaults'}]}), 'global.0:widget-defaults.types.2048.hide-header');
});

test('named settings creation requires a selected property and preserves explicit false', async t => {
    const action = { scope: 'global', property: 'theme.presets.add-named-entry', kind: 'add-widget', value: '',
        handle: 'preset-add', file: 'page-file', options: ['item'], creationFields: [
            {name: 'name', kind: 'text', required: true},
            {name: 'settings', kind: 'mapping', required: true, nonEmpty: true, children: [
                {name: 'light', kind: 'boolean', default: false},
            ]},
        ],
    };
    const { editor, find } = component(t, [
        () => capability('snapshot', [action]),
        (_url, request) => {
            assert.deepEqual(JSON.parse(request.body).operations, [{handle: action.handle, value: [
                'item', 'name', 'evening', 'settings', ['light', false],
            ]}]);
            return new Response(JSON.stringify({outcome: 'activated', revision: 'accepted'}));
        },
    ]);
    await editor.snapshot({revision: 'snapshot', snapshot: {...view, global: [{scope: 'theme-presets'}]}});
    const trigger = editor.control('global.0', 'Add preset', action.property, (tag, text) => ({
        tag, textContent: text, dataset: {}, setAttribute() {},
        addEventListener(_event, handler) { this.click = handler; },
    }));
    trigger.click();
    const form = find('library-list').children[0];
    form.children.find(child => child.tag === 'label').children[0].value = 'evening';
    await form.dispatch('submit');
    assert.equal(find('library').open, true);
    const contents = form.children.find(child => child.tag === 'fieldset').children[1];
    const row = contents.children.find(child => child.tag === 'details').children[1];
    row.children[0].value = 'false';
    await form.dispatch('submit');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
});

test('configured presets have their own selection and settings group', () => {
    const field = { scope: 'global', property: 'theme.presets.evening.header.radius', kind: 'text', value: 'small', options: ['small', 'large'] };
    assert.equal(editorFieldKey(field, {global: [{scope: 'theme'}, {scope: 'theme-presets'}]}), 'global.1:theme.presets.evening.header.radius');
    assert.deepEqual([...settingsGroups([field])].map(([group, rows]) => [group, rows.map(row => row.name)]), [['Evening · Header', ['radius']]]);
});

test('only the matching revision enables controls and discard releases a multi-file draft', async t => {
    const { editor, find, input } = component(t, [() => capability('older'), () => capability()]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    assert.equal(input('page.0', 'center-vertically'), undefined);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    const clock = input('page.0.1.1.2', 'hide-header');
    center.checked = true;
    center.dispatch('change');
    assert.equal(clock.disabled, false);
    clock.checked = true;
    clock.dispatch('change');
    assert.equal(find('refresh').disabled, true);
    assert.equal(find('apply').disabled, false);
    await find('discard').dispatch('click');
    assert.equal(find('discard-dialog').open, true);
    await find('discard-cancel').dispatch('click');
    assert.equal(editor.blocksRefresh(), true);
    await find('discard').dispatch('click');
    await find('discard-confirm').dispatch('click');
    assert.equal(input('page.0', 'center-vertically').checked, false);
    assert.equal(input('page.0.1.1.2', 'hide-header').disabled, false);
    assert.equal(find('apply').disabled, true);
});

test('draft history restores whole pending states and never submits a change', async t => {
    const { editor, find, input } = component(t, [() => capability()]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    const clock = input('page.0.1.1.2', 'hide-header');
    clock.checked = true;
    clock.dispatch('change');
    await find('undo').dispatch('click');
    assert.equal(input('page.0', 'center-vertically').checked, true);
    assert.equal(input('page.0.1.1.2', 'hide-header').checked, false);
    await find('redo').dispatch('click');
    assert.equal(input('page.0.1.1.2', 'hide-header').checked, true);
    await find('undo').dispatch('click');
    await find('undo').dispatch('click');
    assert.equal(editor.blocksRefresh(), false);
    assert.equal(find('redo').disabled, false);
    const staged = input('page.0', 'center-vertically');
    staged.checked = true;
    staged.dispatch('change');
    assert.equal(find('redo').disabled, true);
});

test('an expired session clears stale handles and discloses the discarded draft', async t => {
    t.mock.timers.enable({ apis: ['setTimeout'] });
    const { editor, find, input } = component(t, [() => capability()]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    assert.equal(find('apply').disabled, false);
    t.mock.timers.tick(60_000);
    assert.match(find('edit-status').textContent, /edit session expired.*Staged changes were discarded/);
    assert.equal(find('refresh').disabled, false);
    assert.equal(input('page.0', 'center-vertically'), undefined);
});

test('a lost apply response polls the same transaction and reselects only the accepted revision', async t => {
    let requestId;
    const { editor, find, input, reloads } = component(t, [
        () => capability(),
        (url, request) => {
            assert.equal(url, '/editor/transactions');
            assert.equal(request.headers['X-Glance-Config-CSRF'], 'csrf');
            const payload = JSON.parse(request.body);
            requestId = payload.requestId;
            assert.equal(payload.baseRevision, 'draft-revision');
            assert.deepEqual(payload.operations, [{ handle: 'page-handle', value: true }]);
            throw new Error('lost response');
        },
        url => {
            assert.equal(url, '/editor/transactions/' + requestId);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
    assert.equal(find('apply').hidden, true);
    assert.equal(find('check').hidden, false);
    await find('check').dispatch('click');
    assert.deepEqual(reloads, [{ preserveRevision: 'accepted', message: 'Changes applied.' }]);
    assert.equal(find('check').hidden, true);
});

test('accepted scalar collection updates request coordinate-based selection recovery', async t => {
    const title = { ...nestedField, property: 'groups[1].links[1].title', kind: 'display-title',
        state: 'configured', value: 'Original', handle: 'collection-title' };
    const { editor, find, input, reloads } = component(t, [
        () => capability('snapshot', [title]),
        (url, request) => {
            assert.equal(url, '/editor/transactions');
            assert.deepEqual(JSON.parse(request.body).operations, [{ handle: title.handle, value: 'Renamed' }]);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const control = input('page.0.1.1.2', title.property);
    control.value = 'Renamed';
    control.dispatch('change');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
    assert.deepEqual(reloads, [{ preserveRevision: 'accepted', preserveCollectionCoordinates: true,
        message: 'Changes applied.' }]);
});

test('review requires confirmation before sending a change to a shared definition', async t => {
    let requests = 0;
    const { editor, find, input } = component(t, [
        async () => {
            const data = await capability().json();
            data.fields[0].sharedDashboards = 2;
            return new Response(JSON.stringify(data));
        },
        (_url, request) => {
            requests++;
            assert.equal(JSON.parse(request.body).confirmShared, true);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    await find('apply').dispatch('click');
    assert.equal(find('review-submit').disabled, true);
    await find('review-submit').dispatch('click');
    assert.equal(requests, 0);
    find('review-confirm').checked = true;
    find('review-confirm').dispatch('change');
    await find('review-submit').dispatch('click');
    assert.equal(requests, 1);
});

test('conflicts discard the draft and request a fresh snapshot for review', async t => {
    const { editor, find, input, reloads } = component(t, [
        () => capability(),
        () => new Response(JSON.stringify({ outcome: 'conflict' }), { status: 409 }),
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
    assert.match(reloads[0].message, /stage changes again/);
    assert.equal(reloads[0].preserveRevision, undefined);
    assert.equal(input('page.0', 'center-vertically'), undefined);
});

test('a receipt capacity response explains that nothing was applied', async t => {
    const { editor, find, input, reloads } = component(t, [
        () => capability(),
        () => new Response(JSON.stringify({ outcome: 'busy' }), { status: 429 }),
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
    assert.equal(reloads.length, 1);
    assert.match(reloads[0].message, /No changes were applied.*Too many recent Apply operations.*expire.*stage changes again/);
    assert.equal(reloads[0].preserveRevision, undefined);
    assert.equal(find('check').hidden, true);
});

test('an uncertain transaction keeps editor controls blocked across snapshot refreshes', async t => {
    const { editor, find, input, reloads } = component(t, [
        () => capability(),
        () => new Response(JSON.stringify({ outcome: 'uncertain' }), { status: 503 }),
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
    editor.reset();
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    assert.equal(reloads.length, 0);
    assert.equal(find('check').hidden, true);
    assert.equal(find('apply').hidden, true);
    assert.match(find('edit-status').textContent, /Review recovery/);
});

test('enumeration limits persist independently from drafts and clear on a complete refresh', async t => {
    const partial = (fields, enumeration) => new Response(JSON.stringify({
        revision: 'draft-revision', snapshotRevision: 'snapshot', csrf: 'csrf',
        expires: new Date(Date.now() + 60_000).toISOString(), fields, enumeration,
        sourceProven: 100,
    }));
    const { editor, find, input } = component(t, [
        () => partial([rootField], { fieldLimit: true }),
        () => partial([], { selectorLimit: true }),
        () => capability(),
    ]);
    const current = { revision: 'snapshot', snapshot: view };
    await editor.snapshot(current);
    assert.match(find('edit-limits').textContent, /options are incomplete/);
    assert.equal(find('edit-limits').hidden, false);
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    assert.match(find('edit-status').textContent, /1 change staged/);
    assert.equal(find('edit-limits').hidden, false);
    editor.reset();
    await editor.snapshot(current);
    assert.equal(find('edit-limits').hidden, false);
    assert.doesNotMatch(find('edit-status').textContent, /filesystem requirements/);
    editor.reset();
    await editor.snapshot(current);
    assert.equal(find('edit-limits').hidden, true);
});

function scopedCapability(scope, fields, enumeration = {}) {
    return new Response(JSON.stringify({ scope, revision: 'draft-revision', snapshotRevision: 'snapshot', csrf: 'csrf',
        expires: new Date(Date.now() + 60_000).toISOString(), fields, enumeration }));
}

test('dashboard removal explanations are bound to the loaded scope', async t => {
    let scope = 'page:1:0';
    const { editor } = component(t, [
        async () => {
            const data = await scopedCapability('page:1:0', [rootField]).json();
            return new Response(JSON.stringify({ ...data, dashboardRemovalBlockedByAccess: true }));
        },
        () => scopedCapability('page:0:0', [rootField]),
    ], () => scope);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    assert.equal(editor.dashboardRemovalBlockedByAccess(1), true);
    assert.equal(editor.dashboardRemovalBlockedByAccess(0), false);
    scope = 'page:0:0';
    const loading = editor.navigate();
    assert.equal(editor.dashboardRemovalBlockedByAccess(1), false);
    await loading;
    assert.equal(editor.dashboardRemovalBlockedByAccess(0), false);
    assert.equal(editor.dashboardRemovalBlockedByAccess(1), false);
});

test('scoped navigation retains only staged handles and applies them from another context', async t => {
    let scope = 'page:0:0';
    const globalField = { ...rootField, scope: 'global', property: 'theme.light', handle: 'theme-handle', file: 'page-file' };
    const snapshot = { ...view, global: [{ scope: 'theme' }] };
    const verify = (url, options, expected, retained) => {
        assert.equal(new URL(url, 'https://editor.example').searchParams.get('scope'), expected);
        assert.equal(options.headers['X-Glance-Config-Retain'], retained);
        if (retained) assert.equal(options.headers['X-Glance-Config-Base'], 'draft-revision');
    };
    const { editor, find, input, reloads } = component(t, [
        (url, options) => { verify(url, options, 'page:0:0'); return scopedCapability('page:0:0', [rootField, nestedField], { fieldLimit: true }); },
        (url, options) => { verify(url, options, 'global', 'page-handle'); return scopedCapability('global', [globalField]); },
        (url, options) => { verify(url, options, 'page:0:0', 'page-handle,theme-handle'); return scopedCapability('page:0:0', [rootField]); },
        (url, options) => { verify(url, options, 'global', 'page-handle,theme-handle'); return scopedCapability('global', [globalField]); },
        (_url, options) => {
            assert.deepEqual(JSON.parse(options.body).operations, [{ handle: 'page-handle', value: true }, { handle: 'theme-handle', value: true }]);
            assert.equal(JSON.parse(options.body).baseRevision, 'draft-revision');
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ], () => scope);
    await editor.snapshot({ revision: 'snapshot', snapshot });
    assert.equal(editor.enumerationIncomplete(), true);
    const center = input('page.0', 'center-vertically');
    center.checked = true; center.dispatch('change');
    scope = 'global';
    const loading = editor.navigate();
    assert.equal(find('apply').disabled, true);
    assert.equal(input('page.0', 'center-vertically'), undefined);
    await loading;
    assert.equal(editor.enumerationIncomplete(), false);
    const light = input('global.0', 'theme.light');
    light.checked = true; light.dispatch('change');
    scope = 'page:0:0'; await editor.navigate();
    assert.equal(input('page.0', 'center-vertically').checked, true);
    scope = 'global'; await editor.navigate();
    assert.equal(input('global.0', 'theme.light').checked, true);
    assert.match(find('edit-status').textContent, /2 changes staged/);
    await find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
    assert.equal(reloads[0].preserveRevision, 'accepted');
});

test('rapid context switches are serialized and render only the final scope', async t => {
    let scope = 'page:0:0', release;
    const held = new Promise(resolve => { release = resolve; });
    const { editor, find, input } = component(t, [
        () => scopedCapability('page:0:0', [rootField]),
        async () => { await held; return scopedCapability('global', []); },
        (url, options) => {
            assert.equal(new URL(url, 'https://editor.example').searchParams.get('scope'), 'page:0:0');
            assert.equal(options.headers['X-Glance-Config-Base'], 'draft-revision');
            return scopedCapability('page:0:0', [rootField]);
        },
    ], () => scope);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    scope = 'global'; const first = editor.navigate();
    scope = 'page:0:0'; const second = editor.navigate();
    assert.equal(first, second);
    assert.equal(find('mode').textContent, 'Loading');
    release(); await second;
    assert.equal(find('mode').dataset.editorScope, 'page:0:0');
    assert.ok(input('page.0', 'center-vertically'));
});

test('scope conflict clears the draft and refuses to use old handles', async t => {
    let scope = 'page:0:0';
    const { editor, find, input } = component(t, [
        () => scopedCapability('page:0:0', [rootField]),
        () => new Response(JSON.stringify({ outcome: 'conflict' }), { status: 409 }),
    ], () => scope);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true; center.dispatch('change');
    scope = 'global'; await editor.navigate();
    assert.equal(editor.blocksRefresh(), false);
    assert.equal(find('apply').disabled, true);
    assert.match(find('edit-status').textContent, /draft could not be verified and was cleared/);
    assert.equal(input('page.0', 'center-vertically'), undefined);
});

test('transport failures pause cross-context editing and retain the draft until the server verifies it', async t => {
    let scope = 'page:0:0';
    const { editor, find, input, reloads } = component(t, [
        () => scopedCapability('page:0:0', [rootField]),
        () => { throw new TypeError('Network failure'); },
        (url, request) => {
            assert.match(url, /scope=page%3A0%3A0/);
            assert.equal(request.headers['X-Glance-Config-Retain'], 'page-handle');
            assert.equal(request.headers['X-Glance-Config-Base'], 'draft-revision');
            return new Response('{}', { status: 503 });
        },
        (url, request) => {
            assert.match(url, /scope=global/);
            assert.equal(request.headers['X-Glance-Config-Retain'], 'page-handle');
            assert.equal(request.headers['X-Glance-Config-Base'], 'draft-revision');
            return scopedCapability('global', []);
        },
        (url, request) => {
            assert.equal(url, '/editor/transactions');
            assert.deepEqual(JSON.parse(request.body).operations, [{ handle: 'page-handle', value: true }]);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ], () => scope);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    center.checked = true;
    center.dispatch('change');
    scope = 'global';
    await editor.navigate();
    assert.equal(find('mode').textContent, 'Editing paused');
    assert.equal(find('pending-count').textContent, '1 pending change');
    assert.equal(find('apply').hidden, true);
    assert.equal(find('discard').hidden, false);
    assert.equal(editor.blocksRefresh(), true);
    assert.equal(input('page.0', 'center-vertically'), undefined);
    find('apply').dispatch('click');
    assert.ok(!find('review').open);
    scope = 'page:0:0';
    await editor.navigate();
    await find('retry-controls').dispatch('click');
    assert.equal(find('mode').textContent, 'Editing paused');
    scope = 'global';
    await editor.navigate();
    await find('retry-controls').dispatch('click');
    assert.match(find('edit-status').textContent, /Editing resumed/);
    assert.equal(find('undo').disabled, true);
    find('apply').dispatch('click');
    await find('review-submit').dispatch('click');
    assert.equal(reloads[0].preserveRevision, 'accepted');
    assert.equal(editor.blocksRefresh(), false);
});

for (const outcome of ['discard', 403, 409]) {
    test('paused draft cannot Apply after ' + outcome, async t => {
        let scope = 'page:0:0';
        const { editor, find, input } = component(t, [
            () => scopedCapability('page:0:0', [rootField]),
            () => new Response('{}', { status: 503 }),
            ...(typeof outcome === 'number' ? [() => new Response('{}', { status: outcome })] : []),
        ], () => scope);
        await editor.snapshot({ revision: 'snapshot', snapshot: view });
        const center = input('page.0', 'center-vertically');
        center.checked = true;
        center.dispatch('change');
        scope = 'global';
        await editor.navigate();
        if (outcome === 'discard') {
            find('discard').dispatch('click');
            find('discard-confirm').dispatch('click');
        } else await find('retry-controls').dispatch('click');
        assert.equal(find('pending-count').hidden, true);
        assert.equal(find('apply').hidden, true);
        assert.equal(editor.blocksRefresh(), false);
        find('apply').dispatch('click');
        assert.ok(!find('review').open);
    });
}

test('global decoration collections and footer capacity retain distinct editor coordinates', () => {
    const snapshot = { ...view, global: [{ scope: 'decorations' }, { scope: 'footer-micro-widgets' }, { scope: 'footer-left' }] };
    for (const [property, kind, value, key] of [
        ['decorations.schedule[1].light-colors.append-collection', 'add-widget', '', 'global.0'],
        ['decorations.schedule[1].start', 'text', '12-01', 'global.0'],
        ['footer-micro-widgets.max-per-side', 'integer', 5, 'global.1'],
    ]) {
        assert.equal(editorFieldKey({ scope: 'global', property, kind, value, options: kind === 'add-widget' ? ['item'] : undefined }, snapshot), key + ':' + property);
    }
});


test('review names both sources and submits their changes in one transaction', async t => {
    const { editor, find, input, reloads } = component(t, [
        () => capability('snapshot', [{ ...rootField, sources: [1] }, { ...nestedField, sources: [2] }]),
        (url, request) => {
            assert.equal(url, '/editor/transactions');
            const payload = JSON.parse(request.body);
            assert.deepEqual(payload.operations, [{ handle: 'page-handle', value: true }, { handle: 'clock-handle', value: true }]);
            return new Response(JSON.stringify({ outcome: 'activated', revision: 'accepted' }));
        },
    ]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    for (const [path, property] of [['page.0', 'center-vertically'], ['page.0.1.1.2', 'hide-header']]) {
        const control = input(path, property);
        control.checked = true;
        control.dispatch('change');
    }
    await find('apply').dispatch('click');
    assert.deepEqual(find('review-list').children.map(group => [group.children[0].textContent, group.children[1].children.length]),
        [['Configuration file', 1], ['Configuration file', 1]]);
    assert.equal(find('review-summary').textContent, '2 changes in 2 configuration files');
    await find('review-submit').dispatch('click');
    assert.deepEqual(reloads, [{ preserveRevision: 'accepted', message: 'Changes applied.' }]);
});


test('indexed scalar collection members retain their individual fields and actions', () => {
    const fields = [
        {property: 'timezones[0]', value: 'UTC'},
        {property: 'timezones[0].remove-item', kind: 'action'},
        {property: 'timezones[1]', value: 'Europe/London'},
    ];
    const model = settingsCollections(fields);
    assert.equal(model.fields.length, 0);
    const collection = model.collections.get('timezones');
    assert.deepEqual(collection.items.get(0).fields, fields.slice(0, 2));
    assert.deepEqual(collection.items.get(1).fields, fields.slice(2));
});

test('collection management names use the selected collection, not the property suffix', () => {
    assert.equal(collectionActionLabel({ property: 'groups[0].links.append-collection' }, 'Links'), 'Add link');
    assert.equal(collectionActionLabel({ property: 'shortcuts.append-collection' }, 'Shortcuts'), 'Add shortcut');
    assert.equal(collectionActionLabel({ property: 'sites.reset-collection' }, 'Sites'), 'Reset sites');
    assert.equal(collectionActionLabel({ property: 'title' }, 'Links'), undefined);
});

test('provider lifecycle selections are structural while scalar provider settings remain properties', () => {
    assert.equal(isStructuralField({kind: 'profile-choice', property: 'append-provider-profile'}), true);
    assert.equal(isStructuralField({kind: 'profile-choice', property: 'replace-provider-profile'}), true);
    assert.equal(isStructuralField({kind: 'text', property: 'provider-url'}), false);
});

test("RSS nested feed filters align with one-based editable collection paths", () => {
    const fields = [
        { property: "feeds[1].include", state: "configured", value: "[\"security\"]" },
        { property: "feeds[1].exclude", state: "configured", value: "[\"beta\"]" },
        { property: "feeds[1].include.append-collection", kind: "add-widget" },
        { property: "feeds[1].exclude.append-collection", kind: "add-widget" },
        { property: "feeds[1].include[1].remove-item", kind: "action" },
        { property: "feeds[1].exclude[1].remove-item", kind: "action" },
    ];
    const feeds = settingsCollections(fields).collections.get("feeds");
    assert.deepEqual([...feeds.items.keys()], [1]);
    const nested = feeds.items.get(1).collections;
    assert.deepEqual([...nested.keys()], ["feeds[1].include", "feeds[1].exclude"]);
    assert.equal(nested.get("feeds[1].include").actions[0], fields[2]);
    assert.equal(nested.get("feeds[1].exclude").actions[0], fields[3]);
    assert.equal(nested.get("feeds[1].include").items.get(1).fields[0], fields[4]);
});
