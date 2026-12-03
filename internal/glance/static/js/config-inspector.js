import { collectionActionLabel, collectionItemName, createInspectorEditor, globalSettingSection, isStructuralField, settingsCollections, settingsGroups, structuralPresentation, localIconPreview, projectFooterPositions, widgetDisplayLabel } from './config-inspector-editor.js';

const root = document.querySelector('[data-config-inspector]');
const find = name => root.querySelector('[data-inspector-' + name + ']');
const status = find('status');
const content = find('content');
const refresh = find('refresh');
const dashboard = find('dashboard');
const page = find('page');
const editing = Boolean(root.dataset.configEditor);
const globalChoice = 'global';
const pageByDashboard = new Map();
const openSettings = new Set();
const collectionDisclosure = new Map();
const collectionFilters = new Map();
const outline = find('outline');
const layout = find('layout');
const layoutHeading = document.getElementById('inspector-layout-title');
const properties = find('properties');
const workspace = find('workspace');
const panelSwitch = workspace.parentElement.querySelector('.inspector-panel-switch');
const heading = document.getElementById('inspector-selection');
const narrow = matchMedia('(max-width: 739px)');
const wideEditor = matchMedia('(min-width: 1100px)');
const layoutSwitch = panelSwitch.querySelector('[data-panel-target="layout"]');
const initialLocation = new URLSearchParams(location.search);
let view, revision, selection, treeFocus, pageKey, layoutKey, lastCollectionKey;
let layoutFocus;
let layoutRevealSelection;
let settingsReturn;
let settingsFilterKey;
let layoutExpansionRun = 0;
let contextTrigger;
let layoutDraft, layoutDraftVisible = true;
let layoutDraftChildren = new Map();
let draftFooterPositions = new Map();
let entries = new Map();
let sources = new Map();
let sourceUses = new Map();
const expanded = new Set();
const layoutExpansionByScope = new Map();
let layoutExpanded = new Set();
const layoutCards = new Map();
const draftOrigins = new WeakMap();
let stagedKeys = new Set();
let requestSequence = 0;
const editor = createInspectorEditor({
    endpoint: root.dataset.configEditor,
    find,
    contextScope: () => dashboard.value === globalChoice ? 'global' :
        page.value === '' ? 'dashboard:' + dashboard.value : 'page:' + dashboard.value + ':' + page.value,
    render: () => {
        // A pending transaction disables controls, not navigation. Keep the
        // accepted collection projection until the transaction is reconciled;
        // otherwise the pre-request render destroys the selection identity
        // before loadSnapshot can preserve it.
        if (!editor.transactionPending?.()) syncCollectionEntries();
        layoutKey = undefined;
        renderTree();
        renderSelection();
    },
    draftChanged: change => {
        const refreshPosition = isFooterMove(change) || isFooterMove(layoutDraft);
        const changingDashboardSizes = [change, layoutDraft].some(item => item?.field.property === 'change-column-sizes');
        const focusSize = changingDashboardSizes && document.activeElement?.dataset.dashboardColumnSizes !== undefined;
        if (change && !draftOrigins.has(change)) draftOrigins.set(change, entries.get(change.key));
        layoutDraft = change && { ...change, origin: draftOrigins.get(change) };
        layoutDraftVisible = Boolean(change);
        projectDraftFooter();
        // Show the whole page while staging so movement and removal cannot hide a destination.
        if (change) layoutFocus = undefined;
        layoutKey = undefined;
        ensureLayout(entries.get(selection));
        if (refreshPosition) {
            renderProperties(entries.get(selection));
            filterProperties();
        }
        if (changingDashboardSizes) {
            renderManagement();
            editor.update();
            if (focusSize) find('layout-tools').querySelector('[data-dashboard-column-sizes]')?.focus({ preventScroll: true });
        }
    },
    describeSelection: describeReviewSelection,
    markDraftChanges(keys) {
        if (keys.size && ['Changes applied.', 'No configuration changes were needed.'].includes(status.textContent)) {
            status.textContent = '';
        }
        for (const key of new Set([...stagedKeys, ...keys])) {
            const active = keys.has(key);
            const row = outline.querySelector('[data-tree-key="' + key + '"]');
            const card = layoutCards.get(key);
            for (const item of [row, card]) {
                if (!item) continue;
                item.toggleAttribute('data-draft-change', active);
                if (active) item.setAttribute('aria-description', 'A change is staged for this item.');
                else item.removeAttribute('aria-description');
            }
        }
        stagedKeys = keys;
    },
    reload: loadSnapshot,
    focusSelection: () => {
        const item = [...properties.querySelectorAll('details[open][data-collection-key]')]
            .find(card => card.dataset.collectionKey === lastCollectionKey);
        (item?.firstElementChild ?? heading).focus();
    },
    create: element,
    describeSource: id => {
        const source = sources.get(id);
        return !source || source.opaque ? 'Configuration file' : source.name ||
            (source.parent ? 'Included file' : 'Root configuration');
    },
    sharedDashboardLabels: field => field.scope ? [] :
        view.dashboards.filter(item => item.pages.includes(field.page)).map(item => item.label),
    selectionLabel: field => field.dashboard === undefined ? selectionDescription() :
        view.dashboards[field.dashboard].label + ' · ' + selectionDescription(),
});

function selectPanel(panel) {
    if (panel === 'layout' && layoutSwitch.hidden) panel = 'structure';
    if (panel === 'layout' || panel === 'structure') workspace.dataset.navigator = panel;
    workspace.dataset.panel = panel;
    const current = !narrow.matches ? workspace.dataset.navigator ?? 'structure' : panel;
    for (const button of panelSwitch.querySelectorAll('[data-panel-target]')) {
        button.setAttribute('aria-pressed', String(button.dataset.panelTarget === current));
    }
    ensureLayout(entries.get(selection));
    if (panel === 'structure') revealStructureSelection();
    renderManagement();
    if (panel === 'layout') revealInPane(layout, layoutCards.get(selection));
    renderNavigationActions();
    editor.update?.();
}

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
function columnWidth(label) {
    return /^Column \d+ · (small|medium|full)$/.exec(label)?.[1];
}

function exposedNumber(node, name) {
    const field = node.fields?.find(field => field.name === name && field.state === 'configured');
    return /^\d+$/.test(field?.value ?? '') ? Number(field.value) : undefined;
}

function projectedChildren(node) {
    // The projection wraps nested widgets in a synthetic region. Keep their
    // original order without adding a redundant branch to the navigation.
    const children = node.children ?? [];
    return children.length === 1 && children[0].kind === 'section' && children[0].label === 'Child widgets'
        ? children[0].children ?? [] : children;
}

function indexEntry(node, key, parent = null) {
    const entry = { node, key, parent, children: [] };
    entries.set(key, entry);
    projectedChildren(node).forEach((child, index) => entry.children.push(indexEntry(child, key + '.' + index, entry)));
    return entry;
}

// Reuse the same field partition for Settings, collection navigation and
// Layout commands. Named defaults and presets are owned by their child row.
function ownEditorFields(entry, key) {
    const fields = editor.alternateFields(key);
    if (entry.settingPrefix) return fields.filter(field => field.property.startsWith(entry.settingPrefix));
    if (['widget-defaults', 'theme-presets'].includes(entry.node.scope)) {
        return fields.filter(field => !globalSettingSection(field.property));
    }
    return fields;
}

// Collection identities are derived from the same canonical indexed property
// paths used by the mutation capability. They are navigation entries, never
// alternate YAML owners. Refresh when scoped capabilities change.
function syncCollectionEntries() {
    for (const [key, entry] of [...entries]) {
        if (entry.syntheticCollection) entries.delete(key);
        else entry.children = entry.children.filter(child => !child.syntheticCollection);
    }
    for (const owner of [...entries.values()]) {
        if (owner.syntheticCollection) continue;
        const controlKey = owner.controlKey ?? (owner.settingPrefix ? owner.parent?.key : owner.key);
        const writable = editing ? ownEditorFields(owner, controlKey) : [];
        const names = new Set(writable.map(field => field.property));
        const readable = (owner.node.fields ?? []).filter(field => /\[\d+\]/.test(field.name) && !names.has(field.name));
        const fields = [...writable, ...readable.map(field => ({ ...field, property: field.name }))];
        if (!fields.length) continue;
        const collections = settingsCollections(fields);
        const addCollections = (parent, groups) => {
            for (const [path, group] of groups) {
                const key = owner.key + ':collection:' + path;
                const section = { key, parent, children: [], syntheticCollection: true,
                    controlKey, collectionActions: group.actions,
                    node: { label: fieldLabel(group.name), kind: 'collection' } };
                entries.set(key, section);
                parent.children.push(section);
                for (const [index, item] of [...group.items].sort(([a], [b]) => a - b)) {
                    const itemKey = owner.key + ':collection:' + item.path;
                    const scalar = owner.node.type === 'astronomy' && path === 'sections' &&
                        item.fields.find(field => field.property === item.path && field.state === 'configured');
                    const label = scalar && ['sun', 'moon', 'planets', 'stars', 'events'].includes(scalar.value)
                        ? fieldLabel(scalar.value) : collectionDisplayName(group.name, index, item);
                    const member = { key: itemKey, parent: section, children: [], syntheticCollection: true,
                        controlKey, collectionItem: item, node: { label, kind: 'collection-item' } };
                    entries.set(itemKey, member);
                    section.children.push(member);
                    addCollections(member, item.collections);
                }
            }
        };
        addCollections(owner, collections.collections);
    }
    if (selection && !entries.has(selection)) selection = entries.get(pageKey)?.key ?? 'dashboard';
}

function rebuildPage(keepSelection) {
    closeItemActions();
    layoutFocus = undefined;
    layoutRevealSelection = undefined;
    entries = new Map();
    const inGlobal = dashboard.value === globalChoice;
    const selectedPage = !inGlobal && page.value !== '' ? view.pages[Number(page.value)] : undefined;
    const selectedDashboard = view.dashboards[Number(dashboard.value)];
    if (selectedDashboard) indexEntry({ label: selectedDashboard.label, kind: 'dashboard' }, 'dashboard');
    pageKey = selectedPage ? 'page.' + page.value : undefined;
    if (pageKey) {
        const entry = indexEntry(selectedPage, pageKey);
        if (!expanded.has(pageKey + '.visited')) {
            expanded.add(pageKey + '.visited');
            expanded.add(pageKey);
            const column = entry.children.find(child => isColumn(child.node));
            if (column) expanded.add(column.key);
        }
    }
    page.closest('[data-inspector-page-control]').hidden = inGlobal;
    if (inGlobal) {
        const globals = [...view.global, ...globalTools];
        globals.forEach((node, index) => {
            if (!editing || node.kind !== 'diagnostics' && node.kind !== 'schema') {
                indexEntry(node.kind === 'sources' ? { ...node, label: 'Files & includes' } : node, 'global.' + index);
            }
        });
        {
            const footer = indexEntry({ label: 'Footer', kind: 'section', scope: 'footer' }, 'global.footer');
            for (const child of entries.values()) {
                if (child.node.scope === 'footer-micro-widgets') {
                    child.parent = footer;
                    footer.controlKey = child.key;
                } else if (['footer-left', 'footer-right'].includes(child.node.scope)) {
                    child.parent = footer;
                    footer.children.push(child);
                }
            }
            expanded.add(footer.key);
        }
    }
    syncGlobalSections();
    syncCollectionEntries();
    if (keepSelection) selection = recoverSelection(keepSelection);
    if (!entries.has(selection)) selection = inGlobal ? entries.keys().next().value : pageKey ?? 'dashboard';
    for (let ancestor = entries.get(selection)?.parent; ancestor; ancestor = ancestor.parent) expanded.add(ancestor.key);
    treeFocus = selection;
    layoutKey = undefined;
    layoutCards.clear();
    layout?.replaceChildren();
    if (!editor.navigate?.()) {
        renderTree();
        renderSelection();
    }
}

function entryIdentity(entry) {
    const path = [];
    for (let item = entry; item; item = item.parent) path.unshift(item);
    return path;
}

function describeReviewSelection(key, field) {
    if (field?.dashboard !== undefined && ['move-page-up', 'move-page-down', 'remove-from-dashboard'].includes(field.property)) {
        const owner = view.dashboards[field.dashboard];
        const index = owner?.pages.indexOf(field.page) ?? -1;
        if (index >= 0) return { trail: [owner.label, view.pages[field.page].label],
            siblings: owner.pages.map(id => view.pages[id].label), index };
    }
    const entry = entries.get(key) ?? entries.get(key.replace(/^dashboard\.\d+\./, ''));
    if (!entry) return;
    const trail = entryIdentity(entry).map(displayLabel);
    const currentDashboard = view.dashboards[Number(dashboard.value)];
    if (pageKey && entry.key.startsWith('page.') && currentDashboard) trail.unshift(currentDashboard.label);
    if (field?.dashboard !== undefined && currentDashboard && /^move-page-(up|down)$/.test(field.property)) {
        return { trail, siblings: currentDashboard.pages.map(index => view.pages[index].label),
            index: currentDashboard.pages.indexOf(field.page) };
    }
    if (field?.property.includes('[')) {
        let current = settingsCollections(editor.alternateFields(key));
        let prefix = '';
        let item;
        for (const segment of field.property.split('.')) {
            const indexed = /^(.+)\[(\d+)\]$/.exec(segment);
            if (indexed) {
                const [, name, index] = indexed;
                const collection = current.collections.get(prefix + name);
                if (!collection) break;
                const sorted = [...collection.items].sort(([left], [right]) => left - right);
                const names = sorted.map(([position, row]) => collectionDisplayName(name, position, row));
                const selected = sorted.findIndex(([position]) => position === Number(index));
                if (selected < 0) break;
                trail.push(fieldLabel(name), names[selected]);
                item = { trail, siblings: names, index: selected };
                current = sorted[selected][1];
            }
            prefix += segment + '.';
        }
        return item;
    }
    const siblings = entry.parent?.children ?? [];
    return { trail, members: entry.children.map(displayLabel), siblings: siblings.map(displayLabel), index: siblings.indexOf(entry) };
}

function sameEntry(a, b) {
    if (a.node.kind !== b.node.kind || a.node.type !== b.node.type) return false;
    if (isColumn(a.node) && isColumn(b.node)) return columnWidth(a.node.label) === columnWidth(b.node.label);
    return a.node.label === b.node.label;
}

function recoverSelection(path, preserveCollectionCoordinates = false) {
    let parent;
    for (const previous of path) {
        const candidates = parent?.children ?? [...entries.values()].filter(entry => !entry.parent);
        const matches = candidates.filter(entry => sameEntry(entry, previous));
        // The accepted scalar-only transaction may have renamed a collection
        // member. Its canonical path is unchanged; do not use it to follow an
        // item after a structural operation, when indexes may have shifted.
        const coordinate = preserveCollectionCoordinates && previous.syntheticCollection &&
            candidates.find(entry => entry.syntheticCollection && entry.node.kind === previous.node.kind &&
                entry.key === previous.key);
        const next = coordinate || (matches.length === 1 ? matches[0] :
            matches.find(entry => entry.key === previous.key));
        if (!next) break;
        parent = next;
    }
    return parent?.key;
}

function showDashboard(preferredPage, keepSelection) {
    const members = view.dashboards[Number(dashboard.value)]?.pages ?? [];
    const pages = members.map(id => option(view.pages[id].label, id));
    page.replaceChildren(...pages);
    if (members.length && preferredPage !== '' && members.includes(Number(preferredPage))) {
        page.value = preferredPage;
    } else if (!members.length) {
        page.append(option('No pages', ''));
    }
    page.disabled = !members.length;
    rebuildPage(keepSelection);
}

function treeIcon(entry) {
    const { node, children } = entry;
    if (isColumn(node)) return '▥';
    if (node.kind === 'collection') return '▤';
    if (node.kind === 'collection-item') return children.length ? '◇' : '·';
    if (node.kind === 'micro') return '·';
    if (node.type === 'group') return '▤';
    if (node.type === 'stack') return '▱';
    if (node.type === 'split-column') return '◫';
    if (node.type === 'clock' || node.type === 'analog-clock') return '◷';
    if (node.type === 'calendar' || node.type === 'calendar-legacy') return '▦';
    if (node.type === 'bookmarks') return '▧';
    if (node.type === 'search') return '⌕';
    if (node.type === 'rss') return '◔';
    if (node.kind === 'widget') return children.length ? '▤' : '▫';
    return node.kind === 'page' ? '▣' : '◇';
}

// Only reuse icons already disclosed by a verified editor capability or the
// read-only snapshot. The preview helper rejects remote and unsupported icons.
function structuralIcon(entry) {
    const fallback = element('span', treeIcon(entry), 'inspector-icon');
    fallback.setAttribute('aria-hidden', 'true');
    const member = entry.collectionItem;
    if (!member && (!['widget', 'micro', 'page'].includes(entry.node.kind) ||
        (entry.node.kind !== 'page' && entry.children.some(child => !child.syntheticCollection)))) return fallback;
    const field = member ? member.fields.find(field => field.property === member.path + '.icon' &&
        field.state !== 'redacted' && field.state !== 'source ambiguous') :
        editing ? editor.alternateFields(entry.key).find(field => field.property === 'icon' && field.kind === 'icon') :
        entry.node.fields?.find(field => field.name === 'icon' && field.state !== 'redacted' && field.state !== 'source ambiguous');
    const preview = localIconPreview(field?.value, root.dataset.configEditor ?? root.dataset.configInspector);
    if (!preview) return fallback;
    if (preview.text) { fallback.textContent = preview.text; return fallback; }
    const image = element('img', undefined, 'inspector-structural-icon');
    image.alt = '';
    image.src = preview.src;
    image.addEventListener('error', () => { fallback.textContent = treeIcon(entry); }, { once: true });
    fallback.replaceChildren(image);
    return fallback;
}

function selectionDescription() {
    const entry = entries.get(selection);
    return entry ? (isColumn(entry.node) ? entry.node.label : displayLabel(entry)) : heading.textContent;
}

function displayLabel(entry) {
    return structuralPresentation(entry.node, entry.children).title;
}

// Preserve the source width in accessible names and include the real widget type.
// These names are for navigation only; the entry key still identifies the object.
function accessibleEntryLabel(entry) {
    const { node } = entry;
    const title = isColumn(node) ? node.label : displayLabel(entry);
    return title + (node.type && node.type !== title ? ', ' + node.type : '');
}

function appendStructuralTitle(container, entry, className, includeCount = true, includeType = false) {
    const { title, width, count, type } = structuralPresentation(entry.node, entry.children);
    const text = element('span', title, className);
    container.append(text);
    if (width) container.append(document.createTextNode(' '), element('small', width, 'inspector-width-label'));
    if (includeCount && count !== undefined) {
        const tail = /\S+$/.exec(title);
        const countLabel = element('small', String(count), 'inspector-member-count');
        countLabel.setAttribute('aria-label', count + ' members');
        if (!includeType && tail) {
            const suffix = element('span', undefined, 'inspector-title-suffix');
            text.textContent = title.slice(0, tail.index);
            suffix.append(element('span', tail[0]), document.createTextNode(' '), countLabel);
            text.append(suffix);
        } else container.append(countLabel);
    }
    if (includeType && type) container.append(document.createTextNode(' '), element('small', type, 'inspector-widget-type'));
}

let treeMatches;
const treeSearch = find('tree-search');

function appendTreeBranch(container, entry, level) {
    if (treeMatches && !treeMatches.has(entry.key)) return;
    const children = treeMatches ? entry.children.filter(child => treeMatches.has(child.key)) : entry.children;
    const row = element('div', undefined, 'inspector-tree-row');
    row.dataset.treeKey = entry.key;
    if (isColumn(entry.node)) row.dataset.treeContainer = 'column';
    else if (entry.node.kind === 'section' && ['Head widgets', 'Bottom widgets'].includes(entry.node.label)) row.dataset.treeContainer = 'region';
    else if (entry.node.kind === 'widget' && entry.children.some(child => !child.syntheticCollection)) row.dataset.treeContainer = 'widget';
    if (entry.syntheticCollection) row.dataset.treeCollection = entry.node.kind;
    if (entry.node.type) row.dataset.widgetType = entry.node.type;
    row.setAttribute('role', 'treeitem');
    row.setAttribute('aria-level', level);
    row.setAttribute('aria-label', accessibleEntryLabel(entry));
    row.setAttribute('aria-selected', String(entry.key === selection));
    if (stagedKeys.has(entry.key)) {
        row.dataset.draftChange = '';
        row.setAttribute('aria-description', 'A change is staged for this item.');
    }
    row.tabIndex = entry.key === treeFocus ? 0 : -1;
    row.style.setProperty('--tree-level', level - 1);
    const open = treeMatches !== undefined || expanded.has(entry.key);
    if (children.length) row.setAttribute('aria-expanded', String(open));
    const toggle = element('span', children.length ? (open ? '▾' : '▸') : '', 'inspector-tree-toggle');
    if (children.length && !treeMatches) toggle.dataset.treeToggle = '';
    toggle.setAttribute('aria-hidden', 'true');
    const icon = structuralIcon(entry);
    const line = element('div', undefined, 'inspector-tree-line');
    const label = element('span', undefined, 'inspector-tree-label');
    label.title = displayLabel(entry);
    icon.classList.add('inspector-tree-symbol');
    label.append(icon);
    const title = element('span', undefined, 'inspector-tree-title');
    appendStructuralTitle(title, entry, 'inspector-tree-text');
    label.append(title);
    line.append(toggle);
    line.append(label);
    row.append(line);
    setTreeTabStop(row, entry.key === treeFocus);
    container.append(row);
    if (open && children.length) {
        const group = element('div');
        group.setAttribute('role', 'group');
        for (const child of children) appendTreeBranch(group, child, level + 1);
        row.append(group);
    }
}

function syncGlobalSections() {
    for (const entry of [...entries.values()]) {
        const scope = entry.node.scope;
        if (!['widget-defaults', 'theme-presets'].includes(scope)) continue;
        const defaults = scope === 'widget-defaults';
        for (const child of entry.children) {
            const type = /^([a-z0-9-]+) defaults$/.exec(child.node.label)?.[1];
            child.settingPrefix ||= child.node.settingPrefix || (child.node.label === 'Global defaults' ?
                'widget-defaults.global.' : type ? 'widget-defaults.types.' + type + '.' : '');
        }

    }
}

function renderSectionIndex(entry, searchLabel) {
    const { children } = entry;
    if (!children.length) {
        const text = entry.node.scope?.startsWith('footer-') ? 'No micro-widgets have been added here.' :
            entry.node.scope === 'theme-presets' ? 'No theme presets are configured.' : 'No entries are configured.';
        properties.append(element('p', text, 'inspector-muted'));
        return;
    }
    const search = element('input', undefined, 'inspector-settings-filter');
    search.type = 'search';
    search.placeholder = searchLabel;
    search.setAttribute('aria-label', searchLabel);
    const list = element('ul', undefined, 'inspector-reference-list');
    const empty = element('p', 'No matching sections.', 'inspector-muted');
    for (const child of children) {
        const row = element('li');
        const button = layoutButton(child);
        delete button.dataset.layoutKey;
        button.addEventListener('click', () => selectEntry(child.key, 'layout'));
        row.append(button);
        list.append(row);
    }
    const filter = () => {
        const query = search.value.trim().toLowerCase();
        for (const row of list.children) row.hidden = !row.textContent.toLowerCase().includes(query);
        empty.hidden = [...list.children].some(row => !row.hidden);
    };
    search.addEventListener('input', filter);
    properties.append(search, list, empty);
    filter();
}

function renderTree(focus = false) {
    if (outline.contains(contextTrigger)) closeItemActions();
    syncGlobalSections();
    const query = treeSearch?.value.trim().toLowerCase();
    treeMatches = query ? new Set() : undefined;
    if (query) {
        for (const entry of entries.values()) {
            if (![entry.node.label, entry.node.type, displayLabel(entry)].some(value => value?.toLowerCase().includes(query))) continue;
            for (let match = entry; match; match = match.parent) treeMatches.add(match.key);
        }
    }
    const tree = element('div');
    tree.setAttribute('role', 'tree');
    tree.setAttribute('aria-label', 'Configuration structure');
    for (const key of ['dashboard', pageKey]) {
        if (entries.has(key)) appendTreeBranch(tree, entries.get(key), 1);
    }
    const global = element('div', undefined, 'inspector-global-tree');
    global.setAttribute('role', 'group');
    global.setAttribute('aria-label', 'Global configuration');
    for (const entry of entries.values()) {
        if (!entry.parent && entry.key.startsWith('global.')) appendTreeBranch(global, entry, 1);
    }
    if (global.children.length > 0) tree.append(global);
    outline.replaceChildren(tree);
    if (treeMatches?.size === 0) outline.append(element('p', 'No items match your search.', 'inspector-muted'));
    if (!outline.querySelector('[tabindex="0"]')) {
        const row = outline.querySelector('[data-tree-key]');
        if (row) {
            treeFocus = row.dataset.treeKey;
            setTreeTabStop(row, true);
        }
    }
    if (focus) outline.querySelector('[tabindex="0"]')?.focus();
}

function setTreeTabStop(row, active) {
    row.tabIndex = active ? 0 : -1;
    for (const action of row.firstElementChild.querySelectorAll('button, summary')) action.tabIndex = row.tabIndex;
}

function focusRow(row) {
    const previous = outline.querySelector('[data-tree-key][tabindex="0"]');
    if (previous) setTreeTabStop(previous, false);
    treeFocus = row.dataset.treeKey;
    setTreeTabStop(row, true);
    row.focus();
}

function toggleTree(entry) {
    if (expanded.has(entry.key)) {
        expanded.delete(entry.key);
    } else {
        expanded.add(entry.key);
    }
    treeFocus = entry.key;
    renderTree(true);
}

function selectEntry(key, origin) {
    if (!entries.has(key)) return;
    const entry = entries.get(key);
    if (layoutFocus && !entryIdentity(entry).some(item => item.key === layoutFocus)) {
        layoutFocus = undefined;
    }
    selection = key;
    treeFocus = key;
    layoutRevealSelection = key;
    if (origin === 'layout') {
        // An active filter can hide the layout selection entirely. Clear it only
        // when it excludes the selected item, rather than leaving no visible selection.
        if (treeMatches && !treeMatches.has(key)) treeSearch.value = '';
        for (let parent = entries.get(key).parent; parent; parent = parent.parent) expanded.add(parent.key);
        renderTree();
    } else {
        outline.querySelector('[aria-selected="true"]')?.setAttribute('aria-selected', 'false');
        const row = outline.querySelector('[data-tree-key="' + key + '"]');
        const previous = outline.querySelector('[data-tree-key][tabindex="0"]');
        if (previous && previous !== row) setTreeTabStop(previous, false);
        if (row) {
            setTreeTabStop(row, true);
            row.setAttribute('aria-selected', 'true');
        }
    }
    renderSelection();
    // The management row can change the canvas viewport when it wraps.
    revealInPane(layout, layoutCards.get(selection));
    if (origin === 'layout') revealStructureSelection();
    if (narrow.matches) {
        if (workspace.dataset.panel !== 'properties') {
            const panel = workspace.dataset.panel === 'layout' ? 'layout' : 'structure';
            const scroller = panel === 'layout' ? layout : outline;
            settingsReturn = { panel, key, scroll: scroller.scrollTop };
        }
        selectPanel('properties');
        heading.focus({ preventScroll: true });
        heading.scrollIntoView({ block: 'nearest' });
    } else {
        properties.parentElement.scrollTop = 0;
    }
}

function revealStructureSelection() {
    revealInPane(outline, outline.querySelector('[aria-selected="true"] > .inspector-tree-line'));
}

function revealInPane(pane, item) {
    if (!item || !item.getClientRects().length || !pane.clientHeight) return;
    const target = item.getBoundingClientRect();
    if (pane.scrollHeight <= pane.clientHeight) {
        if (pane === layout && (narrow.matches || innerHeight < 650)) {
            const toolbar = find('layout-tools').getBoundingClientRect();
            if (target.top < Math.max(0, toolbar.bottom) || target.bottom > innerHeight) {
                item.scrollIntoView({ block: 'center', inline: 'nearest' });
            }
        }
        return;
    }
    const bounds = pane.getBoundingClientRect();
    const top = bounds.top + pane.clientTop;
    const bottom = top + pane.clientHeight;
    if (target.top < top) pane.scrollTop += target.top - top - 5;
    else if (target.bottom > bottom) pane.scrollTop += Math.min(target.top - top, target.bottom - bottom + 5);
}

treeSearch?.addEventListener('input', () => renderTree());

outline.addEventListener('click', event => {
    if (event.target.closest('.inspector-context-trigger')) return;
    const row = event.target.closest('.inspector-tree-line')?.parentElement;
    if (!row) return;
    focusRow(row);
    if (event.target.closest('[data-tree-toggle]')) toggleTree(entries.get(row.dataset.treeKey));
    else selectEntry(row.dataset.treeKey, 'tree');
});

outline.addEventListener('keydown', event => {
    if (!event.target.matches('[data-tree-key]')) return;
    const row = event.target;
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
            if (!treeMatches && entry.children.length && !expanded.has(entry.key)) toggleTree(entry);
            else if (entry.children.length) target = rows[i + 1];
            break;
        case 'ArrowLeft':
            if (!treeMatches && expanded.has(entry.key) && entry.children.length) toggleTree(entry);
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
    if (!occurrence?.name) return occurrence?.opaque ? 'Protected source' : 'Source unavailable';
    const reuse = sourceUses.get(occurrence.definition) ?? 0;
    return occurrence.name + (source.line > 0 ? ' · Line ' + source.line : '') +
        (reuse > 1 ? ' · Shared by ' + reuse + ' references' : '');
}

function property(list, label, value, note, control) {
    const row = element('div', undefined, 'inspector-property');
    const details = element('dd');
    if (control) details.append(control);
    else if (value !== undefined && value !== '') details.append(element('span', value, 'inspector-readonly-value'));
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
    return name.split('.').map(part => {
        const label = part.replaceAll('-', ' ').replace(/\[(\d+)\]/g, ' $1').replace(/\burl\b/g, 'URL');
        return label.charAt(0).toUpperCase() + label.slice(1);
    }).join(' · ');
}

// Membership actions are scoped to the selected dashboard, independently
// of the page whose widget settings are currently loaded.
function dashboardPageLayout(entry) {
    const owner = view.dashboards[Number(dashboard.value)];
    if (!owner) return;
    const section = element('section', undefined, 'inspector-dashboard-pages');
    section.setAttribute('aria-label', 'Pages in this dashboard');
    section.dataset.dashboardPagesManagement = '';
    section.append(element('h4', 'Pages in this dashboard'));
    const members = element('ul', undefined, 'inspector-reference-list');
    for (const id of owner.pages) {
        const name = view.pages[id].label;
        const row = element('li', undefined, 'inspector-dashboard-page');
        const label = element('button', name, 'inspector-dashboard-page-label');
        label.type = 'button';
        label.addEventListener('click', () => {
            if (page.value !== String(id)) {
                page.value = String(id);
                page.dispatchEvent(new Event('change'));
            } else selectEntry('page.' + id, 'tree');
        });
        row.append(label);
        members.append(row);
    }
    section.append(members);
    return section;
}

// Inspect mode only consumes the accepted projection. It never constructs
// writable fields, acquires capabilities, or uses the mutation renderer.
function renderInspection(entry) {
    const { node } = entry;
    const sourceNode = node.scope === 'footer' ? entries.get(entry.controlKey)?.node ?? node : node;
    const inspection = element('div');
    const summary = element('section', undefined, 'inspector-settings-group');
    const details = element('dl');
    if (node.kind === 'page') {
        const count = view.dashboards.filter(item => item.pages.includes(Number(page.value))).length;
        property(details, 'Dashboard membership', count > 1 ? 'Shared page · ' + count + ' dashboards' : 'One dashboard');
    }
    const width = isColumn(node) ? columnWidth(node.label) : undefined;
    if (width) property(details, 'Size', width);
    if (node.kind === 'diagnostics') property(details, 'Messages', String(view.diagnostics?.length ?? 0));
    if (node.kind === 'schema') property(details, 'Widget types', String(view.schema.length));
    if (details.childElementCount) {
        summary.append(details);
        inspection.append(summary);
    }
    // Snapshot property names are relative to the selected node. Adapt only
    // presentation metadata, leaving every value and redaction state intact.
    const settings = (sourceNode.fields ?? []).filter(field => !/\[\d+\]/.test(field.name)).map(field => ({ ...field, property: field.name }));
    renderSettings(inspection, entry, settings, undefined, true);
    if (sourceNode.source || sourceNode.reason) {
        const section = element('section', undefined, 'inspector-settings-group inspector-file-section inspector-source-block');
        section.append(element('h4', 'Source'), element('span', locationLabel(sourceNode.source), 'inspector-source-label'));
        if (sourceNode.reason) section.append(element('small', sourceNode.reason, 'inspector-muted'));
        inspection.append(section);
    }
    if (node.kind === 'diagnostics' || node.kind === 'schema') inspection.append(globalLayout(entry));
    properties.append(inspection);

}

function renderProperties(entry) {
    if (properties.contains(contextTrigger)) closeItemActions();
    heading.replaceChildren();
    if (entry) appendStructuralTitle(heading, entry, 'inspector-selection-title', false);
    else heading.textContent = entry?.node.label ?? 'Selection';
    properties.replaceChildren();
    const context = find('selection-context');
    const parents = [];
    for (let parent = entry?.parent; parent; parent = parent.parent) parents.unshift(parent);
    const trail = parents.map(displayLabel);
    const concise = parents.filter(parent => parent.node.kind !== 'collection' && parent.node.kind !== 'dashboard').map(displayLabel);
    if (!trail.length && dashboard.value === globalChoice) {
        trail.push('Global settings');
        concise.push('Global settings');
    }
    if (entry?.node.type && entry.node.type !== entry.node.label) {
        const type = ['widget', 'micro'].includes(entry.node.kind) ? widgetDisplayLabel(entry.node.type) : fieldLabel(entry.node.type);
        trail.push(type);
        concise.push(type);
    }
    context.title = trail.join(' / ');
    context.textContent = (concise.length > 3 ? [concise[0], '…', ...concise.slice(-2)] : concise).join(' / ');
    context.hidden = !concise.length;
    if (!entry) return;
    const { node } = entry;
    const projectedFields = node.fields ?? [];
    delete properties.dataset.scalarGlobal;
    const fromLayout = (settingsReturn?.panel ?? workspace.dataset.navigator) === 'layout';
    const back = element('button', fromLayout ? '‹ Layout' : '‹ Structure', 'inspector-back-to-tree');
    back.type = 'button';
    back.setAttribute('aria-label', fromLayout ? 'Back to Layout' : 'Back to Structure');
    back.addEventListener('click', () => {
        const target = settingsReturn ?? { panel: fromLayout ? 'layout' : 'structure', key: selection };
        settingsReturn = undefined;
        selectPanel(target.panel);
        const row = target.panel === 'layout' ? layoutCards.get(target.key) :
            outline.querySelector('[data-tree-key="' + target.key + '"]');
        const scroller = target.panel === 'layout' ? layout : outline;
        if (target.scroll !== undefined) scroller.scrollTop = target.scroll;
        (row ?? (target.panel === 'layout' ? layoutHeading : outline.querySelector('[tabindex="0"]')))?.focus({ preventScroll: true });
    });
    properties.append(back);
    if (node.kind === 'sources') {
        properties.append(element('p', 'Use Layout to browse the configuration files.', 'inspector-muted'));
        return;
    }
    if (entry.syntheticCollection && !entry.collectionItem) {
        const actions = editing && entry.collectionActions?.length;
        properties.append(element('p', actions ? 'Manage this list in Layout, or select an entry to view its settings.' :
            'Select an entry to view its settings.', 'inspector-muted'));
        return;
    }
    if (entry.collectionItem) {
        const fields = entry.collectionItem.fields.filter(field => !isStructuralField(field));
        const item = { path: entry.collectionItem.path, label: node.label };
        renderSettings(properties, entry, fields.filter(field => field.handle), item);
        const projected = fields.filter(field => !field.handle);
        if (projected.length) renderSettings(properties, entry, projected, item, true);
        if (!fields.length) {
            const actions = editing && entry.collectionItem.fields.some(isStructuralField);
            properties.append(element('p', actions ? 'This item has structural actions in Layout.' :
                'This item has no exposed settings.', 'inspector-muted'));
        }
        editor.update?.();
        return;
    }
    if (!editing) {
        renderInspection(entry);
        return;
    }

    const sectionIndex = ['widget-defaults', 'theme-presets'].includes(node.scope);
    if (dashboard.value === globalChoice && !['footer', 'footer-left', 'footer-right'].includes(node.scope)) {
        properties.dataset.scalarGlobal = '';
    }
    const pageTheme = node.scope === 'page-theme';
    if (pageTheme) {
        entry.settingPrefix = 'theme.';
        entry.controlKey = entry.key;
    }
    const footerSide = ['footer-left', 'footer-right'].includes(node.scope);
    const controlKey = entry.controlKey ?? (entry.settingPrefix ? entry.parent.key : entry.key);
    const eligible = ownEditorFields(entry, controlKey);
    // Structural controls belong exclusively in Layout.
    if (pageTheme) properties.append(element('p', 'Unset settings inherit the active theme.', 'inspector-muted'));
    if (node.scope === 'server-summary') properties.append(element('p',
        'Server and authentication settings are managed outside the editor.', 'inspector-muted'));

    const templates = eligible.filter(field => field.kind === 'template');
    const settings = eligible.filter(field => !isStructuralField(field) && field.kind !== 'template' && !field.property.endsWith('-include'));
    const display = settingsCollections(settings);
    const visible = display.fields.filter(field => field.state !== 'default' ||
        field.help || editor.isStaged(field.handle));
    const additional = display.fields.filter(field => !visible.includes(field));
    renderSettings(properties, entry, visible);
    for (const template of templates) {
        const section = element('section', undefined, 'inspector-settings-group inspector-file-section');
        const expanded = template.property.startsWith('expanded-template.');
        section.append(element('h4', expanded ? 'Expanded template content' : 'Template content'));
        const fields = element('dl');
        const label = expanded ? 'Write expanded template' : 'Write template';
        property(fields, label, '', [template.help, template.options?.join(', ')].filter(Boolean).join(' · '),
            editor.control(entry.key, label, template.property, element, node.label));
        section.append(fields);
        properties.append(section);
    }
    const file = sources.get(node.source?.occurrence);
    const hasSource = Boolean(file?.name);
    if (hasSource) {
        const section = element('section', undefined, 'inspector-settings-group inspector-source-block');
        section.append(element('h4', 'Source'), element('span', locationLabel(node.source), 'inspector-source-label'));
        properties.append(section);
    }
    if (eligible.some(field => /^(?:append|replace|remove)-provider-profile$/.test(field.property) || field.kind === 'profile-choice')) {
        properties.append(element('p', 'Provider profiles supply operator-managed settings. The controls shown in Settings are editable. Protected settings and credentials are hidden.', 'inspector-muted'));
    }
    if (additional.length) {
        const more = element('details', undefined, 'inspector-more-settings');
        more.open = openSettings.has(entry.key);
        const themeSettings = pageTheme || entry.node.scope === 'theme' || entry.settingPrefix?.startsWith('theme.presets.');
        more.append(element('summary', themeSettings ? 'Additional theme settings' : 'Show all settings (' + additional.length + ' more)'));
        const filter = element('input', undefined, 'inspector-settings-filter');
        filter.type = 'search';
        filter.placeholder = 'Find an optional setting';
        filter.setAttribute('aria-label', 'Find an optional setting');
        const results = element('div');
        const empty = element('p', 'No optional settings match.', 'inspector-muted');
        empty.hidden = true;
        renderSettings(results, entry, additional);
        filter.addEventListener('input', () => {
            const query = filter.value.trim().toLowerCase();
            let matched = false;
            for (const section of results.children) {
                let visible = false;
                for (const row of section.querySelectorAll('[data-setting-kind]')) {
                    row.hidden = !row.querySelector('dt').textContent.toLowerCase().includes(query);
                    visible ||= !row.hidden;
                }
                section.hidden = !visible;
                matched ||= visible;
            }
            empty.hidden = matched;
        });
        more.append(filter, empty, results);
        more.addEventListener('toggle', () => {
            if (more.open) openSettings.add(entry.key);
            else openSettings.delete(entry.key);
        });
        properties.append(more);
    }
    if (!sectionIndex && !footerSide && node.scope !== 'footer' &&
        !settings.length && !templates.length && node.kind !== 'dashboard') {
        let explanation = 'No editable properties.';
        const contextStatus = editor.contextStatus();
        if (contextStatus === 'loading') explanation = 'Checking which settings you can edit…';
        else if (contextStatus === 'paused') explanation = 'Retry editing to check which settings are available.';
        else if (editor.enumerationIncomplete()) explanation = 'No settings were listed for this item. Its capabilities may not have been checked.';
        else if ((node.reason && node.reason !== 'No direct source definition') || projectedFields.some(field => field.state === 'source ambiguous')) {
            explanation = 'This item is read only because its source or property type could not be verified for editing.';
        } else if (eligible.some(isStructuralField)) {
            explanation = 'Manage this item in Layout.';
        } else if (node.kind === 'section' || node.kind === 'diagnostics' || node.kind === 'schema') {
            explanation = 'This section is for navigation and inspection.';
        }
        properties.append(element('p', explanation, 'inspector-muted'));
        const readable = projectedFields.filter(field => field.value !== undefined &&
            field.state !== 'redacted' && field.state !== 'source ambiguous');
        if (readable.length) {
            const values = element('dl', undefined, 'inspector-fields');
            for (const field of readable) {
                property(values, fieldLabel(field.name), field.value === '' ? 'Empty string' : field.value, fieldState(field));
            }
            properties.append(values);
        }
    }
    if (['html', 'custom-api'].includes(node.type) && !editor.enumerationIncomplete() &&
        !eligible.some(field => field.kind === 'template')) {
        properties.append(element('p', 'Template authoring requires the operator’s restricted template policy and a verified literal source. Status bar Custom API uses its fixed JSON format.', 'inspector-muted'));
    }

    editor.update?.();
}

const collectionFieldOrder = ["title", "name", "label", "url", "icon", "description"];

function collectionDisplayName(name, index, item) {
    const singular = fieldLabel(name).replace(/ies$/, 'y').replace(/s$/, '').toLowerCase();
    return collectionItemName(item) ?? fieldLabel(singular) + ' ' + index;
}

function renderSettings(container, entry, settings, item, readOnly = false) {
    const rank = name => {
        const index = collectionFieldOrder.indexOf(name);
        return index < 0 ? collectionFieldOrder.length : index;
    };
    const prefix = item ? item.path + '.' : readOnly ? '' : entry.settingPrefix ?? '';
    const themed = !readOnly && (['theme', 'page-theme'].includes(entry.node.scope) || prefix.startsWith('theme.presets.'));
    const groupFields = themed ? settings.map(field => {
        const path = field.property.slice((prefix || 'theme.').length);
        return !path.includes('.') && !field.group && !isStructuralField(field) ?
            { ...field, group: path.includes('color') ? 'Colors' : 'General' } : field;
    }) : settings;
    for (const [group, rows] of settingsGroups(groupFields, prefix)) {
        const section = element('section', undefined, 'inspector-settings-group');
        if (group) section.append(element('h4', group));
        const fields = element('dl');
        const itemActions = element('div', undefined, 'inspector-edit-property inspector-collection-actions');
        if (item) rows.sort((a, b) => rank(a.name) - rank(b.name));
        for (const { field, name } of rows) {
            const label = fieldLabel(field.property === item?.path ? 'Value' : name || 'Value');
            if (readOnly) {
                const state = fieldState(field);
                const value = field.value === '' ? 'Empty string' : field.value ?? state;
                const notes = [field.value === undefined ? '' : state, field.effective === undefined ? '' : 'Effective: ' + field.effective];
                if (field.origin && field.origin !== 'Built-in widget default') notes.push(field.origin);
                if (field.source) notes.push(locationLabel(field.source));
                property(fields, label, value, notes.filter(Boolean).join(' · '));
                continue;
            }
            if (isStructuralField(field)) continue;
            const projected = entry.node.fields?.find(item => item.name === field.property);
            const inherited = projected?.state === 'inherited' && projected.origin !== 'Built-in widget default';
            let origin = '';
            if (field.state === 'default') {
                if (inherited) origin = projected.origin || 'Inherited';
                else if (entry.node.scope === 'page-theme') origin = 'Inherited from the active theme';
                else if (field.value == null || field.value === '') origin = 'Not set';
                else origin = 'Built-in default';
                if (field.kind === 'boolean' && typeof field.value === 'boolean') origin += field.value ? ' · On' : ' · Off';
            } else if (field.value === '') {
                origin = 'Configured · Empty string';
            }
            const note = [field.help, field.kind === 'template' && field.options?.join(', ')].filter(Boolean).join(' · ');
            const position = field.property === 'position' ? draftFooterPositions.get(entry.key) : undefined;
            const explanation = position === undefined ? note : ['Staged position', note].filter(Boolean).join(' · ');
            property(fields, label, position === undefined ? '' : String(position), explanation,
                position === undefined ? editor.control(entry.controlKey ?? (entry.settingPrefix ? entry.parent.key : entry.key), label, field.property, element, item?.context ?? entry.node.label) : undefined);
            fields.lastElementChild.dataset.settingKind = field.kind;
            if (origin) {
                const details = fields.lastElementChild.lastElementChild;
                const state = element('small', origin, 'inspector-value-origin');
                if (note) details.insertBefore(state, details.lastElementChild);
                else details.append(state);
            }
            const staged = element('small', undefined, 'inspector-staged-value');
            staged.dataset.settingStaged = '';
            staged.hidden = true;
            fields.lastElementChild.lastElementChild.append(staged);
        }
        if (fields.childElementCount) section.append(fields);
        if (itemActions.childElementCount) section.append(itemActions);
        container.append(section);
    }
}

function renderCollections(container, entry, collections, parentLabel = entry.node.label) {
    for (const { name, actions, items } of collections.values()) {
        const label = fieldLabel(name);
        const singular = label.replace(/ies$/, 'y').replace(/s$/, '').toLowerCase();
        const section = element('section', undefined, 'inspector-collection');
        section.setAttribute('aria-label', label);
        const header = element('div', undefined, 'inspector-collection-header');
        header.append(element('h4', label));
        const controls = element('div', undefined, 'inspector-edit-property inspector-collection-actions');
        for (const field of actions) {
            const action = field.property.endsWith('.append-collection') ? 'Add ' + singular : 'Reset ' + label.toLowerCase();
            controls.append(editor.control(entry.key, action, field.property, element, parentLabel));
        }
        if (controls.childElementCount) header.append(controls);
        section.append(header);
        if (!items.size) section.append(element('p', 'No entries.', 'inspector-muted'));
        const large = items.size >= 10;
        const filterKey = entry.key + ':' + collectionsKey(items, name);
        const itemRows = [];
        if (large) section.dataset.collectionFiltered = '';
        for (const [index, item] of [...items].sort(([left], [right]) => left - right)) {
            const itemLabel = collectionDisplayName(name, index, item);
            const context = parentLabel + ' · ' + itemLabel;
            const card = element('details', undefined, 'inspector-collection-item');
            const key = entry.key + ':' + item.path;
            card.dataset.collectionKey = key;
            card.open = collectionDisclosure.get(key) ?? (items.size === 1 && item.collections.size > 0);
            const summary = element('summary', itemLabel);
            const itemActions = item.fields.filter(field => collectionItemAction(field, item));
            const commands = () => itemActions.map(field => ({ key: entry.controlKey ?? (entry.settingPrefix ? entry.parent.key : entry.key),
                field, label: fieldLabel(field.property.split('.').at(-1)) + ' · ' + itemLabel, context }));
            if (itemActions.length) summary.append(actionTrigger(itemLabel, commands));
            card.append(summary);
            const populate = () => {
                if (card.childElementCount > 1) return;
                const body = element('div', undefined, 'inspector-collection-body');
                renderCollections(body, entry, item.collections, context);
                renderSettings(body, entry, item.fields.filter(field => !collectionItemAction(field, item)),
                    { path: item.path, label: itemLabel, context });
                card.append(body);
            };
            if (!large || card.open) populate();
            card.addEventListener('toggle', () => {
                if (!card.isConnected) return;
                collectionDisclosure.set(key, card.open);
                if (card.open) {
                    populate();
                    editor.update?.();
                } else if (large) card.querySelector(':scope > .inspector-collection-body')?.remove();
            });
            itemRows.push({ card, itemLabel: itemLabel.toLowerCase() });
            section.append(card);
        }
        if (large) {
            const filter = element('input', undefined, 'inspector-collection-filter');
            filter.type = 'search';
            filter.placeholder = 'Find ' + label.toLowerCase();
            filter.setAttribute('aria-label', filter.placeholder);
            filter.value = collectionFilters.get(filterKey) ?? '';
            const empty = element('p', 'No entries match this search.', 'inspector-muted');
            empty.setAttribute('role', 'status');
            const applyFilter = () => {
                const query = filter.value.trim().toLowerCase();
                collectionFilters.set(filterKey, filter.value);
                for (const { card, itemLabel } of itemRows) {
                    card.hidden = !itemLabel.includes(query);
                    if (card.hidden && card.contains(contextTrigger)) closeItemActions();
                }
                empty.hidden = itemRows.some(({ card }) => !card.hidden);
            };
            header.after(filter, empty);
            filter.addEventListener('input', applyFilter);
            applyFilter();
        }
        container.append(section);
    }
}

function collectionsKey(items, name) {
    const first = items.values().next().value;
    return first ? first.path.slice(0, first.path.lastIndexOf('[')) : name;
}

function layoutButton(entry) {
    const { node, key } = entry;
    const button = element('button', undefined, 'inspector-card');
    button.type = 'button';
    button.dataset.layoutKey = key;
    button.dataset.layoutKind = node.type ?? (isColumn(node) ? 'column' : node.kind);
    button.setAttribute('aria-label', accessibleEntryLabel(entry));
    button.setAttribute('aria-pressed', String(selection === key));
    const icon = structuralIcon(entry);
    const label = element('span', undefined, 'inspector-card-name');
    appendStructuralTitle(label, entry, 'inspector-card-title', !(layoutDraftVisible && layoutDraft), true);
    button.title = isColumn(node) ? node.label : displayLabel(entry);
    if (entry.draft) {
        button.disabled = true;
        button.dataset.draftWidget = '';
    }
    if (stagedKeys.has(key)) button.dataset.draftChange = '';
    button.append(icon, label);
    if (!entry.draft) layoutCards.set(key, button);
    return button;
}

// Workspace actions follow the selectors, not the selected tree or canvas item.
const dashboardActions = new Set(['create-dashboard', 'rename-dashboard', 'remove-dashboard',
    'move-dashboard-up', 'move-dashboard-down']);
const pageActions = new Set(['create-page', 'add-existing-page', 'rename-page', 'change-page-route',
    'remove-page', 'move-page-up', 'move-page-down', 'remove-from-dashboard']);

function navigationCommands(kind) {
    const owner = entries.get('dashboard');
    const current = entries.get(pageKey);
    if (!owner) return [];
    const groups = [
        ['dashboard-tools.' + dashboard.value, owner],
        ['dashboard.' + dashboard.value + '.' + pageKey, current],
        [pageKey, current],
    ];
    const allowed = kind === 'dashboard' ? dashboardActions : pageActions;
    const seen = new Set();
    const commands = [];
    for (const [key, entry] of groups) {
        if (!entry) continue;
        for (const field of editor.alternateFields(key)) {
            if (!allowed.has(field.property) || seen.has(field.property)) continue;
            seen.add(field.property);
            commands.push({ key, field, label: actionLabel(field, entry),
                context: entry.node.label, dashboardLabel: owner.node.label });
        }
    }
    return commands;
}

function renderNavigationActions() {
    for (const kind of ['dashboard', 'page']) {
        const picker = find(kind).parentElement;
        const previous = picker.querySelector('[data-navigation-actions]');
        const available = editing && navigationCommands(kind).length > 0;
        if (!available) {
            if (contextTrigger === previous) closeItemActions();
            previous?.remove();
            continue;
        }
        if (previous) continue;
        const trigger = actionTrigger(kind === 'dashboard' ? 'Configuration' : 'Page',
            () => navigationCommands(kind));
        trigger.dataset.navigationActions = kind;
        picker.append(trigger);
    }
}

// The selected-item Layout toolbar owns ordinary item management affordances. Structure remains a
// pure navigator and Settings is limited to the selected item's scalar fields.
function renderManagement() {
    const tools = find('layout-tools');
    if (!tools) return;
    if (tools.contains(contextTrigger)) closeItemActions();
    tools.querySelector('[data-layout-management]')?.remove();
    layout.querySelector('[data-dashboard-pages-management]')?.remove();
    const entry = entries.get(selection);
    if (!entry) return;
    // Dashboard membership follows selection, not the cached page layout.
    // Keep the section in the original page canvas rather than the compact toolbar.
    if (entry.node.kind === 'dashboard') {
        const canvas = layout.querySelector('.inspector-page-map') ?? layout;
        canvas.prepend(dashboardPageLayout(entry));
    }
    if (!editing) return;
    const commands = itemCommands(entry).filter(command =>
        !dashboardActions.has(command.field.property) && !pageActions.has(command.field.property));
    const microRegion = entry.node.type === 'status-bar' || ['footer-left', 'footer-right'].includes(entry.node.scope);
    const addUnavailable = microRegion && !editor.contextStatus() && !editor.enumerationIncomplete() &&
        !commands.some(command => command.field.property === 'append-widget');
    const pageEntry = entries.get(pageKey);
    const sizes = pageEntry && (entry === pageEntry || isColumn(entry.node)) &&
        editor.control(pageKey, 'Dashboard column sizes', 'change-column-sizes', element, pageEntry.node.label);
    if (!commands.length && !addUnavailable && !sizes) return;
    const management = element('div', undefined, 'inspector-layout-management');
    management.dataset.layoutManagement = '';
    management.setAttribute('role', 'group');
    management.setAttribute('aria-label', 'Manage ' + displayLabel(entry));
    management.append(element('span', displayLabel(entry), 'inspector-layout-management-label'));
    const secondary = [];
    for (const command of commands.sort((a, b) => actionSection(a.field.property) - actionSection(b.field.property))) {
        if (command.field.scope === 'footer' && actionSection(command.field.property) >= 2) {
            secondary.push(command);
            continue;
        }
        const dashboardLabel = command.field.property === "remove-from-dashboard"
            ? view.dashboards[Number(dashboard.value)]?.label
            : undefined;
        const control = editor.control(command.key, command.label,
            command.field.property, element, command.context,
            false, dashboardLabel);
        if (!control) continue;
        if (/^(remove-|delete-)|\.remove-/.test(command.field.property)) control.classList.add('inspector-destructive');
        management.append(control);
    }
    if (secondary.length) management.append(actionTrigger(displayLabel(entry), () => secondary, 'More actions'));
    if (sizes) {
        const dropdown = sizes.querySelector('select');
        dropdown.dataset.dashboardColumnSizes = '';
        dropdown.title = 'Stage changes to the configured dashboard column sizes';
        management.append(sizes);
    }
    if (addUnavailable) management.append(element('small', 'Adding a micro-widget requires a verified, writable list or insertion point.', 'inspector-muted'));
    if (management.childElementCount > 1) tools.append(management);
}

function actionLabel(field, entry) {
    if (field.property === 'append-provider-profile') return 'Add widget from provider profile';
    if (field.property === 'replace-provider-profile') return 'Replace widget from provider profile';
    if (field.property === 'remove-provider-profile') return 'Remove profiled widget';
    const [destination, includeAction] = field.property.includes('.') ? field.property.split('.', 2) : ['', field.property];
    const includeLabel = {
        'extract-include': 'Extract to new include',
        'attach-include': 'Attach existing include',
        'inline-include': 'Inline and keep include file',
    }[includeAction];
    if (includeLabel) return destination ? fieldLabel(destination) + ' · ' + includeLabel : includeLabel;
    if (field.property === 'widget-defaults.types.add-named-entry') return 'Add widget defaults';
    if (field.property.startsWith('widget-defaults.types.') && field.property.endsWith('.remove-named-entry')) return 'Remove widget defaults';
    if (field.property === 'theme.presets.add-named-entry') return 'Add theme preset';
    if (field.property.startsWith('theme.presets.') && field.property.endsWith('.remove-named-entry')) return 'Remove theme preset';
    if (field.property === 'theme.remove-page-theme') return 'Remove page theme override';
    const collectionLabel = collectionActionLabel(field, entry.node.label);
    if (collectionLabel) return collectionLabel;
    if (field.property === 'create-page') return 'Add page';
    if (field.property === 'change-page-route') return 'Change page route';
    if (field.property === 'create-dashboard') return 'Add dashboard';
    if (field.property === 'move-dashboard-up') return 'Move dashboard up';
    if (field.property === 'move-dashboard-down') return 'Move dashboard down';
    if (field.property === 'remove-page') return 'Delete page definition';
    if (field.property === 'add-existing-page') return 'Reference existing page';
    if (entry.collectionItem && field.property.startsWith(entry.collectionItem.path + '.')) {
        return fieldLabel(field.property.slice(entry.collectionItem.path.length + 1));
    }
    if (field.property !== 'append-widget') return fieldLabel(field.property);
    return field.scope === 'footer' || entry.node.type === 'status-bar' ? 'Add micro-widget' : 'Add widget';
}

// Only advertised structural capabilities belong in the row menu. Property,
// provider configuration and source-file settings stay in their own forms.
function itemCommands(entry) {
    const key = entry.controlKey ?? (entry.settingPrefix ? entry.parent.key : entry.key);
    if (entry.syntheticCollection) {
        const fields = entry.collectionItem?.fields ?? entry.collectionActions ?? [];
        return fields.filter(field => isStructuralField(field) && field.kind !== 'template')
            .map(field => ({ key, field, label: actionLabel(field, entry), context: entry.node.label }));
    }
    const groups = [[key, ownEditorFields(entry, key)]];
    if (entry.node.kind === 'page') {
        const membership = 'dashboard.' + dashboard.value + '.' + entry.key;
        groups.push([membership, editor.alternateFields(membership)]);
    } else if (entry.node.kind === 'dashboard' && dashboard.value !== globalChoice) {
        const dashboardKey = 'dashboard-tools.' + dashboard.value;
        groups.push([dashboardKey, editor.alternateFields(dashboardKey)]);
    }
    const commands = [];
    const seen = new Set();
    for (const [ownerKey, fields] of groups) {
        for (const field of fields) {
            if (!isStructuralField(field) || field.kind === 'template' || seen.has(field.handle)) continue;
            // Global Layout tools already own Add column; dashboard membership owns its own tools.
            if (['add-column', 'change-column-sizes'].includes(field.property) ||
                entry.node.kind === 'dashboard' && ['create-page', 'add-existing-page'].includes(field.property)) continue;
            // Collection actions appear with the collection or member, not its parent.
            if (/\[\d+\]/.test(field.property) || /\.(append|reset)-collection$/.test(field.property)) continue;
            seen.add(field.handle);
            const label = field.property === 'append-widget' && ['group', 'stack', 'split-column'].includes(entry.node.type)
                ? 'Add member' : actionLabel(field, entry);
            commands.push({ key: ownerKey, field, label, context: entry.node.label });
        }
    }
    return commands;
}

function collectionItemAction(field, item) {
    return ['move-up', 'move-down', 'remove-item'].some(action =>
        field.kind === 'action' && field.property === item.path + '.' + action);
}

function actionTrigger(title, commands, label) {
    const actions = element('button', label, 'inspector-context-trigger');
    actions.type = 'button';
    actions.dataset.editorMenu = '';
    if (label) actions.dataset.labeledActions = '';
    actions.title = (label ?? 'Actions') + ' for ' + title;
    actions.setAttribute('aria-label', actions.title);
    actions.setAttribute('aria-controls', 'inspector-item-actions');
    actions.setAttribute('aria-expanded', 'false');
    actions.addEventListener('click', event => {
        // Collection summaries must not expand when their action button is used.
        event.preventDefault();
        event.stopPropagation();
        if (actions.disabled || editor.contextStatus?.() === 'loading') return;
        openItemActions(title, actions, commands());
    });
    return actions;
}

function closeItemActions(restoreFocus = false) {
    const panel = find('item-actions');
    if (!panel?.matches(':popover-open')) return;
    panel.hidePopover();
    if (restoreFocus) {
        if (contextTrigger?.isConnected && contextTrigger.getClientRects().length) contextTrigger.focus({ preventScroll: true });
        else heading.focus({ preventScroll: true });
    }
}

function positionItemActions(panel, trigger) {
    const anchor = trigger.getBoundingClientRect();
    const pane = trigger.closest('.inspector-panel-body')?.getBoundingClientRect();
    if (!trigger.isConnected || !anchor.width || anchor.bottom <= Math.max(0, pane?.top ?? 0) ||
        anchor.top >= Math.min(innerHeight, pane?.bottom ?? innerHeight)) {
        closeItemActions();
        return;
    }
    panel.style.maxHeight = '';
    const bounds = panel.getBoundingClientRect();
    const below = innerHeight - anchor.bottom;
    const above = anchor.top;
    const placeAbove = below < bounds.height + 8 && above > below;
    const room = Math.max(80, (placeAbove ? above : below) - 12);
    panel.style.maxHeight = Math.min(innerHeight - 16, room) + 'px';
    panel.style.left = Math.max(8, Math.min(anchor.right - bounds.width, innerWidth - bounds.width - 8)) + 'px';
    const top = placeAbove ? anchor.top - panel.offsetHeight - 4 : anchor.bottom + 4;
    panel.style.top = Math.max(8, Math.min(top, innerHeight - panel.offsetHeight - 8)) + 'px';
}

function actionSection(property) {
    const action = property.split('.').at(-1);
    if (action.startsWith('move-') || ['page-include-up', 'page-include-down'].includes(action)) return 0;
    if (/^(remove-|delete-)/.test(action)) return 3;
    if (/^(append-|add-|create-|insert-)/.test(action)) return 1;
    return 2;
}

function openItemActions(title, trigger, commands) {
    const panel = find('item-actions');
    if (panel.matches(':popover-open') && contextTrigger === trigger) {
        closeItemActions(true);
        return;
    }
    closeItemActions();
    contextTrigger = trigger;
    const body = find('item-actions-body');
    find('item-actions-title').textContent = title;
    body.replaceChildren();
    let previousSection;
    for (const { key, field, label, context, dashboardLabel } of commands.sort((a, b) =>
        actionSection(a.field.property) - actionSection(b.field.property))) {
        const control = editor.control(key, label, field.property, element, context, false, dashboardLabel);
        if (!control) continue;
        const section = actionSection(field.property);
        if (previousSection !== undefined && section !== previousSection) body.append(element('hr'));
        previousSection = section;
        if (section === 3) control.classList.add('inspector-destructive');
        // Enum and text actions still need their labelled input, not an
        // ambiguous value or an immediate mutation.
        if (control.tagName !== 'BUTTON') {
            const row = element('div', undefined, 'inspector-context-field');
            row.append(element('span', label), control);
            body.append(row);
        } else body.append(control);
    }
    if (!body.childElementCount) return;
    trigger.setAttribute('aria-expanded', 'true');
    panel.showPopover({ source: trigger });
    positionItemActions(panel, trigger);
    editor.update?.();
    body.querySelector('button:not(:disabled), select:not(:disabled), input:not(:disabled)')?.focus({ preventScroll: true });
}

function layoutRow(entry) {
    const card = layoutButton(entry);
    if (layoutDraftVisible && layoutDraft || entry.draft) return card;
    const row = element('div', undefined, 'inspector-layout-row');
    row.append(card);
    return row;
}

function layoutChildren(entry) {
    return layoutDraftChildren.get(entry.key) ?? entry.children;
}

function isFooterMove(change) {
    return change?.field.scope === 'footer' && ['move-up', 'move-down'].includes(change.field.property);
}

function projectDraftFooter() {
    draftFooterPositions = new Map();
    if (!layoutDraftVisible || !isFooterMove(layoutDraft)) return;
    const { key, origin, field } = layoutDraft;
    const source = entries.get(key);
    if (!source || source !== origin || !['footer-left', 'footer-right'].includes(source.parent?.node.scope)) return;
    const siblings = source.parent.children;
    const positions = projectFooterPositions(siblings.map(child => exposedNumber(child.node, 'position')), siblings.indexOf(source), field.property);
    for (const [index, position] of positions ?? []) draftFooterPositions.set(siblings[index].key, position);
}

function draftTargetKey(currentPage, option) {
    let target = currentPage;
    for (const part of option.split(' / ')) {
        if (/^Page \d+$/.test(part)) {
            const key = 'page.' + (Number(part.slice(5)) - 1);
            target = entries.get(key);
        } else if (/^Column \d+$/.test(part)) {
            target = target?.children.filter(child => isColumn(child.node))[Number(part.slice(7)) - 1];
        } else if (part === 'Head widgets' || part === 'Bottom widgets') {
            target = target?.children.find(child => child.node.label === part);
        } else {
            const member = / (\d+)$/.exec(part);
            target = member ? target?.children[Number(member[1]) - 1] : undefined;
        }
        if (!target) break;
    }
    return target;
}

function projectDraftLayout() {
    layoutDraftChildren = new Map();
    if (!layoutDraftVisible || !layoutDraft) return;
    const { key, field, value, origin } = layoutDraft;
    const action = field.property;
    const source = entries.get(key);
    if (isFooterMove(layoutDraft)) return;
    const draftNode = (node, children = [], draftKey = key + '.draft') => ({
        node,
        children: children.map((child, index) => draftNode(child.node, child.children, draftKey + '.' + index)),
        key: draftKey,
        draft: true,
    });
    const change = (parent, alter) => {
        if (!parent) return;
        const children = layoutChildren(parent).slice();
        alter(children);
        layoutDraftChildren.set(parent.key, children);
    };
    if (!source) return;
    if (action === 'append-widget' || action === 'add-widget-after') {
        const creation = Array.isArray(value) && value[0] === 'new-include' ? value[2] : value;
        const type = Array.isArray(creation) ? creation[0] : creation;
        const added = draftNode({ label: widgetDisplayLabel(type), type, kind: 'widget' });
        const parent = action === 'append-widget' ? source : source.parent;
        change(parent, children => children.splice(action === 'append-widget' ? children.length : children.indexOf(source) + 1, 0, added));
    } else if (action === 'add-column' || action.startsWith('insert-column-')) {
        const added = draftNode({ label: 'Column · ' + value, kind: 'section' });
        const parent = action === 'add-column' ? source : source.parent;
        change(parent, children => {
            const index = action === 'add-column' ? children.findLastIndex(item => isColumn(item.node)) + 1 :
                children.indexOf(source) + Number(action === 'insert-column-after');
            children.splice(index, 0, added);
        });
    } else if (source.parent) {
        change(source.parent, children => {
            const index = children.indexOf(source);
            if (['remove-column', 'remove-widget'].includes(action)) children.splice(index, 1);
            if (action === 'ungroup') children.splice(index, 1, ...source.children);
            const offset = { 'move-up': -1, 'move-down': 1, 'move-column-left': -1, 'move-column-right': 1 }[action];
            if (offset) [children[index], children[index + offset]] = [children[index + offset], children[index]];
        });
    }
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
        if (entry.syntheticCollection) block.dataset.layoutCollection = entry.node.kind;
        else if (entry.children.some(child => child.syntheticCollection) && !entry.children.some(child => !child.syntheticCollection)) {
            block.dataset.layoutCollectionOwner = '';
        }
        block.append(layoutRow(entry));
        const children = layoutChildren(entry);
        if (children.length) {
            const namedBookmarkGroup = /^groups\[\d+\]$/.test(entry.collectionItem?.path ?? '') &&
                entry.parent?.parent?.node.type === 'bookmarks' && collectionItemName(entry.collectionItem);
            if (namedBookmarkGroup || ['group', 'stack', 'split-column'].includes(entry.node.type)) {
                block.dataset.layoutGroupBoundary = '';
            }
            const details = element('details', undefined, 'inspector-container');
            details.dataset.layoutGroup = entry.key;
            details.dataset.layoutKind = entry.node.type ?? entry.node.kind;
            const label = entry.node.kind === 'collection' ? 'Collection members' :
                entry.node.kind === 'collection-item' ? 'Nested collections' :
                {group: 'Group members', stack: 'Stack members', 'split-column': 'Split columns'}[entry.node.type] ?? 'Nested widgets';
            const summary = element('summary', label + ' (' + children.length + ')');
            if (!entry.draft && !(layoutDraftVisible && layoutDraft)) {
                // Keep native disclosure and selection as separate keyboard targets.
                block.classList.add('inspector-integrated-disclosure');
                const description = label + ' (' + children.length + ') for ' + displayLabel(entry);
                summary.textContent = '';
                summary.append(element('span', description, 'visually-hidden'));
                summary.title = description;
            }
            details.append(summary);
            // Build the nested composition only while it is expanded.
            if (layoutExpanded.has(entry.key) || entry.draft || layoutDraftChildren.has(entry.key)) {
                details.open = true;
                details.append(layoutWidgets(children, entry, entry.node.type));
            }
            block.append(details);
        }
        items.append(block);
    }
    return items;
}

function isColumn(node) {
    return node.kind === 'section' && /^Column(?: \d+)?(?: · (?:small|medium|full))?$/.test(node.label);
}

function layoutRegion(entry) {
    const region = element('section', undefined, 'inspector-region');
    if (isColumn(entry.node)) region.dataset.width = columnWidth(entry.node.label) ?? (entry.draft ? entry.node.label.split(' · ')[1] : 'unknown');
    else region.dataset.region = entry.node.label === 'Head widgets' ? 'head' : 'bottom';
    region.append(layoutRow(entry));
    if (region.dataset.width === 'unknown') region.append(element('small', 'Column width unavailable', 'inspector-muted'));
    const children = layoutChildren(entry);
    if (children.length) region.append(layoutWidgets(children, entry));
    else {
        const empty = element('div', undefined, 'inspector-empty-region');
        empty.append(element('small', 'Empty region', 'inspector-muted'));
        if (editing && !entry.draft && !(layoutDraftVisible && layoutDraft)) {
            const add = editor.control(entry.key, 'Add widget', 'append-widget', element, entry.node.label);
            if (add) {
                add.classList.add('inspector-empty-add');
                empty.append(add);
            }
        }
        region.append(empty);
    }
    return region;
}

function pageLayout() {
    const entry = entries.get(pageKey);
    if (!entry) return element('p', 'This dashboard has no pages.', 'inspector-muted');
    const body = element('div', undefined, 'inspector-page-map');
    const focus = entries.get(layoutFocus);
    if (focus && focus !== entry) {
        body.dataset.columnFocus = '';
        if (isColumn(focus.node)) body.append(layoutRegion(focus));
        else body.append(layoutWidgets([focus], focus.parent));
        return body;
    }
    const columns = element('div', undefined, 'inspector-columns');
    const children = layoutChildren(entry);
    const draftSizes = layoutDraftVisible && layoutDraft?.field.property === 'change-column-sizes'
        ? layoutDraft.value.split(',') : [];
    let index = 0;
    const head = children.find(child => child.node.label === 'Head widgets');
    const bottom = children.find(child => child.node.label === 'Bottom widgets');
    if (head) body.append(layoutRegion(head));
    for (const child of children) {
        if (!isColumn(child.node)) continue;
        const size = draftSizes[index++];
        const column = size ? { ...child, node: { ...child.node, label: child.node.label.split(' · ')[0] + ' · ' + size } } : child;
        columns.append(layoutRegion(column));
    }
    if (editing && columns.childElementCount > 1) buildEditorColumnDividers(columns);
    body.append(columns);
    if (bottom) body.append(layoutRegion(bottom));
    return body;
}

const editorColumnPreference = 'glance.config-editor.column-widths';
const editorColumnMinimum = 160;
const editorColumnWeights = {};
try {
    const stored = JSON.parse(localStorage.getItem(editorColumnPreference));
    for (const count of [2, 3]) {
        const weights = stored?.[count];
        if (Array.isArray(weights) && weights.length === count &&
            weights.every(weight => Number.isFinite(weight) && weight >= 0 && weight <= 1) &&
            Math.abs(weights.reduce((total, weight) => total + weight, 0) - 1) < 0.001) {
            editorColumnWeights[count] = weights;
        }
    }
} catch {
    // Column widths also work when browser storage is disabled.
}

function saveEditorColumnWidths() {
    try {
        localStorage.setItem(editorColumnPreference, JSON.stringify(editorColumnWeights));
    } catch {
        // Storage is optional.
    }
}

function syncEditorColumnWidths(columns) {
    const regions = Array.from(columns.children);
    const horizontal = getComputedStyle(columns).flexDirection === 'row' && columns.clientWidth > 0;
    columns.toggleAttribute('data-horizontal', horizontal);
    const weights = editorColumnWeights[regions.length];
    const reset = find('layout-tools').querySelector('[data-reset-column-widths]');
    if (reset) reset.hidden = !horizontal;
    regions.forEach((region, index) => {
        region.style.setProperty('--editor-column-grow', weights?.[index] ?? 1);
    });
    if (!horizontal) return;
    regions.slice(0, -1).forEach((region, index) => {
        const divider = region.querySelector('[data-editor-column-divider]');
        divider.setAttribute('aria-valuenow', region.offsetWidth);
        divider.setAttribute('aria-valuemax', Math.max(editorColumnMinimum, region.offsetWidth + regions[index + 1].offsetWidth - editorColumnMinimum));
    });
}

function buildEditorColumnDividers(columns) {
    columns.dataset.editorColumns = '';
    const regions = Array.from(columns.children);
    regions.slice(0, -1).forEach((region, index) => {
        const divider = element('div', undefined, 'inspector-column-divider');
        divider.dataset.editorColumnDivider = '';
        divider.tabIndex = 0;
        divider.setAttribute('role', 'separator');
        const title = 'Column ' + (index + 1);
        region.id = 'inspector-editor-column-' + (index + 1);
        divider.setAttribute('aria-label', 'Resize ' + title);
        divider.setAttribute('aria-controls', region.id);
        divider.setAttribute('aria-orientation', 'vertical');
        divider.setAttribute('aria-valuemin', editorColumnMinimum);
        let drag;
        const widths = () => regions.map(item => item.getBoundingClientRect().width);
        const resize = (before, target) => {
            const pair = before[index] + before[index + 1];
            const width = Math.max(editorColumnMinimum, Math.min(pair - editorColumnMinimum, target));
            before = before.slice();
            before[index] = width;
            before[index + 1] = pair - width;
            const excess = before.map(value => Math.max(0, value - editorColumnMinimum));
            const total = excess.reduce((sum, value) => sum + value, 0);
            if (!total) return;
            editorColumnWeights[regions.length] = excess.map(value => value / total);
            syncEditorColumnWidths(columns);
        };
        const direction = () => getComputedStyle(columns).direction === 'rtl' ? -1 : 1;
        divider.addEventListener('pointerdown', event => {
            if (event.button !== 0) return;
            drag = { x: event.clientX, widths: widths() };
            divider.setPointerCapture(event.pointerId);
            divider.focus({ preventScroll: true });
            event.preventDefault();
        });
        divider.addEventListener('pointermove', event => {
            if (drag) resize(drag.widths, drag.widths[index] + (event.clientX - drag.x) * direction());
        });
        divider.addEventListener('lostpointercapture', () => {
            if (drag) saveEditorColumnWidths();
            drag = undefined;
        });
        divider.addEventListener('keydown', event => {
            const before = widths();
            const current = before[index];
            const targets = { ArrowLeft: current - 16 * direction(), ArrowRight: current + 16 * direction(),
                Home: editorColumnMinimum, End: before[index] + before[index + 1] - editorColumnMinimum };
            if (!Object.hasOwn(targets, event.key)) return;
            event.preventDefault();
            resize(before, targets[event.key]);
            saveEditorColumnWidths();
        });
        region.append(divider);
    });
}

if (editing) new ResizeObserver(() => {
    const columns = layout.querySelector('[data-editor-columns]');
    if (columns) syncEditorColumnWidths(columns);
}).observe(layout);

function footerLayout(entry) {
    const body = element('div', undefined, 'inspector-footer-map');
    // Position is allowlisted. Unverified placement gets its own lane.
    const positioned = new Map();
    for (const child of entry.children) {
        const position = draftFooterPositions.get(child.key) ?? exposedNumber(child.node, 'position');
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

function navigationButton(label, go) {
    const button = element('button', label);
    button.type = 'button';
    button.addEventListener('click', go);
    return button;
}

function fileBrowser() {
    const panel = element('div', undefined, 'inspector-file-browser');
    const rootFile = view.sources.find(source => !source.parent);
    if (!rootFile) {
        panel.append(element('p', 'Source information is unavailable.', 'inspector-muted'));
        return panel;
    }
    const label = source => source.name || (source.opaque ? 'Protected source' : 'Configuration file');
    const root = element('section', undefined, 'inspector-file-section');
    root.append(element('h4', label(rootFile)));
    const direct = view.sources.filter(source => source.parent === rootFile.id);
    const management = element('div', undefined, 'inspector-edit-property');
    const rootList = element('ul', undefined, 'inspector-reference-list inspector-root-files');
    const names = {
        'add-page-include': 'Add existing page file',
        'create-page-include': 'Create new page file',
        'remove-page-include': 'Remove from configuration',
        'page-include-up': 'Move up',
        'page-include-down': 'Move down',
    };
    for (const source of direct) {
        const row = element('li');
        row.append(element('span', label(source)));
        const key = 'root-file.' + source.id;
        const commands = [];
        for (const field of editor.alternateFields(key)) {
            if (!Object.hasOwn(names, field.property)) continue;
            if (field.property === 'add-page-include' || field.property === 'create-page-include') {
                const control = editor.control(key, names[field.property], field.property, element, label(source));
                if (control) management.append(control);
            } else commands.push({ key, field, label: names[field.property], context: label(source) });
        }
        if (commands.length) row.append(actionTrigger(label(source), () => commands));
        rootList.append(row);
    }
    root.append(management, element('h5', 'Included files in configuration order'), rootList);
    if (!direct.length) root.append(element('p', 'There are no direct includes.', 'inspector-muted'));
    else if (editing && !management.childElementCount) root.append(element('p',
        'Page file actions require a writable root pages list and a verified single-page reference.', 'inspector-muted'));
    panel.append(root);
    if (!editing) {
        const relationships = element('details', undefined, 'inspector-file-section');
        relationships.append(element('summary', 'All include relationships'), sourceList());
        panel.append(relationships);
    }
    return panel;
}

function sourceList() {
    const list = element('ul', undefined, 'inspector-reference-list');
    for (const item of view.sources) {
        const label = item.name ?? 'Protected source';
        const parent = sources.get(item.parent);
        const relation = parent ? 'Included by ' + (parent.name ?? 'a protected file') + ' · Line ' + item.directiveLine : 'Root configuration';
        const count = sourceUses.get(item.definition) ?? 0;
        const row = element('li');
        row.append(element('strong', label), element('small', relation + (count > 1 ? ' · ' + count + ' references' : '')));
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
        case 'sources': return fileBrowser();
        case 'diagnostics': {
            const list = element('ul', undefined, 'inspector-reference-list');
            for (const text of view.diagnostics ?? []) list.append(element('li', text));
            return list.childElementCount ? list : element('p', 'No configuration diagnostics.', 'inspector-muted');
        }
        case 'schema': return schemaReference();
        default: {
            const section = element('section', undefined, 'inspector-global-layout');
            section.append(layoutRow(entry));
            if (node.scope === 'footer-left' || node.scope === 'footer-right') section.append(footerLayout(entry));
            else if (children.length) section.append(layoutWidgets(children, entry));
            return section;
        }
    }
}

function ensureLayout(entry, reveal = false) {
    if (!layout || !view) return;
    const globalEntry = entry?.key.startsWith('global.') ? entry : null;
    let globalRoot = globalEntry;
    while (globalRoot?.parent && !globalRoot.node.scope?.startsWith('footer-')) globalRoot = globalRoot.parent;
    const unavailable = false;
    const availabilityChanged = unavailable !== workspace.hasAttribute('data-layout-unavailable');
    workspace.toggleAttribute('data-layout-unavailable', unavailable);
    layoutSwitch.hidden = unavailable;
    syncSidePanes();
    if (availabilityChanged) applyPreferredWidths();
    if (unavailable && workspace.dataset.navigator === 'layout') {
        workspace.dataset.navigator = 'structure';
        if (workspace.dataset.panel === 'layout') workspace.dataset.panel = 'structure';
        layoutSwitch.setAttribute('aria-pressed', 'false');
        panelSwitch.querySelector('[data-panel-target="structure"]').setAttribute('aria-pressed', 'true');
    }
    layoutSwitch.textContent = 'Layout';
    if (unavailable || !wideEditor.matches && workspace.dataset.panel !== 'layout' &&
        (narrow.matches || workspace.dataset.navigator !== 'layout')) return;
    reveal ||= layoutRevealSelection !== undefined && layoutRevealSelection === entry?.key;
    layoutRevealSelection = undefined;
    const key = globalRoot?.key ?? (pageKey ?? 'empty') + ':' + (layoutFocus ?? '');
    if (layoutKey !== key) {
        if (layout.contains(contextTrigger) || find('layout-tools').contains(contextTrigger)) closeItemActions();
        layoutExpansionRun++;
        layoutKey = key;
        if (!layoutExpansionByScope.has(key)) layoutExpansionByScope.set(key, new Set());
        layoutExpanded = layoutExpansionByScope.get(key);
        layoutCards.clear();
        projectDraftLayout();
        layoutHeading.textContent = 'Layout';
        layout.replaceChildren(globalRoot ? globalLayout(globalRoot) : pageLayout());
        {
            const tools = find('layout-tools');
            tools.replaceChildren();
            const state = element('span', layoutDraftVisible && layoutDraft ? 'Draft preview · ' + layoutDraft.label +
                (layoutDraftChildren.size || draftFooterPositions.size ? '' : ' · No layout change shown here') :
                'Accepted configuration', 'inspector-muted');
            tools.append(state);
            const disclosure = element('div', undefined, 'inspector-layout-disclosure');
            disclosure.setAttribute('role', 'group');
            disclosure.setAttribute('aria-label', 'Layout disclosure');
            const expandAll = navigationButton('Expand all', () => setLayoutDisclosure(true));
            const collapseAll = navigationButton('Collapse all', () => setLayoutDisclosure(false));
            expandAll.disabled = collapseAll.disabled = !layout.querySelector('[data-layout-group]');
            disclosure.append(expandAll, collapseAll);
            tools.append(disclosure);
            if (layoutDraft) {
                tools.append(navigationButton(layoutDraftVisible ? 'Show accepted layout' : 'Preview draft', () => {
                    layoutDraftVisible = !layoutDraftVisible;
                    projectDraftFooter();
                    layoutKey = undefined;
                    ensureLayout(entries.get(selection));
                    if (isFooterMove(layoutDraft)) {
                        renderProperties(entries.get(selection));
                        filterProperties();
                    }
                    editor.update?.();
                    layoutHeading.focus();
                }));
            }
            if (pageKey) {
                const columns = entries.get(pageKey).children.filter(child => isColumn(child.node));
                if (columns.length > 1 || layoutFocus) {
                    const shortcuts = element('div', undefined, 'inspector-column-shortcuts');
                    shortcuts.setAttribute('aria-label', 'Column view');
                    shortcuts.setAttribute('role', 'group');
                    const all = navigationButton('All columns', () => focusLayout());
                    all.setAttribute('aria-pressed', String(!layoutFocus));
                    shortcuts.append(all);
                    for (const column of columns) {
                        const title = column.node.label.split(' · ')[0];
                        const command = navigationButton(title, () => focusLayout(column.key));
                        command.setAttribute('aria-label', 'Focus ' + column.node.label);
                        command.setAttribute('aria-pressed', String(layoutFocus === column.key));
                        command.disabled = Boolean(layoutDraftVisible && layoutDraft);
                        shortcuts.append(command);
                    }
                    tools.append(shortcuts);
                }
            }
            const pageEntry = entries.get(pageKey);
            const columns = layout.querySelector('[data-editor-columns]');
            if (columns) {
                const reset = navigationButton('Reset column widths', () => {
                    delete editorColumnWeights[columns.childElementCount];
                    saveEditorColumnWidths();
                    syncEditorColumnWidths(columns);
                    reset.focus({ preventScroll: true });
                });
                reset.dataset.resetColumnWidths = '';
                reset.title = 'Restore equal editor column widths';
                tools.append(reset);
            }
            const add = pageEntry && editor.control(pageKey, 'Add column', 'add-column', element, pageEntry.node.label);
            if (add && !(layoutDraftVisible && layoutDraft)) tools.append(add);
            tools.hidden = false;
            if (columns) syncEditorColumnWidths(columns);
        }
    }
    // When the tree selects a nested widget, open just its layout ancestors.
    const parents = [];
    for (let parent = reveal ? entry?.parent : null; parent; parent = parent.parent) parents.unshift(parent);
    for (const parent of parents) {
        const card = layoutCards.get(parent.key);
        const details = card?.parentElement?.nextElementSibling;
        if (details?.matches('details[data-layout-group]')) {
            details.open = true;
            populateContainer(details);
        }
    }
    updateCards();
    if (reveal) revealInPane(layout, layoutCards.get(selection));
}

function setLayoutDisclosure(open) {
    const run = ++layoutExpansionRun;
    const selector = 'details[data-layout-group]';
    const branches = [...layout.querySelectorAll(selector)];
    if (!open) {
        // Keep other focused views intact. Some descendants may already be
        // detached because their parent was closed individually.
        layoutExpanded.clear();
        for (const branch of branches) branch.open = false;
        return;
    }
    const queued = new Set(branches);
    const expand = () => {
        if (run !== layoutExpansionRun) return;
        for (let count = 0; count < 8 && branches.length; count++) {
            const branch = branches.shift();
            if (!layout.contains(branch)) continue;
            branch.open = true;
            populateContainer(branch);
            for (const child of branch.querySelectorAll(selector)) {
                if (!queued.has(child)) {
                    queued.add(child);
                    branches.push(child);
                }
            }
        }
        if (branches.length) requestAnimationFrame(expand);
    };
    expand();
}

function focusLayout(key) {
    if (layoutFocus === key) return;
    layoutFocus = key;
    ensureLayout(entries.get(selection));
    const active = find('layout-tools').querySelector('.inspector-column-shortcuts [aria-pressed="true"]:not(:disabled)');
    (active ?? layoutHeading).focus({ preventScroll: true });
    layout.scrollTop = 0;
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
    if (details.childElementCount === 1) details.append(layoutWidgets(layoutChildren(entry), entry, entry.node.type));
}

layout?.addEventListener('toggle', event => {
    const details = event.target;
    if (!layout.contains(details) || !details.matches('details[data-layout-group]')) return;
    if (details.open) {
        populateContainer(details);
        updateCards();
        editor.update?.();
    } else if (entries.has(details.dataset.layoutGroup)) {
        layoutExpanded.delete(details.dataset.layoutGroup);
        for (const card of details.querySelectorAll('[data-layout-key]')) layoutCards.delete(card.dataset.layoutKey);
        details.querySelector('.inspector-cards')?.remove();
    }
}, true);

layout?.addEventListener('click', event => {
    const card = event.target.closest('[data-layout-key]');
    if (card) selectEntry(card.dataset.layoutKey, 'layout');
});

function renderSelection() {
    const entry = entries.get(selection);
    if (settingsFilterKey !== entry?.key) {
        settingsFilterKey = entry?.key;
        find('property-search').value = '';
    }
    renderProperties(entry);
    find('property-search').closest('.inspector-property-search').hidden = !properties.querySelector('.inspector-property');
    filterProperties();
    ensureLayout(entry);
    renderManagement();
    renderNavigationActions();
    editor.update?.();
}

function filterProperties() {
    const query = find('property-search').value.trim().toLowerCase();
    const rows = [...properties.querySelectorAll('.inspector-property')].filter(row => !row.closest('[data-collection-filtered]'));
    let matches = 0;
    for (const row of rows) {
        const match = !query || row.firstElementChild?.textContent.toLowerCase().includes(query);
        row.hidden = !match;
        if (match) matches++;
    }
    find('property-search-empty').hidden = !query || matches > 0;
    for (const group of properties.querySelectorAll('.inspector-settings-group')) {
        if (group.closest('[data-collection-filtered]')) continue;
        group.hidden = Boolean(query) && !group.querySelector('.inspector-property:not([hidden])');
    }
    for (const more of properties.querySelectorAll('.inspector-more-settings')) {
        if (query && more.querySelector('.inspector-property:not([hidden])')) {
            more.dataset.searchWasOpen ??= String(more.open);
            more.open = true;
        } else if (more.dataset.searchWasOpen !== undefined) {
            more.open = more.dataset.searchWasOpen === 'true';
            delete more.dataset.searchWasOpen;
        }
    }
}

find('property-search')?.addEventListener('input', filterProperties);

properties.addEventListener('focusin', event => {
    lastCollectionKey = event.target.closest('[data-collection-key]')?.dataset.collectionKey;
});

function showContextPanel() {
    settingsReturn = undefined;
    selectPanel('structure');
    properties.parentElement.scrollTop = 0;
}

panelSwitch.addEventListener('click', event => {
    const button = event.target.closest('[data-panel-target]');
    if (!button) return;
    selectPanel(button.dataset.panelTarget);
});

for (const [name, modify] of [
    ['expand-tree', () => { for (const entry of entries.values()) if (entry.children.length) expanded.add(entry.key); }],
    ['collapse-tree', () => { for (const entry of entries.values()) expanded.delete(entry.key); }],
]) {
    find(name).addEventListener('click', () => {
        modify();
        renderTree();
        revealInPane(outline, outline.querySelector('[aria-selected="true"] > .inspector-tree-line'));
    });
}

if (editing) {
    const itemActions = find('item-actions');
    itemActions.addEventListener('beforetoggle', event => {
        if (event.newState === 'closed') contextTrigger?.setAttribute('aria-expanded', 'false');
    });
    itemActions.addEventListener('click', event => {
        const action = event.target.closest('button[data-editor-action]');
        if (!action) return;
        const dialog = root.querySelector('dialog[open]');
        const trigger = contextTrigger;
        closeItemActions(!dialog);
        if (dialog) dialog.addEventListener('close', () => {
            if (trigger?.isConnected && trigger.getClientRects().length) trigger.focus({ preventScroll: true });
            else heading.focus({ preventScroll: true });
        }, { once: true });
    });
    itemActions.addEventListener('change', event => {
        if (event.target.matches('select[data-editor-action]')) closeItemActions(true);
    });
    itemActions.addEventListener('keydown', event => {
        if (event.key !== 'Escape') return;
        event.preventDefault();
        closeItemActions(true);
    });
    window.addEventListener('resize', () => {
        if (itemActions.matches(':popover-open')) positionItemActions(itemActions, contextTrigger);
    });
    root.addEventListener('scroll', event => {
        if (itemActions.matches(':popover-open') && event.target.contains(contextTrigger)) {
            positionItemActions(itemActions, contextTrigger);
        }
    }, true);
    document.addEventListener('click', event => {
        for (const menu of root.querySelectorAll('.inspector-management[open]')) {
            if (!menu.contains(event.target)) menu.open = false;
        }
    });
    root.addEventListener('keydown', event => {
        const menu = event.target.closest('.inspector-management[open]');
        if (event.key === 'Escape' && menu) {
            event.preventDefault();
            menu.open = false;
            menu.querySelector('summary').focus();
        }
    });
}
if (editing) {
    window.addEventListener('beforeunload', event => {
        if (editor.blocksRefresh()) {
            event.preventDefault();
            event.returnValue = '';
        }
    });
}

const sizing = find('sizing');
const dividers = [...workspace.querySelectorAll('[data-inspector-divider]')];
const pane = name => workspace.querySelector('[data-panel-name="' + name + '"]');
const sideButtons = [...root.querySelectorAll('[data-inspector-side]')];
const paneLimits = { structure: [192, 440], properties: [250, 640] };
// Reader preferences must not alter a writer's existing workspace settings.
const panePreference = editing ? 'glance.config-editor.panel-widths' : 'glance.config-inspector.panel-widths';
const collapsedPanes = new Set();
let preferredWidths = {};
{
    try {
        const prefs = JSON.parse(localStorage.getItem(panePreference));
        for (const [key, [min, max]] of Object.entries(paneLimits)) {
            if (Number.isSafeInteger(prefs?.[key])) preferredWidths[key] = Math.max(min, Math.min(max, prefs[key]));
        }
        for (const name of ['structure', 'layout', 'properties']) {
            if (Array.isArray(prefs?.collapsed) && prefs.collapsed.includes(name)) collapsedPanes.add(name);
        }
        if (collapsedPanes.size === 3) collapsedPanes.delete('layout');
        if (Array.from(sizing.options).some(option => option.value === prefs?.sizing)) {
            sizing.value = prefs.sizing;
            workspace.dataset.sizing = prefs.sizing;
        }
    } catch {
        // Storage can be disabled. The workspace still supports resizing.
    }
}

function rememberPanePreferences() {
    try {
        localStorage.setItem(panePreference, JSON.stringify({ ...preferredWidths, sizing: sizing.value, collapsed: [...collapsedPanes] }));
    } catch {
        // This preference is optional.
    }
}

// Stored desktop preferences are independent of temporary layout availability.
function availablePanes() {
    return ['structure', 'layout', 'properties'].filter(name =>
        name !== 'layout' || !workspace.hasAttribute('data-layout-unavailable'));
}

function visiblePanes() {
    const available = availablePanes();
    const visible = available.filter(name => !collapsedPanes.has(name));
    // Global settings have no layout. Keep them reachable without losing the
    // user's page-layout preference when returning to a dashboard.
    return visible.length ? visible : available;
}

function layoutHasSidePanes() {
    return wideEditor.matches && visiblePanes().length > 1;
}

function syncSidePanes() {
    const available = availablePanes();
    const visible = visiblePanes();
    for (const button of sideButtons) {
        const name = button.dataset.inspectorSide;
        workspace.toggleAttribute('data-' + name + '-collapsed', !visible.includes(name));
        button.disabled = !available.includes(name) || visible.length === 1 && visible.includes(name);
        button.setAttribute('aria-pressed', String(visible.includes(name)));
    }
    workspace.toggleAttribute('data-layout-only', wideEditor.matches && visible.length === 1 && visible.includes('layout'));
    workspace.toggleAttribute('data-settings-only', wideEditor.matches && visible.length === 1 && visible.includes('properties'));
    workspace.toggleAttribute('data-single-pane', visible.length === 1);
}

function toggleSidePane(name) {
    const available = availablePanes();
    const visible = visiblePanes();
    if (!available.includes(name) || visible.length === 1 && visible.includes(name)) return;
    // Materialize any temporary fallback only when the user changes it.
    for (const item of available) {
        if (visible.includes(item)) collapsedPanes.delete(item);
        else collapsedPanes.add(item);
    }
    if (collapsedPanes.has(name)) collapsedPanes.delete(name);
    else collapsedPanes.add(name);
    closeItemActions();
    syncSidePanes();
    applyPreferredWidths();
    if (name === 'structure' && visiblePanes().includes(name)) revealStructureSelection();
    if (name === 'layout' && visiblePanes().includes(name)) {
        ensureLayout(entries.get(selection));
        revealInPane(layout, layoutCards.get(selection));
    }
    rememberPanePreferences();
}

for (const button of sideButtons) button.addEventListener('click', () => toggleSidePane(button.dataset.inspectorSide));

function dividerBounds(divider) {
    const name = divider.dataset.inspectorDivider;
    const other = visiblePanes().includes('layout') ? pane(name === 'structure' ? 'properties' : 'structure').offsetWidth : 0;
    const gap = dividers.reduce((total, item) => total + item.offsetWidth, 0);
    const [min, limit] = paneLimits[name];
    return [min, Math.max(min, Math.min(limit, workspace.clientWidth - other - gap - 340))];
}

function syncDividerValues() {
    if (!layoutHasSidePanes()) return;
    for (const divider of dividers) {
        if (!divider.offsetWidth) continue;
        const [min, max] = dividerBounds(divider);
        divider.setAttribute('aria-valuemin', min);
        divider.setAttribute('aria-valuemax', max);
        divider.setAttribute('aria-valuenow', pane(divider.dataset.inspectorDivider).offsetWidth);
    }
}

function setPaneWidth(divider, width, remember = false) {
    const [min, max] = dividerBounds(divider);
    const value = Math.round(Math.min(max, Math.max(min, width)));
    const name = divider.dataset.inspectorDivider;
    workspace.style.setProperty('--editor-' + name, value + 'px');
    if (remember) {
        preferredWidths[name] = value;
        rememberPanePreferences();
    }
    syncDividerValues();
}

for (const divider of dividers) {
    const name = divider.dataset.inspectorDivider;
    const direction = name === 'structure' ? 1 : -1;
    let drag;
    divider.addEventListener('pointerdown', event => {
        if (event.button !== 0) return;
        drag = { x: event.clientX, width: pane(name).offsetWidth };
        divider.setPointerCapture(event.pointerId);
        divider.focus({ preventScroll: true });
        event.preventDefault();
    });
    divider.addEventListener('pointermove', event => {
        if (drag) setPaneWidth(divider, drag.width + (event.clientX - drag.x) * direction);
    });
    divider.addEventListener('lostpointercapture', () => {
        if (drag) setPaneWidth(divider, pane(name).offsetWidth, true);
        drag = undefined;
    });
    divider.addEventListener('keydown', event => {
        const width = pane(name).offsetWidth;
        const [min, max] = dividerBounds(divider);
        const offsets = { ArrowLeft: width - 16 * direction, ArrowRight: width + 16 * direction, Home: min, End: max };
        if (!Object.hasOwn(offsets, event.key)) return;
        event.preventDefault();
        setPaneWidth(divider, offsets[event.key], true);
    });
}

function applyPreferredWidths() {
    for (const { dataset } of dividers) workspace.style.removeProperty('--editor-' + dataset.inspectorDivider);
    if (!layoutHasSidePanes()) return;
    for (const divider of dividers) {
        const name = divider.dataset.inspectorDivider;
        if (divider.offsetWidth && preferredWidths[name]) setPaneWidth(divider, preferredWidths[name]);
    }
    syncDividerValues();
}

sizing?.addEventListener('change', event => {
    workspace.dataset.sizing = event.target.value;
    preferredWidths = {};
    applyPreferredWidths();
    rememberPanePreferences();
});
{
    syncSidePanes();
    let previousWidth;
    new ResizeObserver(() => {
        if (workspace.clientWidth === previousWidth) return;
        previousWidth = workspace.clientWidth;
        applyPreferredWidths();
    }).observe(workspace);
}
narrow.addEventListener('change', () => {
    selectPanel(workspace.dataset.panel);
});
wideEditor.addEventListener('change', () => {
    syncSidePanes();
    applyPreferredWidths();
    selectPanel(workspace.dataset.panel);
});
function rememberPage() {
    const selectedDashboard = view.dashboards[Number(dashboard.value)];
    const selectedPage = page.value === '' ? undefined : view.pages[Number(page.value)];
    if (selectedDashboard && selectedPage) pageByDashboard.set(selectedDashboard.label, selectedPage.label);
}

function rememberedPage() {
    const selectedDashboard = view.dashboards[Number(dashboard.value)];
    if (!selectedDashboard) return undefined;
    const label = pageByDashboard.get(selectedDashboard.label);
    const matches = selectedDashboard.pages.filter(index => view.pages[index].label === label);
    return matches.length === 1 ? String(matches[0]) : undefined;
}

dashboard.addEventListener('change', () => {
    selection = undefined;
    showDashboard(rememberedPage());
    showContextPanel();
});
page.addEventListener('change', () => {
    rememberPage();
    selection = undefined;
    rebuildPage();
    showContextPanel();
});

function showSnapshot(result, preserveRevision) {
    const sameRevision = Boolean(revision) && revision === result.revision;
    const applied = Boolean(revision) && preserveRevision === result.revision;
    const preserve = sameRevision || applied;
    const keepSelection = preserve && editing ? entryIdentity(entries.get(selection)) : undefined;
    const previousDashboard = preserve ? dashboard.value : initialLocation.get('dashboard') ?? '0';
    const previousPage = preserve ? page.value : initialLocation.get('page') ?? '';
    const previousDashboardLabel = view?.dashboards[Number(previousDashboard)]?.label;
    const previousPageLabel = previousPage === '' ? undefined : view?.pages[Number(previousPage)]?.label;
    if (!preserve) {
        selection = undefined;
        expanded.clear();
        layoutExpansionByScope.clear();
        pageByDashboard.clear();
        openSettings.clear();
        collectionDisclosure.clear();
        collectionFilters.clear();
        lastCollectionKey = undefined;
    }
    revision = result.revision;
    view = result.snapshot;
    sources = new Map(view.sources.map(item => [item.id, item]));
    sourceUses = new Map();
    for (const item of view.sources) {
        if (item.definition) sourceUses.set(item.definition, (sourceUses.get(item.definition) ?? 0) + 1);
    }
    const choices = view.dashboards.map((entry, i) => option(entry.label, i));
    choices.unshift(option('Global', globalChoice));
    dashboard.replaceChildren(...choices);
    dashboard.value = previousDashboard;
    let preferred = previousPage;
    if (applied && editing && previousDashboard !== globalChoice) {
        const matches = view.dashboards.map((entry, i) => entry.label === previousDashboardLabel ? i : -1).filter(i => i >= 0);
        if (matches.length === 1) dashboard.value = String(matches[0]);
        const pages = view.dashboards[Number(dashboard.value)]?.pages ?? [];
        const matchesPage = pages.filter(i => view.pages[i].label === previousPageLabel);
        if (matchesPage.length === 1) preferred = String(matchesPage[0]);
    }
    if (dashboard.selectedIndex === -1) dashboard.value = choices.length ? globalChoice : '';
    showDashboard(preferred, keepSelection);
    rememberPage();
    content.hidden = false;
    return keepSelection;
}

function clearSnapshot() {
    const focusedInContent = content.contains(document.activeElement);
    content.hidden = true;
    view = revision = selection = treeFocus = pageKey = layoutKey = undefined;
    entries.clear();
    sources.clear();
    sourceUses.clear();
    expanded.clear();
    layoutExpansionByScope.clear();
    layoutCards.clear();
    for (const element of [dashboard, page, outline, layout, properties]) element?.replaceChildren();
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

async function loadSnapshot({ preserveRevision, preserveCollectionCoordinates, message } = {}) {
    const sequence = ++requestSequence;
    editor.reset(false, true);
    closeItemActions();
    refresh.disabled = true;
    status.textContent = editing ? 'Refreshing configuration and verifying editing access…' : 'Loading configuration snapshot…';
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
        const keepSelection = showSnapshot(result, preserveRevision);
        const fallbackSelection = selection;
        const scope = [dashboard.value, page.value];
        const loadedStatus = message || (result.rejected
            ? 'The latest reload was rejected. Showing the last accepted configuration.'
            : root.dataset.configEditor ? '' : 'Read-only snapshot of the accepted configuration.');
        if (loadedStatus) status.textContent = loadedStatus;
        await editor.snapshot(result);
        if (sequence !== requestSequence) return;
        status.textContent = loadedStatus;
        // Collection entries are synthesized from scoped capabilities, which
        // are not available during the initial snapshot rebuild. Recover the
        // full identity only after those entries have been reconstructed.
        if (sequence === requestSequence && keepSelection?.some(entry => entry.syntheticCollection) &&
            editor.contextVerified() && selection === fallbackSelection &&
            dashboard.value === scope[0] && page.value === scope[1]) {
            selection = recoverSelection(keepSelection, preserveCollectionCoordinates === true &&
                preserveRevision === result.revision) ?? selection;
            treeFocus = selection;
            for (let ancestor = entries.get(selection)?.parent; ancestor; ancestor = ancestor.parent) expanded.add(ancestor.key);
            renderTree();
            renderSelection();
        }
    } catch {
        if (sequence !== requestSequence) return;
        clearSnapshot();
        status.textContent = 'Unable to load the configuration snapshot.';
    } finally {
        if (sequence === requestSequence) {
            editor.finishRefresh();
            refresh.disabled = editor.blocksRefresh();
        }
    }
}

refresh.addEventListener('click', loadSnapshot);
window.addEventListener('pageshow', event => {
    if (event.persisted && !editor.blocksRefresh()) loadSnapshot();
});
loadSnapshot();
