'use strict';

const { randomUUID, createHash } = require('node:crypto');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs/promises');
const { O_NOFOLLOW, O_RDONLY, O_NONBLOCK } = require('node:fs').constants;
const os = require('node:os');
const { parseEnv } = require('node:util');
const path = require('node:path');
const { performance } = require('node:perf_hooks');

class AcceptanceError extends Error {}

function requireCheck(ok, reason) {
    if (!ok) throw new AcceptanceError(reason);
}

// Keep the disposable clock's title distinct from title-url. Both now
// appear in the generated form, so a prefix label match is ambiguous.
async function stageNamedClock(dialog, title) {
    let step = 'open optional clock settings';
    try {
        await dialog.getByText('Optional settings', { exact: true }).click();
        step = 'fill the exact clock title input';
        await dialog.getByLabel('title', { exact: true }).fill(title);
        step = 'verify that only the clock title is selected';
        requireCheck(await dialog.getByRole('checkbox', { name: 'Set title', exact: true }).isChecked(),
            'The clock title was not selected for creation.');
        requireCheck(!await dialog.getByRole('checkbox', { name: 'Set title url', exact: true }).isChecked(),
            'The clock title URL was unexpectedly selected for creation.');
        step = 'stage the named clock';
        await dialog.getByRole('button', { name: 'Stage creation', exact: true }).click();
        await dialog.waitFor({ state: 'hidden' });
    } catch (error) {
        if (error instanceof AcceptanceError) throw error;
        // Browser exceptions may contain rendered configuration data. Report
        // the fixed operation name rather than including a raw exception.
        throw new AcceptanceError('Could not ' + step + '.');
    }
}

function disjoint(left, right) {
    return left !== right && !left.startsWith(right === '/' ? '/' : right + '/') && !right.startsWith(left === '/' ? '/' : left + '/');
}

function checkIsolation(test, reference, config, recovery, port, owner) {
    requireCheck(test.id && reference.id && test.id !== reference.id, 'Isolated and reference containers must be different.');
    requireCheck(test.running && test.isolated === 'true' && test.user === owner && !owner.startsWith('0:'), 'The editor test must be running with non-root isolation.');
    const writable = test.mounts.filter(mount => mount.RW);
    requireCheck(writable.length === 2 && [
        ['/app/config', config], ['/app/config-editor-recovery', recovery],
    ].every(([destination, source]) => writable.some(mount =>
        mount.Type === 'bind' && mount.Destination === destination && mount.Source === source)),
    'Writable mounts do not match the private editor paths.');
    requireCheck(test.mounts.length === new Set(test.mounts.map(mount => mount.Destination)).size &&
        test.mounts.every(mount => mount.RW || ['/app/assets', '/etc/localtime', '/etc/timezone'].includes(mount.Destination)),
    'The editor has an unexpected or shadowing mount.');
    for (const mount of reference.mounts) {
        requireCheck(mount.Source && disjoint(config, mount.Source) && disjoint(recovery, mount.Source),
            'A private editor path overlaps a reference mount.');
    }
    const publish = test.ports?.['8080/tcp'] ?? [];
    requireCheck(publish.some(binding => ['0.0.0.0', '127.0.0.1'].includes(binding.HostIp) && binding.HostPort === port),
        'The isolated editor port does not match the loopback endpoint.');
}

function inspect(name) {
    const format = ['.Id', '.State.Running', '(index .Config.Labels "com.glance.test.editor-isolation")', '.Config.User', '.Mounts', '.NetworkSettings.Ports']
        .map(value => '{{json ' + value + '}}').join('\n');
    try {
        const [id, running, isolated, user, mounts, ports] = execFileSync(
            'docker', ['inspect', '--type', 'container', '--format', format, '--', name],
            { encoding: 'utf8', timeout: 5000, stdio: ['ignore', 'pipe', 'pipe'] },
        ).trim().split('\n').map(line => JSON.parse(line));
        return { id, running, isolated, user, mounts, ports };
    } catch {
        throw new AcceptanceError('Cannot inspect both test and reference containers. Start the isolated editor with make test-editor-start.');
    }
}

async function identity(runtime, referenceName, config, recovery, local, expectedID) {
    const test = inspect(runtime);
    const reference = inspect(referenceName);
    for (const mount of reference.mounts) {
        mount.Source = await fs.realpath(mount.Source);
    }
    for (const location of [config, recovery]) {
        const info = await fs.lstat(location);
        requireCheck(info.isDirectory() && await fs.realpath(location) === location &&
            info.uid === process.getuid() && (info.mode & 0o077) === 0, 'Private configuration and recovery paths must be owned, private directories.');
    }
    checkIsolation(test, reference, config, recovery, local.port, process.getuid() + ':' + process.getgid());
    requireCheck(!expectedID || expectedID === test.id, 'The isolated container changed during acceptance.');
    return test.id;
}

const sum = bytes => createHash('sha256').update(bytes).digest('hex');

async function capture(directory) {
    const entries = new Map();
    let bytes = 0;
    async function walk(folder) {
        requireCheck(await fs.realpath(folder) === folder, 'A private configuration directory changed during the inventory.');
        for (const name of await fs.readdir(folder)) {
            const filename = path.join(folder, name);
            const info = await fs.lstat(filename);
            const key = path.relative(directory, filename);
            requireCheck(entries.size < 10000, 'Private configuration exceeds the acceptance inventory bound.');
            const metadata = [info.mode, info.uid, info.gid, info.nlink].join(':');
            if (info.isDirectory()) {
                entries.set(key, { metadata });
                await walk(filename);
            } else if (info.isSymbolicLink()) {
                entries.set(key, { metadata, hash: sum(await fs.readlink(filename)) });
            } else {
                bytes += info.size;
                requireCheck(info.isFile() && bytes <= 64 * 1024 * 1024, 'Private configuration exceeds the acceptance file bound.');
                const file = await fs.open(filename, O_RDONLY | O_NOFOLLOW | O_NONBLOCK);
                let content;
                try {
                    const opened = await file.stat();
                    requireCheck(opened.dev === info.dev && opened.ino === info.ino && opened.size === info.size,
                        'A configuration file changed during the inventory.');
                    content = Buffer.alloc(info.size);
                    const { bytesRead } = await file.read({ buffer: content, position: 0 });
                    const current = await file.stat();
                    requireCheck(bytesRead === info.size && current.size === info.size && current.mtimeMs === info.mtimeMs,
                        'A configuration file changed during the inventory.');
                } finally {
                    await file.close();
                }
                entries.set(key, { metadata, hash: sum(content), content: /\.ya?ml$/i.test(key) ? content : undefined });
            }
        }
    }
    await walk(directory);
    return entries;
}

function changedFiles(before, after) {
    return [...new Set([...before.keys(), ...after.keys()])].filter(key => {
        const a = before.get(key);
        const b = after.get(key);
        return !a || !b || a.hash !== b.hash || a.metadata !== b.metadata;
    });
}

function checkInsertion(before, after, title) {
    const changes = changedFiles(before, after);
    requireCheck(changes.length === 1, 'The creation must change exactly one isolated YAML file.');
    const original = before.get(changes[0]);
    const candidate = after.get(changes[0]);
    requireCheck(original?.content && candidate?.content && original.metadata === candidate.metadata,
        'The changed YAML source or its permissions could not be verified.');
    const lines = candidate.content.toString('latin1').match(/[^\n]*\n|[^\n]+$/g) ?? [];
    const matches = [];
    for (const [index, line] of lines.entries()) {
        if (line.trim() !== 'title: "' + title + '"') continue;
        if (/^ *- type: clock\r?\n$/.test(lines[index - 1] ?? '')) matches.push(index - 1);
    }
    requireCheck(matches.length === 1, 'The disposable insertion was not uniquely identified.');
    lines.splice(matches[0], 2);
    requireCheck(Buffer.from(lines.join(''), 'latin1').equals(original.content), 'Creation changed unrelated YAML bytes.');
}

async function restoreOwnedChange(baseline, current, title, remove) {
    if (!changedFiles(baseline, current).length) return false;
    checkInsertion(baseline, current, title);
    await remove();
    return true;
}

function configuredURL(value, local = false) {
    requireCheck(value, local
        ? "The HTTP loopback URL is required."
        : "TEST_EDITOR_URL is required.");
    let url;
    try {
        url = new URL(value);
    } catch {
        throw new AcceptanceError(local
            ? "The HTTP loopback URL is invalid."
            : "TEST_EDITOR_URL is invalid.");
    }
    requireCheck(!url.username && !url.password && !url.search && !url.hash &&
        (local ? url.protocol === 'http:' && url.hostname === '127.0.0.1' && url.port && url.pathname === '/' : url.protocol === 'https:'),
    'Use an HTTPS test editor URL and an explicit HTTP loopback port.');
    return url;
}

function newDiagnostics() {
    const steps = [];
    let stage = 'setup';
    return {
        begin(name) { stage = name; },
        pass(details = {}) {
            steps.push({ stage, result: 'pass', ...details });
            console.log('PASS ' + stage + (Object.keys(details).length ? ' ' + JSON.stringify(details) : ''));
        },
        async failed(error) {
            const reason = error instanceof AcceptanceError ? error.message :
                "A browser, filesystem or setup assertion failed. Inspect the last recorded step.";
            const directory = await fs.mkdtemp(path.join(os.tmpdir(), 'glance-editor-acceptance.'));
            const output = path.join(directory, 'report.json');
            await fs.writeFile(output, JSON.stringify({ failed: stage, reason, steps }, null, 2) + '\n', { mode: 0o600 });
            console.error('FAIL ' + stage + '. ' + reason + ' Sanitized diagnostic: ' + output);
        },
    };
}

async function run(deps) {
    const report = newDiagnostics();
    let browser, lock;
    try {
        await acceptance(deps, report, value => { browser = value; }, value => { lock = value; });
    } catch (error) {
        process.exitCode = 1;
        try {
            await report.failed(error);
        } catch {
            console.error('FAIL could not write the sanitized acceptance report.');
        }
    } finally {
        const cleanup = await Promise.allSettled([
            browser?.close(), lock ? fs.rmdir(lock) : undefined,
        ]);
        if (cleanup.some(result => result.status === 'rejected')) {
            console.error('FAIL could not close the browser or release the private acceptance lock.');
            process.exitCode = 1;
        }
    }
}

async function acceptance({ chromium, signIn, openManagement, submitReview }, report, openBrowser, holdLock) {
    const [directory, container, reference, loopback] = process.argv.slice(3);
    report.begin("acceptance prerequisites");
    const settings = [
        "TEST_EDITOR_URL",
        "TEST_EDITOR_USERNAME",
        "TEST_EDITOR_PASSWORD",
    ];
    if (settings.some(key => !process.env[key])) {
        let privateSettings;
        try {
            privateSettings = parseEnv(await fs.readFile(".env.test", "utf8"));
        } catch (error) {
            if (error.code !== "ENOENT") {
                throw new AcceptanceError("Could not read or parse the private acceptance environment.");
            }
            privateSettings = {};
        }
        for (const key of settings) {
            if (!process.env[key] && privateSettings[key]) {
                process.env[key] = privateSettings[key];
            }
        }
    }
    for (const key of settings) {
        requireCheck(process.env[key], "Missing acceptance setting: " + key);
    }
    const remote = configuredURL(process.env.TEST_EDITOR_URL);
    const local = configuredURL(loopback, true);
    const base = remote.href.replace(/\/$/, '');
    const direct = local.origin + remote.pathname.replace(/\/$/, '');
    const editor = '/api/config-inspector/editor';
    const snapshot = '/api/config-inspector/snapshot';
    const transaction = editor + '/transactions';
    const config = path.resolve(directory, 'config');
    const recovery = path.resolve(directory, 'recovery');
    const user = process.env.TEST_EDITOR_USERNAME;
    const password = process.env.TEST_EDITOR_PASSWORD;
    requireCheck(user && password, 'Configure the local acceptance account in .env.test.');
    report.pass();
    report.begin('runtime isolation');
    const id = await identity(container, reference, config, recovery, local);
    const lock = path.resolve(directory, 'acceptance.lock');
    await fs.mkdir(lock, { mode: 0o700 });
    holdLock(lock);
    const baseline = await capture(config);
    report.pass();

    report.begin('authorized local login and proxy identity');
    const browser = await chromium.launch({
        executablePath: process.env.GLANCE_VISUAL_CHROME || '/usr/bin/google-chrome',
        args: ['--no-sandbox'],
    });
    openBrowser(browser);
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
    const login = await signIn(context, user, direct, password).catch(() => {
        throw new AcceptanceError('Local sign-in failed. Check the private acceptance account and password.');
    });
    const token = login.headers()['set-cookie']?.match(/(?:^|,\s*)session_token=([^;,\r\n]+)/)?.[1];
    requireCheck(token, 'Local authentication did not issue a session.');
    await context.addCookies([{ name: 'session_token', value: token, url: base + '/', httpOnly: true, secure: true }]);
    async function readState(origin, isDirect = false) {
        const response = await context.request.get(origin + snapshot, {
            maxRedirects: 0, timeout: 5000,
            headers: { 'Cache-Control': 'no-cache', ...(isDirect ? { Cookie: 'session_token=' + token } : {}) },
        });
        requireCheck(response.ok(), 'The authenticated snapshot was unavailable.');
        const current = await response.json();
        requireCheck(current.snapshot && current.revision && current.revision === current.observedRevision && !current.rejected,
            'The runtime has no accepted current snapshot.');
        return current;
    }
    async function pairedState() {
        await identity(container, reference, config, recovery, local, id);
        const [near, far] = await Promise.all([readState(direct, true), readState(base)]);
        requireCheck(near.revision === far.revision, 'HTTPS and loopback are not serving the same isolated revision.');
        return far;
    }
    let state = await pairedState();
    report.pass();
    const page = await context.newPage();
    page.setDefaultTimeout(7500);
    const { editorFieldKey } = await import('../../internal/glance/static/js/config-inspector-editor.js');
    let caps, incomplete, loadedScope, currentMeasurements;
    const scopedResponse = response => new URL(response.url()).pathname === new URL(base + editor).pathname &&
        response.request().method() === 'GET' && new URL(response.url()).searchParams.has('scope');
    async function readCapabilities(reply, expected) {
        requireCheck(reply.ok(), 'The isolated editor capability endpoint was unavailable.');
        const requested = await reply.json();
        requireCheck(requested.snapshotRevision === state.revision && requested.scope === expected,
            'Capability, selected context and isolated revision disagree.');
        requireCheck(Array.isArray(requested.fields) && requested.enumeration, 'The isolated editor did not return capability metadata.');
        loadedScope = requested.scope;
        caps = requested.fields;
        incomplete = requested.enumeration.selectorLimit || requested.enumeration.fieldLimit;
        const banner = page.locator('[data-inspector-edit-limits]');
        await page.locator('[data-inspector-mode][data-editor-scope=' + JSON.stringify(expected) + ']').waitFor();
        if (incomplete) await banner.waitFor({ state: 'visible' });
        else await banner.waitFor({ state: 'hidden' });
        const elapsed = reply.request().timing().responseEnd;
        currentMeasurements = {
            ...requested.enumeration, handles: caps.length, sourceProven: requested.sourceProven,
            capabilityRequestMS: elapsed >= 0 ? Math.round(elapsed) : null,
        };
        return currentMeasurements;
    }
    async function refresh() {
        state = await pairedState();
        const began = performance.now();
        const [reply, response] = await Promise.all([
            page.waitForResponse(scopedResponse, { timeout: 15000 }),
            page.goto(base + '/api/config-inspector/workspace', { timeout: 15000 }),
        ]);
        requireCheck(response?.ok() && new URL(page.url()).origin === remote.origin, 'Editor workspace could not be opened.');
        const measurements = await readCapabilities(reply, new URL(reply.url()).searchParams.get('scope'));
        return { ...measurements, workspaceAndCapabilityMS: Math.round(performance.now() - began) };
    }
    async function changeScope(expected, select) {
        if (loadedScope === expected) {
            await select();
            return currentMeasurements;
        }
        const [reply] = await Promise.all([
            page.waitForResponse(response => scopedResponse(response) && new URL(response.url()).searchParams.get('scope') === expected, { timeout: 15000 }),
            select(),
        ]);
        return readCapabilities(reply, expected);
    }

    const cfg = page.getByRole('combobox', { name: 'Configuration', exact: true });
    const pages = page.getByRole('combobox', { name: 'Page', exact: true });
    const keyOf = field => editorFieldKey(field, state.snapshot)?.split(':')[0];
    const row = key => page.locator('[data-tree-key=' + JSON.stringify(key) + ']');
    const own = key => row(key).locator(':scope > .inspector-tree-line');
    function control(field, scope = page) {
        return scope.locator('[data-editor-handle=' + JSON.stringify(field.handle) + ']');
    }
    async function selectPage(number) {
        const membership = state.snapshot.dashboards.findIndex(item => item.pages.includes(number));
        requireCheck(membership >= 0, 'The requested page has no dashboard membership.');
        await changeScope('page:' + membership + ':' + number, async () => {
            if (await cfg.inputValue() !== String(membership)) await cfg.selectOption(String(membership));
            if (await pages.inputValue() !== String(number)) await pages.selectOption(String(number));
        });
        return membership;
    }
    async function selectGlobal() {
        return changeScope('global', async () => {
            if (await cfg.inputValue() !== 'global') await cfg.selectOption('global');
        });
    }
    async function reveal(key) {
        requireCheck(/^(page|global)\.\d+(\.\d+)*$/.test(key ?? ''), 'The backend capability has no valid tree coordinate.');
        const parts = key.split('.');
        for (let end = 2; end < parts.length; end++) {
            const parent = parts.slice(0, end).join('.');
            if (await row(parent).getAttribute('aria-expanded') === 'false') {
                await own(parent).locator('[data-tree-toggle]').click();
            }
        }
    }
    async function picker(field, micro) {
        requireCheck(field, incomplete
            ? 'The required Add handle is missing and capability enumeration is incomplete.'
            : 'The required Add handle is unavailable under this snapshot’s source, placement or access rules.');
        const key = keyOf(field);
        await reveal(key);
        const target = own(key);
        const menu = target.locator('summary');
        if (await menu.count()) await menu.click();
        await control(field, target).click();
        const dialog = page.getByRole('dialog', { name: micro ? 'Micro-widget library' : 'Widget library' });
        await dialog.waitFor({ state: 'visible' });
        await dialog.getByRole('button', { name: 'Clock', exact: true }).waitFor();
        if (micro) requireCheck(await dialog.getByRole('button', { name: 'Analog clock', exact: true }).count() === 0,
            'The micro-widget picker exposed an ordinary widget.');
        return dialog;
    }
    async function closePicker(dialog) {
        await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
        await dialog.waitFor({ state: 'hidden' });
    }
    function newsBar() {
        const name = process.env.TEST_EDITOR_NEWS_PAGE || 'News';
        const number = state.snapshot.pages.findIndex(item => item.label === name);
        requireCheck(number >= 0, 'The News page is missing from the isolated snapshot.');
        const pageNode = state.snapshot.pages[number];
        const bars = [];
        for (const region of ['head-widgets', 'bottom-widgets']) {
            const label = region === 'head-widgets' ? 'Head widgets' : 'Bottom widgets';
            const group = pageNode.children.find(item => item.label === label);
            group?.children?.forEach((item, index) => {
                if (item.type === 'status-bar') bars.push({ region, index, item });
            });
        }
        requireCheck(bars.length === 1, 'The News page must have one identifiable status bar.');
        const bar = bars[0];
        const field = caps.find(item => item.page === number &&
            item.region === bar.region && item.widgets?.length === 1 && item.widgets[0] === bar.index &&
            item.property === 'append-widget' && item.catalog === 'micro');
        return { number, bar, field };
    }
    function microItems(bar) {
        const children = bar.item.children ?? [];
        return children.length === 1 && children[0].label === 'Child widgets' ? children[0].children ?? [] : children;
    }
    function signatures(bar) {
        return microItems(bar).map(item => [item.type, item.label]);
    }
    async function apply(current) {
        const verified = await pairedState();
        requireCheck(verified.revision === current, 'The isolated revision changed before Apply.');
        const [response] = await Promise.all([
            page.waitForResponse(response => response.url() === base + transaction && response.request().method() === 'POST', { timeout: 15000 }),
            submitReview(page, page.getByRole('button', { name: 'Review & apply', exact: true })),
        ]);
        const result = await response.json();
        requireCheck(response.ok() && result.outcome === 'activated' && result.revision && result.revision !== current,
            'The mutation did not activate a new isolated revision.');
        await page.locator('[data-inspector-status]').filter({ hasText: 'Changes applied.' }).waitFor();
        await page.locator('[data-inspector-mode][data-display="editable"][data-editor-scope]:not([data-editor-scope=""])').waitFor();
        // The browser must finish the post-activation capability refresh before
        // we navigate to a fresh workspace for the next source proof.
        await page.locator('[data-inspector-refresh]:enabled').waitFor();
        const accepted = await pairedState();
        requireCheck(result.revision === accepted.revision, 'The active runtime revision does not match the transaction.');
    }

    report.begin('editor availability and capabilities');
    const measurements = await refresh();
    const availability = await context.request.get(base + editor + '/availability', { maxRedirects: 0, timeout: 5000 });
    requireCheck(availability.ok(), 'The isolated editor availability endpoint was unavailable.');
    const summary = await availability.json();
    requireCheck(summary.writable > 0, 'The editor availability summary did not identify writable controls.');
    report.pass({ ...measurements, aggregateAvailability: summary.writable });
    report.begin('global and dashboard navigation');
    const news = newsBar();
    const globalMeasurements = await selectGlobal();
    await pages.waitFor({ state: 'hidden' });
    // Visit a later page explicitly: it must not depend on the earlier pages'
    // handle budget. Only report counts, not configuration values or names.
    const laterPage = state.snapshot.dashboards.flatMap(item => item.pages).reduce((last, number) => Math.max(last, number), news.number);
    await selectPage(laterPage);
    const laterMeasurements = currentMeasurements;
    const dashboard = await selectPage(news.number);
    await pages.waitFor({ state: 'visible' });
    const renderedPages = await pages.locator('option').evaluateAll(options => options.map(option => Number(option.value)));
    requireCheck(JSON.stringify(renderedPages) === JSON.stringify(state.snapshot.dashboards[dashboard].pages),
        'The Page menu differs from the backend dashboard membership.');
    report.pass({ global: globalMeasurements, laterPage: laterMeasurements, selectedPage: currentMeasurements });

    for (const name of ['dashboard', 'page']) {
        report.begin(name + ' management menu');
        const menu = await openManagement(page, name);
        await menu.getByRole('button', { name: 'Configure ' + name, exact: true }).waitFor();
        const inputs = menu.locator('[data-editor-handle]');
        const actual = await inputs.evaluateAll(items => items.map(item => item.dataset.editorHandle));
        for (const input of await inputs.all()) {
            requireCheck(await input.isVisible(), 'A management capability was rendered as a hidden control.');
        }
        const pageOps = new Set(['create-page', 'duplicate-page', 'rename-page', 'change-page-route', 'remove-page', 'move-page-up', 'move-page-down', 'remove-from-dashboard', 'add-existing-page']);
        const applicable = caps.filter(field => {
            const key = keyOf(field);
            const onPage = field.page === news.number;
            const ownDashboard = field.dashboard === dashboard;
            if (name === 'dashboard') return ownDashboard && (
                (key === 'dashboard-tools.' + dashboard && !pageOps.has(field.property)) ||
                (onPage && field.property === 'create-dashboard'));
            return pageOps.has(field.property) && (
                (ownDashboard && (onPage || field.scope === 'dashboard-layout')) ||
                (field.dashboard === undefined && key === 'page.' + news.number));
        });
        requireCheck(actual.length === applicable.length && applicable.every(field => actual.includes(field.handle)),
            'Management menu actions differ from backend capabilities.');
        const guidance = await menu.locator('small').allTextContents();
        // These are static application messages. Keep only known categories in diagnostics.
        const unavailable = [
            [/may not have been checked/, 'enumeration incomplete'],
            [/verified write to it and every reference/, 'delete requires one verified file'],
            [/writable definition and reference/, 'create requires compatible source and access rules'],
            [/cannot be renamed here/, 'rename restricted by dashboard policy'],
            [/No structural actions/, 'no verified structural actions'],
        ].filter(([pattern]) => guidance.some(line => pattern.test(line))).map(([, reason]) => reason);
        await menu.locator('summary').click();
        report.pass({ mappedActions: actual.length, unavailable });
    }

    report.begin('global footer picker');
    await selectGlobal();
    const footer = caps.find(item => item.scope === 'footer' && item.property === 'append-widget' && item.catalog === 'micro' && !item.widgets?.length);
    await closePicker(await picker(footer, true));
    report.pass({ eligibleSides: caps.filter(item => item.scope === 'footer' && item.property === 'append-widget' && !item.widgets?.length).length });
    const allPages = [...new Set([news.number, ...state.snapshot.dashboards.flatMap(item => item.pages)])];
    for (const [label, nested] of [['existing column picker', false], ['nested widget group picker', true]]) {
        report.begin(label);
        let location;
        for (const number of allPages) {
            await selectPage(number);
            location = caps.find(item => item.region === 'widgets' && item.property === 'append-widget' && item.catalog === 'widget' && Boolean(item.widgets?.length) === nested);
            if (location) break;
        }
        await closePicker(await picker(location, false));
        report.pass();
    }

    const title = 'Editor acceptance ' + randomUUID().slice(0, 12);
    const originalItems = JSON.stringify(signatures(news.bar));
    async function stageClock() {
        let dialog;
        try {
            await selectPage(news.number);
            dialog = await picker(newsBar().field, true);
            await dialog.getByRole('button', { name: 'Clock', exact: true }).click();
        } catch (error) {
            if (error instanceof AcceptanceError) throw error;
            throw new AcceptanceError('Could not open the News status bar clock creation form.');
        }
        await stageNamedClock(dialog, title);
    }
    report.begin('draft staging and discard');
    await stageClock();
    await selectGlobal();
    requireCheck(await page.getByRole('button', { name: 'Discard', exact: true }).isEnabled(), 'The staged clock was lost when changing configuration contexts.');
    await selectPage(news.number);
    await page.getByRole('button', { name: 'Discard', exact: true }).click();
    await page.getByRole('dialog', { name: 'Discard draft?' }).getByRole('button', { name: 'Discard draft', exact: true }).click();
    requireCheck(changedFiles(baseline, await capture(config)).length === 0 && (await pairedState()).revision === state.revision,
        'Discard changed the isolated configuration.');
    report.pass();

    async function removeClock() {
        await refresh();
        await selectPage(news.number);
        const { bar, field } = newsBar();
        requireCheck(microItems(bar).filter(item => item.label === title).length === 1,
            'The activated isolated status bar does not contain one disposable clock.');
        const parent = keyOf(field);
        await reveal(parent);
        if (await row(parent).getAttribute('aria-expanded') === 'false') await own(parent).locator('[data-tree-toggle]').click();
        const child = row(parent).getByRole('treeitem', { name: title + ', clock', exact: true });
        await child.locator(':scope > .inspector-tree-line .inspector-tree-label').click();
        await page.getByRole('button', { name: 'Remove widget', exact: true }).click();
        await apply(state.revision);
        await refresh();
        requireCheck(JSON.stringify(signatures(newsBar().bar)) === originalItems, 'Removal did not restore the original status bar.');
        requireCheck(changedFiles(baseline, await capture(config)).length === 0, 'Removal did not restore the original configuration bytes and permissions.');
    }

    report.begin('News clock Apply, activation and YAML preservation');
    try {
        await stageClock();
        requireCheck(changedFiles(baseline, await capture(config)).length === 0, 'Private configuration changed before Apply.');
        await apply(state.revision);
        await refresh();
        const items = signatures(newsBar().bar);
        requireCheck(items.filter(item => item[1] === title && item[0] === 'clock').length === 1 &&
            JSON.stringify(items.filter(item => item[1] !== title)) === originalItems,
        'The accepted status bar lost or changed an existing item.');
        checkInsertion(baseline, await capture(config), title);
        report.pass({ activated: true, changedYAMLFiles: 1, unrelatedBytesPreserved: true });

        report.begin('New include persistence and detachment');
        const inserted = await capture(config);
        const [source] = changedFiles(baseline, inserted);
        const filename = 'phase5-acceptance-' + randomUUID().slice(0, 12) + '.yml';
        const fragment = path.join(path.dirname(source), filename);
        requireCheck(!inserted.has(fragment), 'The disposable include name already exists.');
        const selectClock = async () => {
            await selectPage(news.number);
            const parent = keyOf(newsBar().field);
            await reveal(parent);
            if (await row(parent).getAttribute('aria-expanded') === 'false') await own(parent).locator('[data-tree-toggle]').click();
            await row(parent).getByRole('treeitem', { name: title + ', clock', exact: true })
                .locator(':scope > .inspector-tree-line .inspector-tree-label').click();
        };
        await selectClock();
        report.begin("New include: open extraction controls");
        const extract = page.getByRole("button", { name: "Extract to new include", exact: true });
        if (!await extract.isVisible()) {
            await page.getByText("Include options", { exact: true }).click();
        }
        await extract.click();
        report.begin("New include: configure extraction");
        const fileDialog = page.getByRole('dialog', { name: 'Extract to new include', exact: true });
        await fileDialog.getByRole('textbox', { name: 'Include filename' }).fill(filename);
        await fileDialog.getByRole("button", { name: "Stage file change" }).click();
        report.begin("New include: Apply extraction");
        await apply(state.revision);
        await refresh();
        report.begin("New include: verify persisted fragment and YAML bytes");
        const extracted = await capture(config);
        const generated = extracted.get(fragment);
        requireCheck(changedFiles(inserted, extracted).sort().join('|') === [source, fragment].sort().join('|') &&
            generated?.content && (Number(generated.metadata.split(':')[0]) & 0o777) === 0o600 &&
            Number(generated.metadata.split(':')[3]) === 1, 'Extraction did not create one qualified private fragment.');
        const before = inserted.get(source);
        const parent = extracted.get(source);
        const lines = before.content.toString('latin1').match(/[^\n]*\n|[^\n]+$/g) ?? [];
        const position = lines.findIndex(line => line.trim() === 'title: "' + title + '"') - 1;
        requireCheck(position >= 0 && parent.metadata === before.metadata, 'The extraction parent could not be verified.');
        const [, indent, ending] = /^( *)- type: clock(\r?\n)$/.exec(lines[position]) ?? [];
        requireCheck(indent !== undefined &&
            generated.content.equals(Buffer.from(lines.slice(position, position + 2).map(line => line.slice(indent.length)).join(''), 'latin1')),
            'Extraction changed the clock definition bytes.');
        lines.splice(position, 2, indent + '$include: ' + filename + ending);
        requireCheck(parent.content.equals(Buffer.from(lines.join(''), 'latin1')) &&
            microItems(newsBar().bar).some(item => item.label === title), 'Extraction changed unrelated bytes or lost the runtime item.');
        await selectClock();
        report.begin("New include: open detachment controls");
        const inline = page.getByRole("button", { name: "Inline and keep include file", exact: true });
        if (!await inline.isVisible()) {
            await page.getByText("Include options", { exact: true }).click();
        }
        await inline.click();
        report.begin("New include: Apply detachment");
        await apply(state.revision);
        await refresh();
        report.begin("New include: verify detachment and retained fragment");
        const detached = await capture(config);
        requireCheck(changedFiles(inserted, detached).join('|') === fragment && changedFiles(extracted, detached).join('|') === source,
            'Inlining did not restore the reference bytes and preserve the fragment.');
        await identity(container, reference, config, recovery, local, id);
        report.begin("New include: clean up disposable fragment");
        await fs.unlink(path.join(config, fragment));
        requireCheck(changedFiles(inserted, await capture(config)).length === 0, 'The disposable fragment was not cleaned up.');
        report.begin("New include persistence and detachment");
        report.pass({ activated: true, createdFragment: true, detachedWithoutDeletion: true });
        report.begin('News clock removal and exact restoration');
        await removeClock();
    } catch (failure) {
        // Retry through the UI only when the difference is our own insertion.
        try {
            if (await restoreOwnedChange(baseline, await capture(config), title, removeClock)) {
                console.log('PASS restored the disposable clock change during cleanup.');
            }
        } catch {
            console.error('Automatic restoration could not be verified. The isolated runtime was retained for investigation.');
        }
        throw failure;
    }
    report.pass({ activated: true, originalConfigurationRestored: true });
}

module.exports = { run, checkIsolation, changedFiles, checkInsertion, configuredURL, restoreOwnedChange, stageNamedClock };
