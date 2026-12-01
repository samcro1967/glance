import { collectionItemName, createInspectorEditor, globalSettingSection, isStructuralField, settingsCollections, settingsGroups } from './config-inspector-editor.js';

const root = document.querySelector('[data-config-inspector]');
const find = name => root.querySelector('[data-inspector-' + name + ']');
const status = find('status');
const content = find('content');
const refresh = find('refresh');
const dashboard = find('dashboard');
const page = find('page');
const dashboardMenu = find('dashboard-menu');
const pageMenu = find('page-menu');
const editing = Boolean(root.dataset.configEditor);
const globalChoice = 'global';
const pageByDashboard = new Map();
const openSettings = new Set();
const collectionDisclosure = new Map();
const collectionFilters = new Map();
const outline = find('outline');
const layout = find('layout');
const layoutHeading = document.getElementById('inspector-layout-title');
const referencePanelLabels = new Map([
    ['sources', 'Includes'],
    ['diagnostics', 'Diagnostics'],
    ['schema', 'Widget reference'],
]);
const properties = find('properties');
const workspace = find('workspace');
const panelSwitch = workspace.parentElement.querySelector('.inspector-panel-switch');
const heading = document.getElementById('inspector-selection');
const narrow = matchMedia(editing ? '(max-width: 739px)' : '(max-width: 900px)');
const wideEditor = matchMedia('(min-width: 1100px)');
const layoutSwitch = panelSwitch.querySelector('[data-panel-target="layout"]');
const initialLocation = new URLSearchParams(location.search);
let view, revision, selection, treeFocus, pageKey, layoutKey, lastCollectionKey;
let layoutFocus;
let layoutRevealSelection;
let layoutPanelBeforeMaximize;
let settingsReturn;
let settingsFilterKey;
let layoutExpansionRun = 0;
let contextTrigger;
let layoutDraft, layoutDraftVisible = true;
let layoutDraftChildren = new Map();
let entries = new Map();
let requestedFile;
const openFiles = new Set();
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
        layoutKey = undefined;
        renderTree();
        renderSelection();
    },
    draftChanged: change => {
        if (change && !draftOrigins.has(change)) draftOrigins.set(change, entries.get(change.key));
        layoutDraft = change && { ...change, origin: draftOrigins.get(change) };
        layoutDraftVisible = Boolean(change);
        // Show the whole page while staging so movement and removal cannot hide a destination.
        if (change) layoutFocus = undefined;
        layoutKey = undefined;
        ensureLayout(entries.get(selection));
    },
    describeSelection: describeReviewSelection,
    describeDestination: (coordinate, pageIndex) => {
        const parts = coordinate.split(' / ');
        if (/^Page \d+$/.test(parts[0])) pageIndex = Number(parts.shift().slice(5)) - 1;
        let node = view.pages[pageIndex];
        if (!node) return;
        const dashboards = view.dashboards.filter(item => item.pages.includes(pageIndex)).map(item => item.label);
        const trail = [dashboards.join(', '), node.label].filter(Boolean);
        for (const part of parts) {
            const column = /^Column (\d+)$/.exec(part);
            const member = /^(\S+) (\d+)$/.exec(part);
            const children = projectedChildren(node);
            if (column) node = children.filter(isColumn)[Number(column[1]) - 1];
            else if (part === 'Head widgets' || part === 'Bottom widgets') node = children.find(child => child.label === part);
            else if (member) {
                node = children[Number(member[2]) - 1];
                if (node?.type !== member[1].toLowerCase()) return;
            } else return;
            if (!node) {
                // An omitted region can still have a verified insertion point.
                if (part === parts.at(-1) && /^(Head|Bottom) widgets$/.test(part)) trail.push(part);
                else return;
            } else trail.push(node.label);
        }
        return trail.join(' / ');
    },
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
    selectionLabel: field => field.dashboard === undefined ? heading.textContent :
        view.dashboards[field.dashboard].label + ' · ' + heading.textContent,
});

function selectPanel(panel) {
    if (panel === 'layout' && layoutSwitch.hidden) panel = 'structure';
    if (editing && (panel === 'layout' || panel === 'structure')) workspace.dataset.navigator = panel;
    workspace.dataset.panel = panel;
    const current = editing && !narrow.matches ? workspace.dataset.navigator ?? 'structure' : panel;
    for (const button of panelSwitch.querySelectorAll('[data-panel-target]')) {
        button.setAttribute('aria-pressed', String(button.dataset.panelTarget === current));
    }
    ensureLayout(entries.get(selection));
    editor.update?.();
}

function maximizeLayout(active) {
    const button = find('maximize');
    if (active) layoutPanelBeforeMaximize = workspace.dataset.panel;
    workspace.toggleAttribute('data-layout-maximized', active);
    button.setAttribute('aria-pressed', String(active));
    button.textContent = active ? 'Restore workspace' : 'Maximize layout';
    syncSidePanes();
    applyPreferredWidths();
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
    if (!editing || inGlobal) {
        const globals = [...view.global, ...globalTools];
        globals.forEach((node, index) => {
            if (!editing || node.kind !== 'diagnostics' && node.kind !== 'schema') {
                indexEntry(editing && node.kind === 'sources' ? { ...node, label: 'Files & includes' } : node, 'global.' + index);
            }
        });
        if (editing) {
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
    if (editing) syncGlobalSections();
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

function recoverSelection(path) {
    let parent;
    for (const previous of path) {
        const candidates = parent?.children ?? [...entries.values()].filter(entry => !entry.parent);
        const matches = candidates.filter(entry => sameEntry(entry, previous));
        const next = matches.length === 1 ? matches[0] :
            matches.find(entry => entry.key === previous.key);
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
    if (editing && isColumn(node)) return '▥';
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

function displayLabel(entry) {
    if (!editing || entry.node.type !== 'group' || entry.node.label.toLowerCase() !== 'group') return entry.node.label;
    const members = layoutChildren(entry).slice(0, 2).map(child => child.node.label);
    return members.length ? 'Group · ' + members.join(', ') : 'Group';
}

let treeMatches;
const treeSearch = find('tree-search');

function appendTreeBranch(container, entry, level) {
    if (treeMatches && !treeMatches.has(entry.key)) return;
    const children = treeMatches ? entry.children.filter(child => treeMatches.has(child.key)) : entry.children;
    const row = element('div', undefined, 'inspector-tree-row');
    row.dataset.treeKey = entry.key;
    if (entry.node.type) row.dataset.widgetType = entry.node.type;
    row.setAttribute('role', 'treeitem');
    row.setAttribute('aria-level', level);
    row.setAttribute('aria-label', displayLabel(entry) + (entry.node.type && entry.node.type !== displayLabel(entry) ? ', ' + entry.node.type : ''));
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
    const icon = element('span', treeIcon(entry), 'inspector-icon');
    icon.setAttribute('aria-hidden', 'true');
    const line = element('div', undefined, 'inspector-tree-line');
    const label = element('span', undefined, 'inspector-tree-label');
    label.title = displayLabel(entry);
    if (editing) {
        icon.classList.add('inspector-tree-symbol');
        label.append(icon, element('span', displayLabel(entry), 'inspector-tree-text'));
    } else label.textContent = displayLabel(entry);
    line.append(toggle);
    if (!editing) line.append(icon);
    line.append(label);
    if (!editing && entry.node.type && entry.node.type !== entry.node.label) {
        line.append(document.createTextNode(' '), element('small', entry.node.type, 'inspector-tree-type'));
    }
    if (editing) {
        const fields = editor.alternateFields(entry.key);
        const append = fields.find(field => field.property === 'append-widget');
        if (append) {
            const button = editor.control(entry.key, actionLabel(append, entry), append.property, element, entry.node.label, true);
            if (button) {
                button.classList.add('inspector-tree-add');
                line.append(button);
            }
        }
        if (structuralItem(entry) || fields.some(field => field.property.endsWith('.append-collection'))) {
            line.append(contextButton(entry));
        }
    }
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
    if (editing) syncGlobalSections();
    const query = treeSearch?.value.trim().toLowerCase();
    treeMatches = query ? new Set() : undefined;
    if (query) {
        for (const entry of entries.values()) {
            if (![entry.node.label, entry.node.type].some(value => value?.toLowerCase().includes(query))) continue;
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
    const title = element('div', 'Global configuration', 'inspector-tree-heading');
    title.setAttribute('aria-hidden', 'true');
    if (!editing) global.append(title);
    for (const entry of entries.values()) {
        if (!entry.parent && entry.key.startsWith('global.')) appendTreeBranch(global, entry, 1);
    }
    if (global.children.length > (editing ? 0 : 1)) tree.append(global);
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
        if (!editing && selection?.startsWith(entry.key + '.')) {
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
    const entry = entries.get(key);
    if (layoutFocus && key !== layoutFocus && !key.startsWith(layoutFocus + '.')) {
        layoutFocus = undefined;
    }
    selection = key;
    treeFocus = key;
    if (editing) layoutRevealSelection = key;
    if (origin === 'layout') {
        for (let parent = entries.get(key).parent; parent; parent = parent.parent) expanded.add(parent.key);
        renderTree();
        const current = outline.querySelector('[tabindex="0"] > .inspector-tree-line');
        if (editing) revealInPane(outline, current);
        else current?.scrollIntoView({ block: 'nearest' });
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
    if (editing && narrow.matches) {
        if (workspace.dataset.panel !== 'properties') {
            const panel = workspace.dataset.panel === 'layout' ? 'layout' : 'structure';
            const scroller = panel === 'layout' ? layout : outline;
            settingsReturn = { panel, key, scroll: scroller.scrollTop };
        }
        selectPanel('properties');
        heading.focus({ preventScroll: true });
        heading.scrollIntoView({ block: 'nearest' });
    } else if (!editing && narrow.matches && referencePanelLabels.has(entry.node.kind)) {
        selectPanel('layout');
        layoutHeading.focus();
    } else if (editing) {
        properties.parentElement.scrollTop = 0;
    }
}

function revealInPane(pane, item) {
    if (!item || !pane.clientHeight || pane.scrollHeight <= pane.clientHeight) return;
    const bounds = pane.getBoundingClientRect();
    const target = item.getBoundingClientRect();
    if (target.top < bounds.top) pane.scrollTop += target.top - bounds.top - 5;
    else if (target.bottom > bounds.bottom) pane.scrollTop += target.bottom - bounds.bottom + 5;
}

treeSearch?.addEventListener('input', () => renderTree());

outline.addEventListener('click', event => {
    if (event.target.closest('.inspector-tree-add, .inspector-context-trigger')) return;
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
    return occurrence.name + ' · Line ' + source.line + (reuse > 1 ? ' · Shared by ' + reuse + ' references' : '');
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
    return name.split('.').map(part => {
        const label = part.replaceAll('-', ' ').replace(/\[(\d+)\]/g, ' $1').replace(/\burl\b/g, 'URL');
        return label.charAt(0).toUpperCase() + label.slice(1);
    }).join(' · ');
}

function renderProperties(entry) {
    heading.textContent = entry ? displayLabel(entry) : 'Selection';
    properties.replaceChildren();
    if (editing) {
        const context = find('selection-context');
        const trail = [];
        for (let parent = entry?.parent; parent; parent = parent.parent) {
            const target = parent;
            trail.unshift(navigationButton(parent.node.label, () => selectEntry(target.key, 'layout')));
        }
        if (!trail.length && dashboard.value === globalChoice) trail.push('Global settings');
        if (entry?.node.type && entry.node.type !== entry.node.label) trail.push(fieldLabel(entry.node.type));
        context.replaceChildren();
        trail.forEach((item, index) => {
            if (index) context.append(document.createTextNode(' / '));
            context.append(item);
        });
        context.hidden = !trail.length;
    }
    if (!entry) return;
    const { node } = entry;
    const projectedFields = node.fields ?? [];
    delete properties.dataset.scalarGlobal;
    if (!editing) {
        const kind = isColumn(node) ? 'Column' : kindLabels[node.kind];
        const inspection = element('div');
        inspection.append(element('p', node.type ? kind + ' · ' + node.type : kind, 'inspector-muted'));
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
        if (node.source || node.reason) property(summary, 'Source', locationLabel(node.source), node.reason);
        if (node.kind === 'diagnostics') property(summary, 'Messages', String(view.diagnostics?.length ?? 0));
        if (node.kind === 'schema') property(summary, 'Widget types', String(view.schema.length));
        if (summary.childElementCount) inspection.append(summary);
        if (projectedFields.length) {
            const fields = element('dl', undefined, 'inspector-fields');
            for (const field of projectedFields) {
                const state = fieldState(field);
                const value = field.value === '' ? 'Empty string' : field.value ?? state;
                const notes = [field.value === undefined ? '' : state, field.effective === undefined ? '' : 'Effective: ' + field.effective];
                if (field.origin && field.origin !== 'Built-in widget default') notes.push(field.origin);
                if (field.source) notes.push(locationLabel(field.source));
                property(fields, fieldLabel(field.name), value, notes.filter(Boolean).join(' · '));
            }
            inspection.append(fields);
        }
        properties.append(inspection);
        return;
    }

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
        properties.append(fileBrowser());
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
    const eligible = editor.alternateFields(controlKey).filter(field => entry.settingPrefix ?
        field.property.startsWith(entry.settingPrefix) : !sectionIndex || !globalSettingSection(field.property));
    const fileActions = eligible.filter(field => field.property.endsWith('-include') &&
        !(node.kind === 'page' && isPageManagement(field)));
    const actions = eligible.filter(field => isStructuralField(field) && !field.property.endsWith('-include') &&
        (!field.property.includes('.') || field.property.endsWith('.add-named-entry') && sectionIndex ||
            field.property.endsWith('.remove-named-entry') && entry.settingPrefix ||
            field.property === 'theme.remove-page-theme') &&
        field.property !== 'add-widget-after' && !(entry.node.kind === 'page' && isPageManagement(field)));
    const toolbar = element('div', undefined, 'inspector-edit-property inspector-selection-actions');
    toolbar.setAttribute('role', 'group');
    toolbar.setAttribute('aria-label', 'Actions for ' + node.label);
    for (const field of actions) {
        const control = editor.control(controlKey, actionLabel(field, entry), field.property, element, node.label, false);
        if (/^remove-|\.remove-/.test(field.property)) control.classList.add('inspector-destructive');
        if (field.property === 'append-widget') control.classList.add('inspector-add-action');
        toolbar.append(control);
    }
    if (toolbar.childElementCount) properties.append(toolbar);
    if (sectionIndex) renderSectionIndex(entry, node.scope === 'widget-defaults' ? 'Find widget defaults' : 'Find a theme preset');
    if (pageTheme) properties.append(element('p', 'Unset settings inherit the active theme.', 'inspector-muted'));
    if (node.scope === 'server-summary') properties.append(element('p',
        'Server and authentication settings are managed outside the editor.', 'inspector-muted'));
    if (footerSide || node.scope === 'footer') renderSectionIndex(entry, 'Find a footer item');

    const templates = eligible.filter(field => field.kind === 'template');
    const settings = eligible.filter(field => !actions.includes(field) && field.kind !== 'template' && !field.property.endsWith('-include') &&
        (!isStructuralField(field) || field.property.includes('.')));
    const display = settingsCollections(settings);
    const visible = display.fields.filter(field => isStructuralField(field) || field.state !== 'default' ||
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
    const pageSource = ['page', 'widget', 'micro'].includes(node.kind) && file?.name;
    if (!pageSource && file?.name) properties.append(element('p', locationLabel(node.source), 'inspector-object-source'));
    if (fileActions.length || templates.length || pageSource) {
        const section = element('section', undefined, 'inspector-settings-group inspector-file-section inspector-source-block');
        section.append(element('h4', 'File location'));
        if (pageSource) {
            section.append(navigationButton(file.name, () => openSourceFile(file)));
            if (node.source.line > 0) section.append(element('small', 'Line ' + node.source.line));
        }
        for (const id of new Set(node.templateIncludes ?? [])) {
            const templateSource = sources.get(id);
            if (templateSource?.name) {
                const uses = sourceUses.get(templateSource.definition) ?? 1;
                section.append(navigationButton(templateSource.name + ' · ' + uses + (uses === 1 ? ' use' : ' uses'),
                    () => openSourceFile(templateSource)));
            }
        }
        const targets = new Map();
        for (const field of fileActions) {
            const target = field.property.includes('.') ? field.property.split('.')[0] : '';
            if (!targets.has(target)) targets.set(target, []);
            targets.get(target).push(field);
        }
        const detail = element('details', undefined, 'inspector-source-actions');
        if (targets.size) {
            detail.open = templates.length > 0;
            detail.append(element('summary', 'Include options'));
        }
        for (const [target, actions] of targets) {
            const name = !target ? (node.kind === 'micro' ? 'Micro-widget definition' : 'Widget definition') :
                target === 'expanded-template' ? 'Expanded template file' : 'Template file';
            const location = actions.some(field => field.property.endsWith('inline-include')) ? 'Included file' : 'Inline';
            const controls = element('div', undefined, 'inspector-edit-property');
            for (const field of actions) {
                controls.append(editor.control(entry.key, actionLabel(field, entry), field.property, element, node.label));
            }
            const group = element('div', undefined, 'inspector-file-target');
            group.append(element('h5', name), element('p', location, 'inspector-muted'), controls);
            detail.append(group);
        }
        if (targets.size) section.append(detail);
        if (!fileActions.length && templates.length) {
            section.append(element('p', 'Moving the content requires a verified writable source.', 'inspector-muted'));
        }
        properties.append(section);
    }
    renderCollections(properties, entry, display.collections);
    if (eligible.some(field => /^(?:append|replace|remove)-provider-profile$/.test(field.property) || field.kind === 'profile-choice')) {
        properties.append(element('p', 'Provider profiles supply operator-managed settings. The controls shown in Settings are editable. Protected settings and credentials are hidden.', 'inspector-muted'));
    } else if (editor.contextVerified?.() && (isColumn(node) || node.kind === 'region') &&
        eligible.some(field => field.property === 'append-widget')) {
        properties.append(element('p', 'No provider profile is available for this destination with your current access.', 'inspector-muted'));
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
    if (node.kind === 'dashboard' && view.dashboards[Number(dashboard.value)]?.pages.length) {
        const members = element('ul', undefined, 'inspector-reference-list');
        for (const id of view.dashboards[Number(dashboard.value)].pages) {
            members.append(element('li', view.pages[id].label));
        }
        properties.append(element('h4', 'Pages in this dashboard'), members);
    }
    if (!sectionIndex && !footerSide && node.scope !== 'footer' &&
        !toolbar.childElementCount && !settings.length && !templates.length && !fileActions.length && node.kind !== 'dashboard') {
        let explanation = 'No editable settings or actions for this item.';
        const contextStatus = editor.contextStatus();
        if (contextStatus === 'loading') explanation = 'Checking which settings you can edit…';
        else if (contextStatus === 'paused') explanation = 'Retry editing to check which settings are available.';
        else if (editor.enumerationIncomplete()) explanation = 'No settings were listed for this item. Its capabilities may not have been checked.';
        else if ((node.reason && node.reason !== 'No direct source definition') || projectedFields.some(field => field.state === 'source ambiguous')) {
            explanation = 'This item is read only because its source or property type could not be verified for editing.';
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
    if (!editor.enumerationIncomplete() && (node.type === 'status-bar' || node.scope === 'footer-left' || node.scope === 'footer-right')) {
        if (!eligible.some(field => field.property === 'append-widget')) {
            properties.append(element('p', 'Adding a micro-widget is unavailable here. The editor needs a verified, writable list or insertion point in one source file.', 'inspector-muted'));
        }
    }
    if (node.kind === 'micro' && !actions.length && !editor.enumerationIncomplete()) {
        properties.append(element('p', 'Management actions require a verified entry and compatible placement.', 'inspector-muted'));
    }
    if (['page', 'widget', 'micro'].includes(node.kind) && !editor.enumerationIncomplete() &&
        !eligible.some(field => field.property.endsWith('-include'))) {
        properties.append(element('p', 'Include actions require a verified literal block or a complete leaf include with a writable reference.', 'inspector-muted'));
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
    return collectionItemName(item) ?? (singular === 'group' ? 'Group ' + index : 'Untitled ' + singular + ' ' + index);
}

function renderSettings(container, entry, settings, item) {
    const rank = name => {
        const index = collectionFieldOrder.indexOf(name);
        return index < 0 ? collectionFieldOrder.length : index;
    };
    const prefix = item ? item.path + '.' : entry.settingPrefix ?? '';
    const themed = ['theme', 'page-theme'].includes(entry.node.scope) || prefix.startsWith('theme.presets.');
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
            const label = fieldLabel(name);
            if (isStructuralField(field) && field.kind !== 'template') {
                const action = field.property.endsWith('.append-collection') ? 'Add item' :
                    field.property.endsWith('-include') ? actionLabel(field, entry) : label;
                const actionName = item ? action + ' · ' + item.label : group && !field.property.endsWith('-include') ? group + ' · ' + action : action;
                itemActions.append(editor.control(entry.controlKey ?? (entry.settingPrefix ? entry.parent.key : entry.key), actionName, field.property, element, item?.context ?? entry.node.label, !item));
                continue;
            }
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
            const note = [origin, field.help, field.kind === 'template' && field.options?.join(', ')].filter(Boolean).join(' · ');
            property(fields, label, '', note, editor.control(entry.controlKey ?? (entry.settingPrefix ? entry.parent.key : entry.key), label, field.property, element, item?.context ?? entry.node.label));
            fields.lastElementChild.dataset.settingKind = field.kind;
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
            card.append(element('summary', itemLabel));
            const populate = () => {
                if (card.childElementCount > 1) return;
                const body = element('div', undefined, 'inspector-collection-body');
                renderCollections(body, entry, item.collections, context);
                renderSettings(body, entry, item.fields, { path: item.path, label: itemLabel, context });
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
                for (const { card, itemLabel } of itemRows) card.hidden = !itemLabel.includes(query);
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
    if (editing) button.dataset.layoutKind = node.type ?? (isColumn(node) ? 'column' : node.kind);
    button.setAttribute('aria-label', displayLabel(entry) + (node.type && node.type !== displayLabel(entry) ? ', ' + node.type : ''));
    button.setAttribute('aria-pressed', String(selection === key));
    const icon = element('span', treeIcon(entry), 'inspector-icon');
    icon.setAttribute('aria-hidden', 'true');
    const label = element('span', undefined, 'inspector-card-name');
    const width = editing && isColumn(node) ? /^(Column(?: \d+)?) · (\w+)$/.exec(node.label) : null;
    label.append(element('span', width ? width[1] : displayLabel(entry), 'inspector-card-title'));
    if (width) label.append(element('small', width[2]));
    button.title = displayLabel(entry);
    if (entry.draft) {
        button.disabled = true;
        button.dataset.draftWidget = '';
    }
    if (stagedKeys.has(key)) button.dataset.draftChange = '';
    button.append(icon, label);
    if (node.type && node.type !== node.label && (!editing || !entry.children.length)) {
        label.append(document.createTextNode(' '), element('small', node.type));
    }
    if (!entry.draft) layoutCards.set(key, button);
    return button;
}

function isPageManagement(field) {
    return ['create-page', 'duplicate-page', 'rename-page', 'change-page-route', 'remove-page', 'move-page-up', 'move-page-down',
        'remove-from-dashboard', 'add-existing-page', 'extract-include', 'attach-include', 'inline-include'].includes(field.property);
}

function renderManagement() {
    if (!editing) return;
    const inGlobal = dashboard.value === globalChoice;
    const visibleDashboardKey = 'dashboard-tools.' + dashboard.value;
    const currentPageKey = 'dashboard.' + dashboard.value + '.' + pageKey;
    const dashboardEntry = entries.get('dashboard');
    const pageEntry = entries.get(pageKey);
    const currentPageActions = editor.alternateFields(currentPageKey);
    const dashboardActions = [
        [visibleDashboardKey, editor.alternateFields(visibleDashboardKey).filter(field => !pageEntry || !isPageManagement(field))],
        [currentPageKey, currentPageActions.filter(field => field.property === 'create-dashboard')],
    ];
    const pageActions = [
        [currentPageKey, currentPageActions.filter(isPageManagement)],
        [visibleDashboardKey, editor.alternateFields(visibleDashboardKey).filter(isPageManagement)],
        [pageKey, editor.alternateFields(pageKey).filter(isPageManagement)],
    ];

    for (const [menu, entry, groups, label] of [
        [dashboardMenu, dashboardEntry, dashboardActions, 'dashboard'],
        [pageMenu, pageEntry, pageActions, 'page'],
    ]) {
        menu.hidden = inGlobal || !entry;
        if (menu.hidden) {
            menu.open = false;
            continue;
        }
        const actions = menu.querySelector('div');
        const configure = element('button', 'Configure ' + label);
        configure.type = 'button';
        configure.addEventListener('click', () => {
            menu.open = false;
            for (let parent = entry.parent; parent; parent = parent.parent) expanded.add(parent.key);
            selectEntry(entry.key, 'layout');
            heading.focus();
        });
        actions.replaceChildren(configure);
        const fileActions = element('div', undefined, 'inspector-management-files');
        let count = 0;
        for (const [key, fields] of groups) {
            for (const field of fields) {
                const destination = field.property.endsWith('-include') ? fileActions : actions;
                destination.append(editor.control(key, actionLabel(field, entry), field.property, element, entry.node.label,
                    false, dashboardEntry?.node.label));
                count++;
            }
        }
        if (fileActions.childElementCount) {
            fileActions.prepend(element('strong', 'File location'));
            actions.append(fileActions);
        }
        if (label === 'page') {
            if (groups.some(([, fields]) => fields.some(field => field.property === 'remove-from-dashboard' || field.property === 'remove-page'))) {
                actions.append(element('small', 'Remove from dashboard keeps the page definition. Delete page definition also removes its references.'));
            }
            if (!editor.enumerationIncomplete() && currentPageActions.some(field => field.property === 'remove-from-dashboard') &&
                !groups.some(([, fields]) => fields.some(field => field.property === 'remove-page'))) {
                actions.append(element('small', 'Deleting this definition requires verified write access to it and every reference.'));
            }
            if (!editor.enumerationIncomplete() && !groups.some(([, fields]) => fields.some(field => field.property === 'create-page'))) {
                actions.append(element('small', 'Adding a page requires writable definition and reference sources, plus compatible dashboard access rules.'));
            }
        }
        if (label === 'dashboard' && !editor.enumerationIncomplete() && !editor.alternateFields(visibleDashboardKey).some(field => field.property === 'rename-dashboard')) {
            actions.append(element('small', 'The default dashboard and dashboards named in access or guest rules cannot be renamed here.'));
        }
        if (!count) actions.append(element('small', editor.enumerationIncomplete()
            ? 'Actions for this item may not have been checked.' : 'No structural actions can be verified for this source.'));
    }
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
    if (field.property === 'theme.remove-page-theme') return 'Remove page theme override';
    if (field.property === 'create-page') return 'Add page';
    if (field.property === 'change-page-route') return 'Change page route';
    if (field.property === 'create-dashboard') return 'Add dashboard';
    if (field.property === 'move-dashboard-up') return 'Move dashboard up';
    if (field.property === 'move-dashboard-down') return 'Move dashboard down';
    if (field.property === 'remove-page') return 'Delete page definition';
    if (field.property === 'add-existing-page') return 'Reference existing page';
    if (field.property === 'move-to-column') return 'Move widget to';
    if (field.property === 'move-widgets-to') return 'Move consecutive widgets';
    if (field.property === 'group-siblings') return 'Group consecutive widgets';
    if (field.property === 'duplicate-widget-to') return 'Duplicate widget to';
    if (field.property !== 'append-widget') return fieldLabel(field.property);
    return field.scope === 'footer' || entry.node.type === 'status-bar' ? 'Add micro-widget' : 'Add widget';
}

function structuralItem(entry) {
    return ['widget', 'micro', 'page', 'region'].includes(entry.node.kind) || isColumn(entry.node);
}

function contextButton(entry) {
    const actions = element('button', '⋯', 'inspector-context-trigger');
    actions.type = 'button';
    actions.title = 'Actions for ' + displayLabel(entry);
    actions.setAttribute('aria-label', actions.title);
    actions.setAttribute('aria-controls', 'inspector-item-actions');
    actions.setAttribute('aria-expanded', 'false');
    actions.addEventListener('click', () => openItemActions(entry, actions));
    return actions;
}

function closeItemActions(restoreFocus = false) {
    const panel = find('item-actions');
    if (!panel?.matches(':popover-open')) return;
    panel.hidePopover();
    if (restoreFocus) contextTrigger?.focus({ preventScroll: true });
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

function openItemActions(entry, trigger) {
    const panel = find('item-actions');
    if (panel.matches(':popover-open') && contextTrigger === trigger) {
        closeItemActions(true);
        return;
    }
    closeItemActions();
    contextTrigger = trigger;
    const body = find('item-actions-body');
    find('item-actions-title').textContent = displayLabel(entry);
    const addCommand = (label, run) => {
        const command = element('button', label);
        command.type = 'button';
        command.addEventListener('click', () => { closeItemActions(true); run(); });
        body.append(command);
    };
    body.replaceChildren();
    addCommand('Show settings', () => {
        selectEntry(entry.key, outline.contains(trigger) ? 'tree' : 'layout');
        showCurrentSettings();
    });
    if (entry.key.startsWith('page.') && (entry.children.length || isColumn(entry.node))) {
        addCommand('Focus in layout', () => {
            selectPanel('layout');
            focusLayout(entry.key);
        });
    }
    if (entry.parent?.children.some(sibling => sibling !== entry && expanded.has(sibling.key))) {
        addCommand('Collapse sibling branches', () => {
            for (const sibling of entry.parent.children) if (sibling !== entry) expanded.delete(sibling.key);
            renderTree();
        });
    }
    if (entry.node.kind === 'widget' && entry.children.length) {
        addCommand(layoutExpanded.has(entry.key) ? 'Collapse members' : 'Expand members', () => {
            if (layoutExpanded.has(entry.key)) {
                layoutExpanded.delete(entry.key);
            } else layoutExpanded.add(entry.key);
            layoutKey = undefined;
            renderTree();
            renderSelection();
            layoutCards.get(entry.key)?.focus();
        });
    }
    const groups = [[entry.key, editor.alternateFields(entry.key)]];
    if (entry.node.kind === 'page') {
        const key = 'dashboard.' + dashboard.value + '.' + entry.key;
        groups.push([key, editor.alternateFields(key)]);
    }
    let verified = 0;
    for (const [key, fields] of groups) {
        for (const field of fields) {
            const collection = field.property.endsWith('.append-collection');
            if (!collection && !isStructuralField(field) && !(isColumn(entry.node) && field.property === 'size')) continue;
            if ((!collection && field.property.includes('.')) || field.kind === 'template') continue;
            const label = field.property === 'append-widget' && ['group', 'stack', 'split-column'].includes(entry.node.type)
                ? 'Add member' : collection ? 'Add to ' + fieldLabel(field.property.slice(0, -'.append-collection'.length)) : actionLabel(field, entry);
            const control = editor.control(key, label, field.property, element, entry.node.label);
            if (!control) continue;
            body.append(control);
            verified++;
        }
    }
    if (!verified || isColumn(entry.node) && !groups[0][1].some(field => field.property === 'remove-column')) {
        body.append(element('p', isColumn(entry.node) && entry.children.length
            ? 'Move the widgets out before removing this column.'
            : 'Available actions depend on the source file, permissions and valid layout.', 'inspector-muted'));
    }
    trigger.setAttribute('aria-expanded', 'true');
    panel.showPopover({ source: trigger });
    positionItemActions(panel, trigger);
    editor.update?.();
    panel.querySelector('button:not(:disabled)')?.focus({ preventScroll: true });
}

function layoutRow(entry) {
    const card = layoutButton(entry);
    if (!editing || layoutDraftVisible && layoutDraft || entry.draft) return card;
    const row = element('div', undefined, 'inspector-layout-row');
    row.append(card);
    const append = editor.alternateFields(entry.key).find(field => field.property === 'append-widget');
    if (append) {
        const label = ['group', 'stack', 'split-column'].includes(entry.node.type) ? 'Add member' : actionLabel(append, entry);
        const add = editor.control(entry.key, label, append.property, element, entry.node.label, true);
        if (add) {
            add.classList.add('inspector-layout-add-button');
            row.append(add);
        }
    }
    row.append(contextButton(entry));
    return row;
}

function layoutChildren(entry) {
    return layoutDraftChildren.get(entry.key) ?? entry.children;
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
    if (['move-to-column', 'duplicate-widget-to', 'move-widgets-to'].includes(action)) {
        const currentPage = entries.get(pageKey);
        const [count, targetLabel] = action === 'move-widgets-to' ? value.split(' | ', 2) : [1, value];
        const target = source || /^Page \d+ \/ /.test(targetLabel) ?
            draftTargetKey(currentPage, targetLabel.replace(/ \/ Beginning$/, '')) : undefined;
        const from = source ?? origin;
        if (!from?.parent) return;
        const offset = from.parent.children.indexOf(from);
        const moved = from.parent.children.slice(offset, offset + Number(count));
        if (source && action !== 'duplicate-widget-to') change(source.parent, children => children.splice(offset, moved.length));
        if (target) change(target, children => children.splice(field.optionAtBeginning?.[value] ? 0 : children.length, 0,
            ...moved.map((widget, index) => draftNode(widget.node, widget.children, key + '.draft.' + index))));
        return;
    }
    if (!source) return;
    if (action === 'append-widget' || action === 'add-widget-after') {
        const creation = Array.isArray(value) && value[0] === 'new-include' ? value[2] : value;
        const type = Array.isArray(creation) ? creation[0] : creation;
        const added = draftNode({ label: fieldLabel(type), type, kind: 'widget' });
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
            if (action === 'duplicate-widget') children.splice(index + 1, 0, draftNode(source.node, source.children));
            if (action === 'ungroup') children.splice(index, 1, ...source.children);
            if (action === 'group-siblings') {
                const count = Number(value);
                const members = children.slice(index, index + count);
                children.splice(index, count, draftNode({ label: 'Group', type: 'group', kind: 'widget' }, members));
            }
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
        block.append(layoutRow(entry));
        const children = layoutChildren(entry);
        if (children.length) {
            const details = element('details', undefined, 'inspector-container');
            details.dataset.layoutGroup = entry.key;
            if (editing) details.dataset.layoutKind = entry.node.type ?? entry.node.kind;
            const label = {group: 'Group members', stack: 'Stack members', 'split-column': 'Split columns'}[entry.node.type] ?? 'Nested widgets';
            details.append(element('summary', label + ' (' + children.length + ')'));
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
    else region.append(element('small', 'Empty region', 'inspector-muted'));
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
    const head = children.find(child => child.node.label === 'Head widgets');
    const bottom = children.find(child => child.node.label === 'Bottom widgets');
    if (head) body.append(layoutRegion(head));
    for (const child of children) {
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

function openSourceFile(file) {
    requestedFile = file.id;
    dashboard.value = globalChoice;
    showDashboard('');
    const files = [...entries.values()].find(item => item.node.kind === 'sources');
    if (files) selectEntry(files.key, 'layout');
}

function navigationButton(label, go) {
    const button = element('button', label);
    button.type = 'button';
    button.addEventListener('click', go);
    return button;
}

function sourcePageLinks() {
    const links = new Map();
    const visit = (node, pageIndex, trail, path) => {
        const locations = new Set([node.source?.occurrence, ...(node.templateIncludes ?? []),
            ...(node.fields ?? []).filter(field => field.state !== 'inherited').map(field => field.source?.occurrence)]);
        for (const id of locations) {
            if (!id) continue;
            if (!links.has(id)) links.set(id, []);
            links.get(id).push({ pageIndex, trail, path });
        }
        const children = node.children ?? [];
        const items = children.length === 1 && children[0].kind === 'section' && children[0].label === 'Child widgets' ?
            children[0].children ?? [] : children;
        items.forEach((child, index) => visit(child, pageIndex, [...trail, child.label], [...path, index]));
    };
    view.pages.forEach((node, index) => visit(node, index, [node.label], []));
    return links;
}

function visitSourceItem({ pageIndex, path }) {
    const owner = view.dashboards.findIndex(item => item.pages.includes(pageIndex));
    if (owner < 0) return;
    dashboard.value = String(owner);
    showDashboard(String(pageIndex));
    selectEntry([pageKey, ...path].join('.'), 'layout');
}

function fileBrowser() {
    const panel = element('div', undefined, 'inspector-file-browser');
    const rootFile = view.sources.find(source => !source.parent);
    if (!rootFile) {
        panel.append(element('p', 'Source information is unavailable.', 'inspector-muted'));
        return panel;
    }
    const links = sourcePageLinks();
    const groups = new Map();
    const children = new Map();
    const definition = source => source.definition ?? 'protected';
    for (const source of view.sources) {
        if (source.parent) {
            if (!children.has(source.parent)) children.set(source.parent, []);
            children.get(source.parent).push(source);
        }
        if (!groups.has(definition(source))) groups.set(definition(source), []);
        groups.get(definition(source)).push(source);
    }
    const label = source => source.name || (source.opaque ? 'Protected source' : 'Configuration file');
    const root = element('section', undefined, 'inspector-file-section');
    root.append(element('h4', label(rootFile)));
    const direct = children.get(rootFile.id) ?? [];
    const management = element('div', undefined, 'inspector-edit-property');
    const rootList = element('ul', undefined, 'inspector-reference-list');
    const names = {
        'add-page-include': 'Add existing page file',
        'create-page-include': 'Create new page file',
        'retarget-page-include': 'Change target',
        'remove-page-include': 'Remove reference',
        'page-include-up': 'Move up',
        'page-include-down': 'Move down',
    };
    const cards = new Map();
    const selectFile = source => {
        const card = cards.get(definition(source));
        if (!card) return;
        card.hidden = false;
        card.open = true;
        card.scrollIntoView({ block: 'nearest' });
        card.firstElementChild.focus({ preventScroll: true });
    };
    for (const source of direct) {
        const row = element('li');
        const tools = element('div', undefined, 'inspector-edit-property');
        row.append(navigationButton(label(source), () => selectFile(source)));
        const key = 'root-file.' + source.id;
        for (const field of editor.alternateFields(key)) {
            const control = editor.control(key, names[field.property], field.property, element, label(source));
            if (field.property === 'add-page-include' || field.property === 'create-page-include') management.append(control);
            else tools.append(control);
        }
        if (tools.childElementCount) row.append(tools);
        rootList.append(row);
    }
    root.append(management, element('h5', 'Direct includes in source order'), rootList);
    if (!direct.length) root.append(element('p', 'There are no direct includes.', 'inspector-muted'));
    else if (!management.childElementCount) root.append(element('p',
        'Page file actions need a writable root pages list and a verified single-page reference.', 'inspector-muted'));
    panel.append(root);
    const search = element('input', undefined, 'inspector-settings-filter');
    search.type = 'search';
    search.placeholder = 'Find a configuration file';
    search.setAttribute('aria-label', search.placeholder);
    panel.append(element('h4', 'Files in the accepted configuration'), search);
    for (const [key, uses] of groups) {
        const file = uses[0];
        const card = element('details', undefined, 'inspector-collection-item');
        cards.set(key, card);
        const count = uses.filter(source => source.parent).length;
        const identity = file.name ?? key;
        card.open = openFiles.has(identity) || requestedFile && uses.some(source => source.id === requestedFile);
        card.addEventListener('toggle', () => {
            if (!card.isConnected) return;
            if (card.open) openFiles.add(identity);
            else openFiles.delete(identity);
        });
        card.append(element('summary', label(file) + (count ? ' · ' + count + (count === 1 ? ' reference' : ' references') : '')));
        const body = element('div', undefined, 'inspector-collection-body');
        if (count) {
            body.append(element('h5', 'Included by'));
            const references = element('ul', undefined, 'inspector-reference-list');
            for (const source of uses) {
                const parent = sources.get(source.parent);
                const row = element('li');
                if (parent) row.append(navigationButton(label(parent), () => selectFile(parent)));
                for (const usage of links.get(source.id) ?? []) {
                    const title = usage.trail.join(' › ');
                    if (view.dashboards.some(item => item.pages.includes(usage.pageIndex))) {
                        row.append(navigationButton(title, () => visitSourceItem(usage)));
                    } else row.append(element('span', title + ' · Assign to a dashboard to edit'));
                }
                if (source.directiveLine) row.append(element('small', 'Line ' + source.directiveLine));
                references.append(row);
            }
            body.append(references);
        }
        const nested = new Map();
        for (const source of uses) {
            for (const child of children.get(source.id) ?? []) nested.set(definition(child), child);
        }
        if (nested.size) {
            body.append(element('h5', 'Includes'));
            const list = element('ul', undefined, 'inspector-reference-list');
            for (const child of nested.values()) {
                const row = element('li');
                row.append(navigationButton(label(child), () => selectFile(child)));
                list.append(row);
            }
            body.append(list);
        }
        card.append(body);
        panel.append(card);
    }
    search.addEventListener('input', () => {
        const query = search.value.trim().toLowerCase();
        for (const card of cards.values()) card.hidden = !card.firstElementChild.textContent.toLowerCase().includes(query);
    });
    if (requestedFile) {
        const file = sources.get(requestedFile);
        requestAnimationFrame(() => {
            if (panel.isConnected && file) selectFile(file);
        });
        requestedFile = undefined;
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

function ensureLayout(entry, reveal = false) {
    if (!layout || !view) return;
    const globalEntry = entry?.key.startsWith('global.') ? entry : null;
    let globalRoot = globalEntry;
    while (globalRoot?.parent && (!editing || !globalRoot.node.scope?.startsWith('footer-'))) globalRoot = globalRoot.parent;
    const unavailable = editing && Boolean(globalRoot) && !globalRoot.node.scope?.startsWith('footer');
    const availabilityChanged = unavailable !== workspace.hasAttribute('data-layout-unavailable');
    workspace.toggleAttribute('data-layout-unavailable', unavailable);
    layoutSwitch.hidden = unavailable;
    if (editing) {
        find('maximize').disabled = unavailable;
        if (unavailable && workspace.hasAttribute('data-layout-maximized')) maximizeLayout(false);
        syncSidePanes();
        if (availabilityChanged) applyPreferredWidths();
    }
    if (unavailable && workspace.dataset.navigator === 'layout') {
        workspace.dataset.navigator = 'structure';
        if (workspace.dataset.panel === 'layout') workspace.dataset.panel = 'structure';
        layoutSwitch.setAttribute('aria-pressed', 'false');
        panelSwitch.querySelector('[data-panel-target="structure"]').setAttribute('aria-pressed', 'true');
    }
    layoutSwitch.textContent = referencePanelLabels.get(globalRoot?.node.kind) ?? 'Layout';
    if (unavailable || (editing ? !wideEditor.matches : narrow.matches) && workspace.dataset.panel !== 'layout' &&
        (!editing || narrow.matches || workspace.dataset.navigator !== 'layout')) return;
    reveal ||= layoutRevealSelection !== undefined && layoutRevealSelection === entry?.key;
    layoutRevealSelection = undefined;
    const key = globalRoot?.key ?? (pageKey ?? 'empty') + ':' + (layoutFocus ?? '');
    if (layoutKey !== key) {
        layoutExpansionRun++;
        layoutKey = key;
        if (!layoutExpansionByScope.has(key)) layoutExpansionByScope.set(key, new Set());
        layoutExpanded = layoutExpansionByScope.get(key);
        layoutCards.clear();
        projectDraftLayout();
        layoutHeading.textContent = globalRoot ? globalRoot.node.label + (editing ? ' layout' : '') :
            entries.get(layoutFocus)?.node.label ?? 'Page layout';
        layout.replaceChildren(globalRoot ? globalLayout(globalRoot) : pageLayout());
        if (editing) {
            const tools = find('layout-tools');
            tools.replaceChildren();
            const state = element('span', layoutDraftVisible && layoutDraft ? 'Draft preview · ' + layoutDraft.label +
                (layoutDraftChildren.size ? '' : ' · No layout change shown here') :
                'Accepted configuration', 'inspector-muted');
            tools.append(state);
            const disclosure = element('div', undefined, 'inspector-layout-disclosure');
            disclosure.setAttribute('role', 'group');
            disclosure.setAttribute('aria-label', 'Layout disclosure');
            const expandAll = navigationButton('Expand all', () => setLayoutDisclosure(true));
            const collapseAll = navigationButton('Collapse all', () => setLayoutDisclosure(false));
            const revealSelection = navigationButton('Reveal selection', () => {
                if (layoutFocus && selection !== layoutFocus && !selection?.startsWith(layoutFocus + '.')) focusLayout();
                ensureLayout(entries.get(selection), true);
                layoutCards.get(selection)?.focus({ preventScroll: true });
            });
            revealSelection.dataset.layoutReveal = '';
            expandAll.disabled = collapseAll.disabled = !layout.querySelector('[data-layout-group]');
            disclosure.append(expandAll, collapseAll, revealSelection);
            tools.append(disclosure);
            if (layoutDraft) {
                tools.append(navigationButton(layoutDraftVisible ? 'Show accepted layout' : 'Preview draft', () => {
                    layoutDraftVisible = !layoutDraftVisible;
                    layoutKey = undefined;
                    ensureLayout(entries.get(selection));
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
            const add = pageEntry && editor.control(pageKey, 'Add column', 'add-column', element, pageEntry.node.label);
            if (add && !(layoutDraftVisible && layoutDraft)) tools.append(add);
            tools.hidden = false;
        }
    }
    // When the tree selects a nested widget, open just its layout ancestors.
    const parents = [];
    for (let parent = reveal || !editing ? entry?.parent : null; parent; parent = parent.parent) parents.unshift(parent);
    for (const parent of parents) {
        const card = layoutCards.get(parent.key);
        const details = (editing ? card?.parentElement : card)?.nextElementSibling;
        if (details?.matches('details[data-layout-group]')) {
            details.open = true;
            populateContainer(details);
        }
    }
    updateCards();
    if (editing && reveal) revealInPane(layout, layoutCards.get(selection));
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
    if (!editing) return;
    const reveal = find('layout-tools').querySelector('[data-layout-reveal]');
    if (reveal) {
        const node = entries.get(selection)?.node;
        reveal.disabled = !node || !(['widget', 'micro', 'region'].includes(node.kind) || isColumn(node));
    }
    if (layoutDraftVisible && layoutDraft) return;
    const selected = layoutCards.get(selection)?.closest('.inspector-layout-row');
    const previous = layout.querySelector('[data-layout-reorder]');
    if (previous?.parentElement === selected) return;
    previous?.remove();
    const entry = entries.get(selection);
    if (!selected || !entry) return;
    const reorder = element('div', undefined, 'inspector-layout-reorder');
    reorder.dataset.layoutReorder = '';
    for (const field of editor.alternateFields(entry.key)) {
        if (!['move-up', 'move-down', 'move-column-left', 'move-column-right'].includes(field.property)) continue;
        const action = editor.control(entry.key, actionLabel(field, entry), field.property, element, entry.node.label, true);
        if (action) reorder.append(action);
    }
    if (reorder.childElementCount) selected.append(reorder);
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
    if (editing && settingsFilterKey !== entry?.key) {
        settingsFilterKey = entry?.key;
        find('property-search').value = '';
    }
    renderProperties(entry);
    filterProperties();
    renderManagement();
    ensureLayout(entry);
    editor.update?.();
}

function filterProperties() {
    if (!editing) return;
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

if (editing) {
    const itemActions = find('item-actions');
    find('item-actions-close').addEventListener('click', () => closeItemActions(true));
    itemActions.addEventListener('beforetoggle', event => {
        if (event.newState === 'closed') contextTrigger?.setAttribute('aria-expanded', 'false');
    });
    itemActions.addEventListener('click', () => {
        const dialog = root.querySelector('dialog[open]');
        if (!dialog) return;
        const trigger = contextTrigger;
        closeItemActions();
        dialog.addEventListener('close', () => trigger?.focus({ preventScroll: true }), { once: true });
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
    const maximize = find('maximize');
    maximize.addEventListener('click', () => {
        const active = !workspace.hasAttribute('data-layout-maximized');
        maximizeLayout(active);
        selectPanel(active ? 'layout' : layoutPanelBeforeMaximize ?? 'structure');
    });
    for (const [name, modify] of [
        ['expand-tree', () => { for (const entry of entries.values()) if (entry.children.length) expanded.add(entry.key); }],
        ['collapse-tree', () => { for (const entry of entries.values()) expanded.delete(entry.key); }],
        ['reveal-tree', () => {
            treeSearch.value = '';
            treeFocus = selection;
            for (let parent = entries.get(selection)?.parent; parent; parent = parent.parent) expanded.add(parent.key);
        }],
    ]) {
        find(name).addEventListener('click', () => {
            modify();
            renderTree();
            revealInPane(outline, outline.querySelector('[aria-selected="true"] > .inspector-tree-line'));
        });
    }
    find('show-settings').addEventListener('click', showCurrentSettings);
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
const panePreference = 'glance.config-editor.panel-widths';
const collapsedPanes = new Set();
let preferredWidths = {};
if (editing) {
    try {
        const prefs = JSON.parse(localStorage.getItem(panePreference));
        for (const [key, [min, max]] of Object.entries(paneLimits)) {
            if (Number.isSafeInteger(prefs?.[key])) preferredWidths[key] = Math.max(min, Math.min(max, prefs[key]));
            if (Array.isArray(prefs?.collapsed) && prefs.collapsed.includes(key)) collapsedPanes.add(key);
        }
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

function layoutHasSidePanes() {
    return wideEditor.matches && !workspace.hasAttribute('data-layout-unavailable') &&
        !workspace.hasAttribute('data-layout-maximized');
}

function syncSidePanes() {
    const available = layoutHasSidePanes();
    for (const button of sideButtons) {
        const name = button.dataset.inspectorSide;
        workspace.toggleAttribute('data-' + name + '-collapsed', collapsedPanes.has(name));
        button.disabled = !available;
        button.setAttribute('aria-pressed', String(!workspace.hasAttribute('data-layout-maximized') &&
            (!available || !collapsedPanes.has(name))));
    }
    const show = find('show-settings');
    show.hidden = !selection || !wideEditor.matches ||
        !(workspace.hasAttribute('data-layout-maximized') || available && collapsedPanes.has('properties'));
    show.setAttribute('aria-label', 'Show settings for ' + heading.textContent);
}

function showCurrentSettings() {
    if (workspace.hasAttribute('data-layout-maximized')) maximizeLayout(false);
    if (wideEditor.matches && collapsedPanes.has('properties')) toggleSidePane('properties');
    selectPanel('properties');
    heading.focus({ preventScroll: true });
}

function toggleSidePane(name) {
    if (collapsedPanes.has(name)) collapsedPanes.delete(name);
    else collapsedPanes.add(name);
    syncSidePanes();
    applyPreferredWidths();
    rememberPanePreferences();
}

for (const button of sideButtons) button.addEventListener('click', () => toggleSidePane(button.dataset.inspectorSide));

function dividerBounds(divider) {
    const name = divider.dataset.inspectorDivider;
    const other = pane(name === 'structure' ? 'properties' : 'structure').offsetWidth;
    const gap = dividers.reduce((total, item) => total + item.offsetWidth, 0);
    const [min, limit] = paneLimits[name];
    return [min, Math.max(min, Math.min(limit, workspace.clientWidth - other - gap - 340))];
}

function syncDividerValues() {
    if (!layoutHasSidePanes()) return;
    for (const divider of dividers) {
        if (collapsedPanes.has(divider.dataset.inspectorDivider)) continue;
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
        if (!collapsedPanes.has(name) && preferredWidths[name]) setPaneWidth(divider, preferredWidths[name]);
    }
    syncDividerValues();
}

sizing?.addEventListener('change', event => {
    workspace.dataset.sizing = event.target.value;
    if (editing) {
        preferredWidths = {};
        applyPreferredWidths();
        rememberPanePreferences();
    }
});
if (editing) {
    syncSidePanes();
    let previousWidth;
    new ResizeObserver(() => {
        if (workspace.clientWidth === previousWidth) return;
        previousWidth = workspace.clientWidth;
        applyPreferredWidths();
    }).observe(workspace);
}
narrow.addEventListener('change', () => {
    if (editing && narrow.matches && workspace.hasAttribute('data-layout-maximized')) maximizeLayout(false);
    selectPanel(workspace.dataset.panel);
});
if (editing) wideEditor.addEventListener('change', () => {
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
    if (editing) {
        selection = undefined;
        dashboardMenu.open = pageMenu.open = false;
    }
    showDashboard(editing ? rememberedPage() : page.value);
    if (editing) showContextPanel();
});
page.addEventListener('change', () => {
    if (editing) {
        pageMenu.open = false;
        rememberPage();
        selection = undefined;
    }
    rebuildPage();
    if (editing) showContextPanel();
});

function showSnapshot(result, preserveRevision) {
    const sameRevision = Boolean(revision) && revision === result.revision;
    const applied = Boolean(revision) && preserveRevision === result.revision;
    const preserve = sameRevision || applied;
    const keepSelection = applied && editing ? entryIdentity(entries.get(selection)) : undefined;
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
    if (editing) choices.unshift(option('Global', globalChoice));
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
    if (dashboard.selectedIndex === -1) dashboard.value = choices.length ? (editing ? globalChoice : '0') : '';
    showDashboard(preferred, keepSelection);
    if (editing) rememberPage();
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
            : root.dataset.configEditor ? '' : 'Read-only snapshot of the accepted configuration.');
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
    if (event.persisted && !editor.blocksRefresh()) loadSnapshot();
});
loadSnapshot();
