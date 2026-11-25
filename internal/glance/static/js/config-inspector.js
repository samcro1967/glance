import { createInspectorEditor } from './config-inspector-editor.js';

const root = document.querySelector('[data-config-inspector]');
const find = name => root.querySelector('[data-inspector-' + name + ']');
const status = find('status');
const content = find('content');
const refresh = find('refresh');
const dashboard = find('dashboard');
const page = find('page');
const outline = find('outline');
const layout = find('layout');
const properties = find('properties');
const workspace = find('workspace');
const heading = document.getElementById('inspector-selection');
const narrow = matchMedia('(max-width: 900px)');
let view, revision, selection, treeFocus, pageKey, layoutKey;
let entries = new Map();
let sources = new Map();
let sourceUses = new Map();
const expanded = new Set();
const layoutExpanded = new Set();
const layoutCards = new Map();
let requestSequence = 0;
const editor = createInspectorEditor({
    endpoint: root.dataset.configEditor,
    find,
    render: () => renderProperties(entries.get(selection)),
    reload: loadSnapshot,
    focusSelection: () => heading.focus(),
});

function element(tag, text, className) {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = text;
    if (className) node.className = className;
    return node;
}

function option(label, value) {
    const node = element('option', label);
    node.value = value;
    return node;
}

const globalTools = [
    { label: 'Include relationships', kind: 'sources' },
    { label: 'Configuration diagnostics', kind: 'diagnostics' },
    { label: 'Widget types and properties', kind: 'schema' },
];
const kindLabels = {
    dashboard: 'Dashboard', page: 'Page', column: 'Column', widget: 'Widget', micro: 'Micro-widget',
    region: 'Widget region', section: 'Configuration section', sources: 'Sources',
    diagnostics: 'Diagnostics', schema: 'Schema reference',
};

function columnWidth(label) {
    return /^Column \d+ · (small|medium|full)$/.exec(label)?.[1];
}

function exposedNumber(node, name) {
    const field = node.fields?.find(field => field.name === name && field.state === 'configured');
    return /^\d+$/.test(field?.value ?? '') ? Number(field.value) : undefined;
}

function indexEntry(node, key, parent = null) {
    const entry = { node, key, parent, children: [] };
    entries.set(key, entry);
    // The projection wraps nested widgets in a synthetic region. Keep their
    // original order without adding a redundant branch to the navigation.
    const children = node.children ?? [];
    const visible = children.length === 1 && children[0].kind === 'section' && children[0].label === 'Child widgets'
        ? children[0].children ?? [] : children;
    visible.forEach((child, index) => entry.children.push(indexEntry(child, key + '.' + index, entry)));
    return entry;
}

function rebuildPage() {
    entries = new Map();
    const selectedPage = page.value === '' ? undefined : view.pages[Number(page.value)];
    const selectedDashboard = view.dashboards[Number(dashboard.value)];
    if (selectedDashboard) indexEntry({ label: selectedDashboard.label, kind: 'dashboard' }, 'dashboard');
    pageKey = selectedPage ? 'page.' + page.value : undefined;
    if (selectedPage) {
        const entry = indexEntry(selectedPage, pageKey);
        // Initialize only branches the first time this page is visited.
        if (!expanded.has(pageKey + '.visited')) {
            expanded.add(pageKey + '.visited');
            expanded.add(pageKey);
            const column = entry.children.find(child => isColumn(child.node));
            if (column) expanded.add(column.key);
        }
    }
    [...view.global, ...globalTools].forEach((node, i) => indexEntry(node, 'global.' + i));
    selection = entries.has(selection) ? selection : pageKey ?? (selectedDashboard ? 'dashboard' : 'global.0');
    treeFocus = selection;
    layoutKey = undefined;
    layoutCards.clear();
    layout.replaceChildren();
    renderTree();
    renderSelection();
}

function showDashboard(preferredPage) {
    const members = view.dashboards[Number(dashboard.value)]?.pages ?? [];
    page.replaceChildren(...members.map(id => option(view.pages[id].label, id)));
    if (members.length) {
        if (members.includes(Number(preferredPage)) && preferredPage !== '') page.value = preferredPage;
    } else {
        page.append(option('No pages', ''));
    }
    page.disabled = !members.length;
    rebuildPage();
}

function treeIcon(entry) {
    const { node, children } = entry;
    if (node.kind === 'micro') return '·';
    if (node.type === 'group') return '▤';
    if (node.type === 'stack') return '▱';
    if (node.type === 'split-column') return '◫';
    if (node.kind === 'widget') return children.length ? '▤' : '▫';
    return node.kind === 'page' ? '▣' : '◇';
}

function appendTreeBranch(container, entry, level) {
    const row = element('div', undefined, 'inspector-tree-row');
    row.dataset.treeKey = entry.key;
    row.setAttribute('role', 'treeitem');
    row.setAttribute('aria-level', level);
    row.setAttribute('aria-label', entry.node.label + (entry.node.type ? ', ' + entry.node.type : ''));
    row.setAttribute('aria-selected', String(entry.key === selection));
    row.tabIndex = entry.key === treeFocus ? 0 : -1;
    row.style.setProperty('--tree-level', level - 1);
    const open = expanded.has(entry.key);
    if (entry.children.length) row.setAttribute('aria-expanded', String(open));
    const toggle = element('span', entry.children.length ? (open ? '▾' : '▸') : '', 'inspector-tree-toggle');
    if (entry.children.length) toggle.dataset.treeToggle = '';
    toggle.setAttribute('aria-hidden', 'true');
    const icon = element('span', treeIcon(entry), 'inspector-icon');
    icon.setAttribute('aria-hidden', 'true');
    const line = element('div', undefined, 'inspector-tree-line');
    line.append(toggle, icon, element('span', entry.node.label, 'inspector-tree-label'));
    if (entry.node.type && entry.node.type !== entry.node.label) {
        line.append(element('small', entry.node.type, 'inspector-tree-type'));
    }
    row.append(line);
    container.append(row);
    if (open && entry.children.length) {
        const group = element('div');
        group.setAttribute('role', 'group');
        for (const child of entry.children) appendTreeBranch(group, child, level + 1);
        row.append(group);
    }
}

function renderTree(focus = false) {
    const tree = element('div');
    tree.setAttribute('role', 'tree');
    tree.setAttribute('aria-label', 'Configuration structure');
    for (const key of ['dashboard', pageKey]) {
        if (entries.has(key)) appendTreeBranch(tree, entries.get(key), 1);
    }
    const global = element('div', undefined, 'inspector-global-tree');
    global.setAttribute('role', 'group');
    global.setAttribute('aria-label', 'Global configuration');
    const title = element('div', 'Global configuration', 'inspector-tree-heading');
    title.setAttribute('aria-hidden', 'true');
    global.append(title);
    for (const entry of entries.values()) {
        if (!entry.parent && entry.key.startsWith('global.')) appendTreeBranch(global, entry, 1);
    }
    tree.append(global);
    outline.replaceChildren(tree);
    if (!outline.querySelector('[tabindex="0"]')) {
        const row = outline.querySelector('[data-tree-key]');
        if (row) {
            treeFocus = row.dataset.treeKey;
            row.tabIndex = 0;
        }
    }
    if (focus) outline.querySelector('[tabindex="0"]')?.focus();
}

function focusRow(row) {
    outline.querySelector('[tabindex="0"]')?.setAttribute('tabindex', '-1');
    treeFocus = row.dataset.treeKey;
    row.tabIndex = 0;
    row.focus();
}

function toggleTree(entry) {
    if (expanded.has(entry.key)) {
        expanded.delete(entry.key);
        if (selection?.startsWith(entry.key + '.')) {
            selection = entry.key;
            renderSelection();
        }
    } else {
        expanded.add(entry.key);
    }
    treeFocus = entry.key;
    renderTree(true);
}

function selectEntry(key, origin) {
    if (!entries.has(key)) return;
    selection = key;
    treeFocus = key;
    if (origin === 'layout') {
        for (let parent = entries.get(key).parent; parent; parent = parent.parent) expanded.add(parent.key);
        renderTree();
        outline.querySelector('[tabindex="0"]')?.scrollIntoView({ block: 'nearest' });
    } else {
        outline.querySelector('[aria-selected="true"]')?.setAttribute('aria-selected', 'false');
        outline.querySelector('[tabindex="0"]')?.setAttribute('aria-selected', 'true');
    }
    renderSelection();
}

outline.addEventListener('click', event => {
    const row = event.target.closest('.inspector-tree-line')?.parentElement;
    if (!row) return;
    focusRow(row);
    if (event.target.closest('[data-tree-toggle]')) toggleTree(entries.get(row.dataset.treeKey));
    else selectEntry(row.dataset.treeKey, 'tree');
});

outline.addEventListener('keydown', event => {
    const row = event.target.closest('[data-tree-key]');
    if (!row) return;
    const entry = entries.get(row.dataset.treeKey);
    const rows = [...outline.querySelectorAll('[data-tree-key]')];
    const i = rows.indexOf(row);
    let target;
    switch (event.key) {
        case 'ArrowDown': target = rows[i + 1]; break;
        case 'ArrowUp': target = rows[i - 1]; break;
        case 'Home': target = rows[0]; break;
        case 'End': target = rows.at(-1); break;
        case 'ArrowRight':
            if (entry.children.length && !expanded.has(entry.key)) toggleTree(entry);
            else if (entry.children.length) target = rows[i + 1];
            break;
        case 'ArrowLeft':
            if (expanded.has(entry.key) && entry.children.length) toggleTree(entry);
            else if (entry.parent) target = rows.find(candidate => candidate.dataset.treeKey === entry.parent.key);
            break;
        case 'Enter':
        case ' ': selectEntry(entry.key, 'tree'); break;
        default: return;
    }
    event.preventDefault();
    if (target) focusRow(target);
});

function locationLabel(source) {
    if (!source) return 'Source unavailable';
    const occurrence = sources.get(source.occurrence);
    const definition = occurrence?.definition;
    const reuse = sourceUses.get(definition) ?? 0;
    return 'Source ' + source.occurrence + ', line ' + source.line +
        (definition ? ' · Definition ' + definition : '') + (reuse > 1 ? ' · ' + reuse + ' occurrences' : '');
}

function property(list, label, value, note, control) {
    const row = element('div', undefined, 'inspector-property');
    const details = element('dd', control ? undefined : value);
    if (control) details.append(control);
    if (note) details.append(element('small', note));
    row.append(element('dt', label), details);
    list.append(row);
}

function fieldState(field) {
    if (field.state === 'redacted') return 'Redacted';
    if (field.state === 'source ambiguous') return 'Source ambiguous';
    if (field.origin === 'Built-in widget default') return 'Built-in default';
    if (field.state === 'inherited') return 'Inherited default';
    return 'Configured';
}

function fieldLabel(name) {
    return name.charAt(0).toUpperCase() + name.slice(1).replaceAll('-', ' ');
}

function renderProperties(entry) {
    heading.textContent = entry?.node.label ?? 'Selection';
    properties.replaceChildren();
    if (!entry) return;
    const { node, children } = entry;
    const kind = isColumn(node) ? 'Column' : kindLabels[node.kind];
    const type = node.type ? kind + ' · ' + node.type : kind;
    properties.append(element('p', type, 'inspector-muted'));
    const summary = element('dl');
    if (node.kind === 'dashboard') {
        const count = view.dashboards[Number(dashboard.value)]?.pages.length ?? 0;
        property(summary, 'Pages', String(count));
    } else if (node.kind === 'page') {
        const count = view.dashboards.filter(item => item.pages.includes(Number(page.value))).length;
        property(summary, 'Dashboard membership', count > 1 ? 'Shared page · ' + count + ' dashboards' : 'One dashboard');
    }
    const width = isColumn(node) ? columnWidth(node.label) : undefined;
    if (width) property(summary, 'Column size', width);
    if (children.length) property(summary, node.kind === 'page' ? 'Regions' : 'Direct children', String(children.length));
    if (node.source || node.reason) property(summary, 'Source', locationLabel(node.source), node.reason);
    if (node.kind === 'sources') property(summary, 'Occurrences', String(view.sources.length));
    if (node.kind === 'diagnostics') property(summary, 'Messages', String(view.diagnostics?.length ?? 0));
    if (node.kind === 'schema') property(summary, 'Widget types', String(view.schema.length));
    if (summary.childElementCount) properties.append(summary);
    const projectedFields = node.fields ?? [];
    const additionalFields = editor.alternateFields(entry.key)
        .filter(editable => !projectedFields.some(field => field.name === editable.property));
    if (projectedFields.length || additionalFields.length) {
        const fields = element('dl', undefined, 'inspector-fields');
        for (const field of projectedFields) {
            const state = fieldState(field);
            const value = field.value === '' ? 'Empty string' : field.value ?? state;
            const notes = [field.value === undefined ? '' : state, field.effective === undefined ? '' : 'Effective: ' + field.effective];
            if (field.origin && field.origin !== 'Built-in widget default') notes.push(field.origin);
            if (field.source) notes.push(locationLabel(field.source));
            const label = fieldLabel(field.name);
            // A writer capability proves the exact token for this revision
            // independently of the read-only inspector's display boundaries.
            const control = editor.control(entry.key, label, field.name, element);
            if (control) notes[0] = 'Editable';
            property(fields, label, value, notes.filter(Boolean).join(' · '), control);
        }
        for (const field of additionalFields) {
            const label = fieldLabel(field.property);
            property(fields, label, String(field.value), 'Editable',
                editor.control(entry.key, label, field.property, element));
        }
        properties.append(fields);
    } else if (node.kind === 'widget' || node.kind === 'micro') {
        properties.append(element('p', 'No inspectable properties.', 'inspector-muted'));
    }
    editor.update?.();
}

function layoutButton(entry) {
    const { node, key } = entry;
    const button = element('button', undefined, 'inspector-card');
    button.type = 'button';
    button.dataset.layoutKey = key;
    button.setAttribute('aria-label', node.label + (node.type && node.type !== node.label ? ', ' + node.type : ''));
    button.setAttribute('aria-pressed', String(selection === key));
    const icon = element('span', treeIcon(entry), 'inspector-icon');
    icon.setAttribute('aria-hidden', 'true');
    const label = element('span', node.label);
    button.append(icon, label);
    if (node.type && node.type !== node.label) label.append(element('small', node.type));
    layoutCards.set(key, button);
    return button;
}

function layoutWidgets(entriesToRender, parent, containingType) {
    const items = element('div', undefined, 'inspector-cards');
    if (containingType === 'group') items.dataset.composition = 'group';
    if (containingType === 'status-bar') items.dataset.composition = 'strip';
    if (containingType === 'split-column') {
        const columns = exposedNumber(parent.node, 'max-columns');
        if (Number.isSafeInteger(columns)) {
            const count = Math.min(entriesToRender.length, Math.max(2, columns));
            items.dataset.columns = String(count);
            items.style.setProperty('--split-tracks', count);
        } else {
            items.append(element('p', 'Split placement unavailable', 'inspector-muted'));
        }
    }
    for (const entry of entriesToRender) {
        const block = element('div', undefined, 'inspector-card-block');
        block.append(layoutButton(entry));
        if (entry.children.length) {
            const details = element('details', undefined, 'inspector-container');
            details.dataset.layoutGroup = entry.key;
            const label = entry.node.type === 'group' ? 'Group members' : 'Nested widgets';
            details.append(element('summary', label + ' (' + entry.children.length + ')'));
            // Build the nested composition only while it is expanded.
            if (layoutExpanded.has(entry.key)) {
                details.open = true;
                details.append(layoutWidgets(entry.children, entry, entry.node.type));
            }
            block.append(details);
        }
        items.append(block);
    }
    return items;
}

function isColumn(node) {
    return node.kind === 'section' && /^Column \d+(?: · (?:small|medium|full))?$/.test(node.label);
}

function layoutRegion(entry) {
    const region = element('section', undefined, 'inspector-region');
    if (isColumn(entry.node)) region.dataset.width = columnWidth(entry.node.label) ?? 'unknown';
    region.append(layoutButton(entry));
    if (region.dataset.width === 'unknown') region.append(element('small', 'Column width unavailable', 'inspector-muted'));
    if (entry.children.length) region.append(layoutWidgets(entry.children, entry));
    else region.append(element('small', 'Empty region', 'inspector-muted'));
    return region;
}

function pageLayout() {
    const entry = entries.get(pageKey);
    if (!entry) return element('p', 'This dashboard has no pages.', 'inspector-muted');
    const body = element('div', undefined, 'inspector-page-map');
    const columns = element('div', undefined, 'inspector-columns');
    const head = entry.children.find(child => child.node.label === 'Head widgets');
    const bottom = entry.children.find(child => child.node.label === 'Bottom widgets');
    if (head) body.append(layoutRegion(head));
    for (const child of entry.children) {
        if (isColumn(child.node)) columns.append(layoutRegion(child));
    }
    body.append(columns);
    if (bottom) body.append(layoutRegion(bottom));
    return body;
}

function footerLayout(entry) {
    const body = element('div', undefined, 'inspector-footer-map');
    // Position is allowlisted. Unverified placement gets its own lane.
    const positioned = new Map();
    for (const child of entry.children) {
        const position = exposedNumber(child.node, 'position');
        const key = position >= 1 && position <= 5 ? position : 0;
        if (!positioned.has(key)) positioned.set(key, []);
        positioned.get(key).push(child);
    }
    for (const position of [...positioned.keys()].sort((a, b) => (a || 6) - (b || 6))) {
        const slot = element('section', undefined, 'inspector-region');
        slot.append(element('h4', position ? 'Position ' + position : 'Placement unavailable'));
        slot.append(layoutWidgets(positioned.get(position), entry));
        body.append(slot);
    }
    if (!positioned.size) body.append(element('p', 'Empty region', 'inspector-muted'));
    return body;
}

function sourceList() {
    const list = element('ul', undefined, 'inspector-reference-list');
    for (const item of view.sources) {
        const label = 'Source ' + item.id;
        const relation = item.parent ? 'Included by source ' + item.parent + ', line ' + item.directiveLine : 'Root occurrence';
        const state = item.opaque ? 'Protected' : 'Definition ' + item.definition;
        const row = element('li');
        row.append(element('strong', label), element('small', relation + ' · ' + state));
        list.append(row);
    }
    return list;
}

function schemaReference() {
    const box = element('div');
    const label = element('label', 'Widget type ', 'inspector-schema-control');
    const select = element('select');
    select.replaceChildren(...view.schema.map((schema, i) => option(schema.type + ' · ' + schema.kind, i)));
    const list = element('ul', undefined, 'inspector-reference-list');
    function showType() {
        const schema = view.schema[Number(select.value)];
        list.replaceChildren(...(schema?.properties ?? []).map(field => {
            const row = element('li');
            const description = field.kind + (field.exposure === 'opaque' ? ' · Value unavailable' : ' · Inspectable when available');
            row.append(element('strong', field.name), element('small', description + (field.replacement ? ' · Use ' + field.replacement : '')));
            return row;
        }));
    }
    select.addEventListener('change', showType);
    showType();
    label.append(select);
    box.append(label, list);
    return box;
}

function globalLayout(entry) {
    const { node, children } = entry;
    switch (node.kind) {
        case 'sources': return sourceList();
        case 'diagnostics': {
            const list = element('ul', undefined, 'inspector-reference-list');
            for (const text of view.diagnostics ?? []) list.append(element('li', text));
            return list.childElementCount ? list : element('p', 'No configuration diagnostics.', 'inspector-muted');
        }
        case 'schema': return schemaReference();
        default:
            if (node.label === 'Footer left' || node.label === 'Footer right') return footerLayout(entry);
            if (children.length) return layoutWidgets(children, entry);
            return element('p', [locationLabel(node.source), node.reason].filter(Boolean).join(' · '), 'inspector-muted');
    }
}

function ensureLayout(entry) {
    if (!view || (narrow.matches && workspace.dataset.panel !== 'layout')) return;
    const globalEntry = entry?.key.startsWith('global.') ? entry : null;
    let globalRoot = globalEntry;
    while (globalRoot?.parent) globalRoot = globalRoot.parent;
    const key = globalRoot?.key ?? pageKey ?? 'empty';
    if (layoutKey !== key) {
        layoutKey = key;
        layoutCards.clear();
        document.getElementById('inspector-layout-title').textContent = globalRoot?.node.label ?? 'Page layout';
        layout.replaceChildren(globalRoot ? globalLayout(globalRoot) : pageLayout());
    }
    // When the tree selects a nested widget, open just its layout ancestors.
    const parents = [];
    for (let parent = entry?.parent; parent; parent = parent.parent) parents.unshift(parent);
    for (const parent of parents) {
        const details = layoutCards.get(parent.key)?.nextElementSibling;
        if (details?.matches('details[data-layout-group]')) {
            details.open = true;
            populateContainer(details);
        }
    }
    updateCards();
}

function updateCards() {
    for (const [key, card] of layoutCards) {
        card.setAttribute('aria-pressed', String(key === selection));
    }
}

function populateContainer(details) {
    const entry = entries.get(details.dataset.layoutGroup);
    if (!entry || !details.open) return;
    layoutExpanded.add(entry.key);
    if (details.childElementCount === 1) details.append(layoutWidgets(entry.children, entry, entry.node.type));
}

layout.addEventListener('toggle', event => {
    const details = event.target;
    if (!details.matches('details[data-layout-group]')) return;
    if (details.open) {
        populateContainer(details);
        updateCards();
    } else {
        layoutExpanded.delete(details.dataset.layoutGroup);
        for (const card of details.querySelectorAll('[data-layout-key]')) layoutCards.delete(card.dataset.layoutKey);
        details.querySelector('.inspector-cards')?.remove();
    }
}, true);

layout.addEventListener('click', event => {
    const card = event.target.closest('[data-layout-key]');
    if (card) selectEntry(card.dataset.layoutKey, 'layout');
});

function renderSelection() {
    const entry = entries.get(selection);
    renderProperties(entry);
    ensureLayout(entry);
}

workspace.parentElement.querySelector('.inspector-panel-switch').addEventListener('click', event => {
    const button = event.target.closest('[data-panel-target]');
    if (!button) return;
    workspace.dataset.panel = button.dataset.panelTarget;
    for (const control of button.parentElement.children) control.setAttribute('aria-pressed', String(control === button));
    ensureLayout(entries.get(selection));
});

find('sizing').addEventListener('change', event => {
    workspace.dataset.sizing = event.target.value;
});
narrow.addEventListener('change', () => ensureLayout(entries.get(selection)));
dashboard.addEventListener('change', () => showDashboard(page.value));
page.addEventListener('change', rebuildPage);

function showSnapshot(result, preserveRevision) {
    const sameRevision = Boolean(revision) && (revision === result.revision || preserveRevision === result.revision);
    const previousDashboard = sameRevision ? dashboard.value : '0';
    const previousPage = sameRevision ? page.value : '';
    if (!sameRevision) {
        selection = undefined;
        expanded.clear();
        layoutExpanded.clear();
    }
    revision = result.revision;
    view = result.snapshot;
    sources = new Map(view.sources.map(item => [item.id, item]));
    sourceUses = new Map();
    for (const item of view.sources) {
        if (item.definition) sourceUses.set(item.definition, (sourceUses.get(item.definition) ?? 0) + 1);
    }
    dashboard.replaceChildren(...view.dashboards.map((entry, i) => option(entry.label, i)));
    dashboard.value = previousDashboard;
    showDashboard(previousPage);
    content.hidden = false;
}

function clearSnapshot() {
    const focusedInContent = content.contains(document.activeElement);
    content.hidden = true;
    view = revision = selection = treeFocus = pageKey = layoutKey = undefined;
    entries.clear();
    sources.clear();
    sourceUses.clear();
    expanded.clear();
    layoutExpanded.clear();
    layoutCards.clear();
    for (const element of [dashboard, page, outline, layout, properties]) element.replaceChildren();
    heading.textContent = 'Selection';
    if (focusedInContent) status.focus();
}

const snapshotFailures = new Map([
    ['source-unavailable', 'Verified source capture was unavailable. Try saving the test configuration to trigger a new reload.'],
    ['source-occurrences', 'The number of source occurrences exceeded the snapshot limit.'],
    ['source-bytes', 'The cumulative source bytes exceeded the snapshot limit.'],
    ['expanded-lines', 'The configuration exceeded the line limit after includes were expanded.'],
    ['expanded-bytes', 'The configuration exceeded the byte limit after includes were expanded.'],
    ['source-map', 'The inspector could not match the expanded lines to their source occurrences.'],
    ['yaml-syntax', 'The inspector could not parse the YAML before variable substitution.'],
    ['syntax-position', 'The YAML parser did not provide consistent positions for source verification.'],
    ['syntax-nodes', 'The number of YAML syntax nodes exceeded the snapshot limit.'],
    ['syntax-depth', 'YAML nesting exceeded the snapshot limit.'],
    ['projection-pages', 'The number of pages exceeded the snapshot limit.'],
    ['projection-dashboards', 'The number of dashboards exceeded the snapshot limit.'],
    ['projection-memberships', 'The number of dashboard page memberships exceeded the snapshot limit.'],
    ['projection-entries', 'The number of widget and widget-default entries exceeded the snapshot limit.'],
    ['projection-depth', 'Widget nesting exceeded the snapshot limit.'],
    ['json-bytes', 'The serialized snapshot exceeded the response byte limit.'],
    ['serialization', 'The inspector could not serialize the snapshot.'],
]);

function snapshotFailureMessage(diagnostic) {
    const message = snapshotFailures.get(diagnostic?.code);
    if (!message) return 'The accepted configuration snapshot is unavailable.';
    if (Number.isSafeInteger(diagnostic.observed) && Number.isSafeInteger(diagnostic.limit)) {
        return message + ' Observed ' + diagnostic.observed + ', limit ' + diagnostic.limit + '.';
    }
    return message;
}

async function loadSnapshot({ preserveRevision, message } = {}) {
    const sequence = ++requestSequence;
    editor.reset();
    refresh.disabled = true;
    status.textContent = 'Loading configuration snapshot…';
    try {
        const response = await fetch(root.dataset.configInspector, { cache: 'no-store', credentials: 'same-origin' });
        if (sequence !== requestSequence) return;
        if (!response.ok) {
            const accessLost = [401, 403, 404].includes(response.status);
            if (accessLost) editor.reset(true);
            clearSnapshot();
            status.textContent = accessLost ? 'Configuration inspector access is unavailable.' : 'Unable to load the configuration snapshot.';
            return;
        }
        const result = await response.json();
        if (sequence !== requestSequence) return;
        if (!result.snapshot) {
            clearSnapshot();
            status.textContent = snapshotFailureMessage(result.snapshotDiagnostic);
            return;
        }
        showSnapshot(result, preserveRevision);
        status.textContent = message || (result.rejected
            ? 'The latest reload was rejected. Showing the last accepted configuration.'
            : root.dataset.configEditor ? 'Showing the accepted configuration.' : 'Read-only snapshot of the accepted configuration.');
        await editor.snapshot(result);
    } catch {
        if (sequence !== requestSequence) return;
        clearSnapshot();
        status.textContent = 'Unable to load the configuration snapshot.';
    } finally {
        if (sequence === requestSequence) refresh.disabled = editor.blocksRefresh();
    }
}

refresh.addEventListener('click', loadSnapshot);
window.addEventListener('pageshow', event => {
    if (event.persisted) loadSnapshot();
});
loadSnapshot();
