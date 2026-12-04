'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');
const { checkIsolation, checkInsertion, changedFiles, configuredURL, restoreOwnedChange, stageNamedClock } = require('./config-editor-acceptance.js');

const config = '/private/test/config';
const recovery = '/private/test/recovery';
const owner = '1001:1001';
const port = '18080';

function isolated() {
    return {
        id: 'isolated', running: true, isolated: 'true', user: owner,
        mounts: [
            { Type: 'bind', Destination: '/app/config', Source: config, RW: true },
            { Type: 'bind', Destination: '/app/config-editor-recovery', Source: recovery, RW: true },
            { Type: 'bind', Destination: '/app/assets', Source: '/production/assets', RW: false },
        ],
        ports: { '8080/tcp': [{ HostIp: '0.0.0.0', HostPort: port }] },
    };
}

test('acceptance requires exact private binds, a non-root isolated container and its published port', () => {
    const reference = { id: 'reference', mounts: [{ Source: '/production/config' }, { Source: '/production/assets' }] };
    const verify = candidate => checkIsolation(candidate, reference, config, recovery, port, owner);
    assert.doesNotThrow(() => verify(isolated()));
    for (const [change, expected] of [
        [container => { container.id = reference.id; }, /must be different/],
        [container => { container.isolated = 'false'; }, /non-root isolation/],
        [container => { container.user = '0:0'; }, /non-root isolation/],
        [container => { container.mounts[0].Source = '/production/config'; }, /private editor paths/],
        [container => { container.mounts[2].RW = true; }, /Writable mounts/],
        [container => { container.mounts.push({ Destination: '/app/config/private', RW: false }); }, /shadowing mount/],
        [container => { container.ports = {}; }, /loopback endpoint/],
    ]) {
        const candidate = isolated();
        change(candidate);
        assert.throws(() => verify(candidate), expected);
    }
    assert.throws(() => checkIsolation(isolated(), { ...reference, mounts: [{ Source: '/private' }] },
        config, recovery, port, owner), /overlaps/);
    assert.throws(() => checkIsolation(isolated(), { ...reference, mounts: [{ Source: '/private/test/config/include' }] },
        config, recovery, port, owner), /overlaps/);
});

test('acceptance URLs constrain credential submission to HTTP loopback and the UI to explicit HTTPS', () => {
    assert.equal(configuredURL('http://127.0.0.1:18080/', true).port, '18080');
    assert.equal(configuredURL('https://editor.example/glance/').pathname, '/glance/');
    for (const url of ['http://other.example:18080/', 'http://127.0.0.1:18080/elsewhere', 'http://127.0.0.1/']) {
        assert.throws(() => configuredURL(url, true), /loopback/);
    }
    for (const url of ['http://editor.example', 'https://user:secret@editor.example', 'https://editor.example/?token=secret']) {
        assert.throws(() => configuredURL(url), /HTTPS/);
    }
});

function yaml(text, hash, metadata = 'mode') {
    return { metadata, hash, content: Buffer.from(text) };
}

test('disposable insertion proof checks every unrelated byte, file and permission', () => {
    const original = '        - type: clock # Qué hora\r\n          title: Existing\r\n';
    const entry = '        - type: clock\r\n          title: "Editor acceptance abc"\r\n';
    const before = new Map([['page.yml', yaml(original, 'original')], ['.env', { metadata: 'mode', hash: 'private' }]]);
    const appended = new Map(before).set('page.yml', yaml(original + entry, 'candidate'));
    const prepended = new Map(before).set('page.yml', yaml(entry + original, 'candidate'));
    for (const outcome of [appended, prepended]) {
        assert.doesNotThrow(() => checkInsertion(before, outcome, 'Editor acceptance abc'));
    }
    assert.deepEqual(changedFiles(before, new Map(before)), []);
    assert.throws(() => checkInsertion(before, new Map(appended).set('.env', { hash: 'altered' }), 'Editor acceptance abc'), /exactly one/);
    assert.throws(() => checkInsertion(before, new Map(appended).set('page.yml', yaml(original + entry, 'changed', 'chmod')), 'Editor acceptance abc'), /permissions/);
    assert.throws(() => checkInsertion(before, new Map(appended).set('page.yml', yaml(original.replace('Qué', 'Que') + entry, 'changed')), 'Editor acceptance abc'), /unrelated YAML bytes/);
    assert.throws(() => checkInsertion(before, new Map(appended).set('page.yml', yaml(original + entry + entry, 'changed')), 'Editor acceptance abc'), /uniquely/);
});

test('failure cleanup only invokes removal for the exact disposable insertion', async () => {
    const title = 'Editor acceptance abc';
    const original = '    - type: clock\n';
    const added = original + '    - type: clock\n      title: "' + title + '"\n';
    const before = new Map([['page.yml', yaml(original, 'original')]]);
    let calls = 0;
    const remove = async () => { calls++; };
    assert.equal(await restoreOwnedChange(before, new Map(before), title, remove), false);
    await assert.rejects(restoreOwnedChange(before, new Map([['page.yml', yaml(added + '# independent\n', 'other')]]),
        title, remove), /unrelated YAML bytes/);
    assert.equal(calls, 0);
    assert.equal(await restoreOwnedChange(before, new Map([['page.yml', yaml(added, 'candidate')]]), title, remove), true);
    assert.equal(calls, 1);
});

test('named clock acceptance selects only the exact title and stages the form', async () => {
    const labels = ['title', 'title url'];
    const calls = [];
    const dialog = {
        getByText(text, options) {
            assert.equal(text, 'Optional settings');
            assert.equal(options.exact, true);
            return { click: async () => calls.push('open') };
        },
        getByLabel(text, options) {
            const matches = labels.filter(label => options.exact ? label === text : label.startsWith(text));
            assert.deepEqual(matches, ['title']);
            return { fill: async value => calls.push(value) };
        },
        getByRole(role, options) {
            assert.equal(options.exact, true);
            if (role === 'checkbox') return { isChecked: async () => options.name === 'Set title' };
            assert.equal(role, 'button');
            assert.equal(options.name, 'Stage creation');
            return { click: async () => calls.push('stage') };
        },
        waitFor: async options => assert.deepEqual(options, { state: 'hidden' }),
    };
    await stageNamedClock(dialog, 'Disposable clock');
    assert.deepEqual(calls, ['open', 'Disposable clock', 'stage']);
    // A locator failure must not include potentially sensitive browser output.
    dialog.getByLabel = () => { throw new Error('private browser output'); };
    await assert.rejects(stageNamedClock(dialog, 'Disposable clock'), {
        message: 'Could not fill the exact clock title input.',
    });
});
