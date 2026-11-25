import assert from 'node:assert/strict';
import test from 'node:test';
import { createInspectorEditor, editorFieldKey } from '../../internal/glance/static/js/config-inspector-editor.js';

const view = {
    pages: [{ children: [{ label: 'Head widgets' }, { label: 'Column 1' }, { label: 'Bottom widgets' }] }],
};
const rootField = { page: 0, property: 'center-vertically', value: false, handle: 'page-handle', file: 'page-file' };
const nestedField = {
    page: 0, region: 'widgets', column: 0, widgets: [1, 2], property: 'hide-header',
    value: false, handle: 'clock-handle', file: 'clock-file',
};

function component(t, requests) {
    const elements = new Map();
    const reloads = [];
    let inputs = [];
    const node = () => {
        const handlers = new Map();
        return {
            dataset: {}, children: [], setAttribute() {}, focus() {},
            append(...children) { this.children.push(...children); },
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
        reload: async options => { reloads.push(options); }, focusSelection() {},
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

function capability(revision = 'snapshot') {
    return new Response(JSON.stringify({
        revision: 'draft-revision', snapshotRevision: revision, csrf: 'csrf',
        expires: new Date(Date.now() + 60_000).toISOString(), fields: [rootField, nestedField],
    }));
}

test('editor fields use stable page, region and nested widget coordinates', () => {
    assert.equal(editorFieldKey(rootField, view), 'page.0:center-vertically');
    assert.equal(editorFieldKey(nestedField, view), 'page.0.1.1.2:hide-header');
    assert.equal(editorFieldKey({ ...nestedField, region: 'bottom-widgets', widgets: [1] }, view), 'page.0.2.1:hide-header');
    assert.equal(editorFieldKey({ ...nestedField, page: 7 }, view), undefined);
    assert.equal(editorFieldKey({ ...nestedField, property: 'protected' }, view), undefined);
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
    assert.equal(find('apply').hidden, true);
    assert.equal(find('check').hidden, false);
    await find('check').dispatch('click');
    assert.deepEqual(reloads, [{ preserveRevision: 'accepted', message: 'Changes applied.' }]);
    assert.equal(find('check').hidden, true);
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
    editor.reset();
    await editor.snapshot({ revision: 'snapshot', snapshot: view });
    assert.equal(reloads.length, 0);
    assert.equal(find('check').hidden, true);
    assert.equal(find('apply').hidden, true);
    assert.match(find('edit-status').textContent, /Review recovery/);
});
