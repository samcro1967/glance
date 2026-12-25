import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createContentQueue, createContentScopes, slotPriority } from '../../internal/glance/static/js/progressive-content.js';

const turn = () => new Promise(resolve => setImmediate(resolve));

test('bounded queue starts visible work first and releases slots independently', async () => {
    const controller = new AbortController();
    const started = [];
    const completions = new Map();
    const queue = createContentQueue({
        limit: 2,
        signal: controller.signal,
        priority: item => item.priority,
        load: item => new Promise(resolve => {
            started.push(item.id);
            completions.set(item.id, resolve);
        }),
    });
    const items = [{ id: 'hidden', priority: 10 }, { id: 'visible', priority: 0 },
        { id: 'visible2', priority: 0 }, { id: 'near', priority: 1 }];
    const done = items.map(item => queue.enqueue(item));
    await turn();
    assert.deepEqual(started, ['visible', 'visible2']);
    assert.equal(queue.busy, true);
    // The original visible request is still pending, but siblings continue.
    completions.get('visible2')();
    await turn();
    assert.deepEqual(started, ['visible', 'visible2', 'near']);
    completions.get('near')();
    await turn();
    assert.deepEqual(started, ['visible', 'visible2', 'near', 'hidden']);
    completions.get('visible')();
    completions.get('hidden')();
    await Promise.all(done);
    await turn();
    assert.equal(queue.busy, false);
});

test('abort drains pending tasks without issuing requests, including later retries', async () => {
    const controller = new AbortController();
    let complete;
    const started = [];
    const queue = createContentQueue({
        limit: 1, signal: controller.signal, priority: () => 0,
        load: item => new Promise(resolve => { started.push(item); complete = resolve; }),
    });
    const first = queue.enqueue(1);
    const second = queue.enqueue(2);
    await turn();
    controller.abort();
    await second;
    await queue.enqueue(3);
    complete();
    await first;
    await turn();
    assert.deepEqual(started, [1]);
    assert.equal(queue.busy, false);
});

test('failed queue task does not prevent sibling or manual retry', async () => {
    const controller = new AbortController();
    const queue = createContentQueue({
        limit: 1, signal: controller.signal, priority: () => 0,
        load: async item => {
            if (item === 1) throw new Error('failed');
            return item;
        },
    });
    const first = queue.enqueue(1);
    const second = queue.enqueue(2);
    await assert.rejects(first, /failed/);
    assert.equal(await second, 2);
    assert.equal(await queue.enqueue(3), 3);
});

// Minimal selector tree exercising actual owner/root inclusion semantics.
function element(selectors, children = []) {
    const node = {
        nodeType: 1, parent: null,
        matches: selector => selectors.includes(selector),
        querySelectorAll: selector => children.flatMap(child => [
            ...(child.matches(selector) ? [child] : []), ...child.querySelectorAll(selector),
        ]),
        closest(selector) {
            return this.matches(selector) ? this : this.parent?.closest(selector) ?? null;
        },
    };
    children.forEach(child => { child.parent = node; });
    return node;
}

test('fragment scopes include raw and root elements and isolate nested widget ownership', () => {
    const raw = element(['.clock']);
    const tab = element(['.control']);
    const inner = element(['[data-widget-id]', '.control'], [tab]);
    const button = element(['.control']);
    const outer = element(['[data-widget-id]', '.group'], [button, inner]);
    const [rawScope, parentScope, childScope] = createContentScopes([raw, outer, { nodeType: 3 }]);
    assert.deepEqual(rawScope.getElementsByClassName('clock'), [raw]);
    assert.equal(parentScope.owner, outer);
    assert.deepEqual(parentScope.getElementsByClassName('group'), [outer]);
    assert.deepEqual(parentScope.querySelectorAll('.control'), [button]);
    assert.equal(childScope.owner, inner);
    assert.deepEqual(childScope.querySelectorAll('.control'), [inner, tab]);
    assert.equal(rawScope.querySelector('.control'), null);
});

test('viewport priority puts visible slots before distant and hidden columns', () => {
    globalThis.window = { innerHeight: 800 };
    try {
        const slot = (top, bottom, visible = true) => ({
            getBoundingClientRect: () => ({ top, bottom }),
            getClientRects: () => visible ? [1] : [],
        });
        assert.equal(slotPriority(slot(100, 150)), 0);
        assert.ok(slotPriority(slot(900, 950)) < slotPriority(slot(1800, 1850)));
        assert.equal(slotPriority(slot(0, 0, false)), Number.MAX_SAFE_INTEGER);
    } finally {
        delete globalThis.window;
    }
});
