import assert from 'node:assert/strict';
import test from 'node:test';
import { createInspectorEditor, editorFieldKey, settingsGroups } from '../../internal/glance/static/js/config-inspector-editor.js';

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

const view = {
    pages: [{ children: [{ label: 'Head widgets' }, { label: 'Column 1' }, { label: 'Bottom widgets' }] }],
};
const rootField = { page: 0, property: 'center-vertically', kind: 'boolean', value: false, handle: 'page-handle', file: 'page-file' };
const nestedField = {
    page: 0, region: 'widgets', column: 0, widgets: [1, 2], property: 'hide-header',
    kind: 'boolean', value: false, handle: 'clock-handle', file: 'clock-file',
};

function component(t, requests) {
    const elements = new Map();
    const reloads = [];
    let inputs = [];
    const node = tag => {
        const handlers = new Map();
        return {
            tag, dataset: {}, children: [], setAttribute() {}, focus() {},
            append(...children) { this.children.push(...children); },
            replaceChildren(...children) { this.children = children; },
            showModal() { this.open = true; },
            close() { this.open = false; },
            addEventListener(event, callback) { handlers.set(event, callback); },
            dispatch(event) { return handlers.get(event)?.(); },
            querySelectorAll() { return inputs; },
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
        endpoint: '/editor', find, render() { inputs = []; },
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

test('editor fields use stable page, region and nested widget coordinates', () => {
    assert.equal(editorFieldKey(rootField, view), 'page.0:center-vertically');
    assert.equal(editorFieldKey(nestedField, view), 'page.0.1.1.2:hide-header');
    assert.equal(editorFieldKey({ ...nestedField, region: 'bottom-widgets', widgets: [1] }, view), 'page.0.2.1:hide-header');
    assert.equal(editorFieldKey({ ...nestedField, page: 7 }, view), undefined);
    assert.equal(editorFieldKey({ ...nestedField, property: 'protected', kind: 'opaque' }, view), undefined);
});

test('generic controls use capability kinds for configured and omitted values', async t => {
    const cases = [
        { property: 'toggle', kind: 'boolean', value: null, state: 'default', control: 'checkbox' },
        { property: 'count', kind: 'integer', value: 2, control: 'number', step: '1' },
        { property: 'opacity', kind: 'decimal', value: null, state: 'default', control: 'number', step: 'any' },
        { property: 'caption', kind: 'text', value: '', control: 'text' },
        { property: 'width', kind: 'text', value: 'wide', options: ['default', 'slim', 'wide'], control: 'select' },
        { property: 'cache', kind: 'duration', value: null, state: 'default', control: 'text' },
        { property: 'color', kind: 'color', value: null, state: 'default', control: 'text' },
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
});

test('only the matching revision enables controls and discard releases the single-file draft', async t => {
    const { editor, find, input } = component(t, [() => capability('older'), () => capability()]);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    assert.equal(input('page.0', 'center-vertically'), undefined);
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    const center = input('page.0', 'center-vertically');
    const clock = input('page.0.1.1.2', 'hide-header');
    center.checked = true;
    center.dispatch('change');
    assert.equal(clock.disabled, true);
    assert.equal(find('refresh').disabled, true);
    assert.equal(find('apply').disabled, false);
    await find('discard').dispatch('click');
    assert.equal(input('page.0', 'center-vertically').checked, false);
    assert.equal(input('page.0.1.1.2', 'hide-header').disabled, false);
    assert.equal(find('apply').disabled, true);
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
