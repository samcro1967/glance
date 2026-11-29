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
let entries = new Map();
let requestedFile;
const openFiles = new Set();
let sources = new Map();
let sourceUses = new Map();
const expanded = new Set();
const layoutExpanded = new Set();
const layoutCards = new Map();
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
    for (const button of panelSwitch.children) button.setAttribute('aria-pressed', String(button.dataset.panelTarget === current));
    ensureLayout(entries.get(selection));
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

function rebuildPage(keepSelection) {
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
    renderTree();
    renderSelection();
    editor.navigate?.();
}

function entryIdentity(entry) {
    const path = [];
    for (let item = entry; item; item = item.parent) path.unshift(item);
    return path;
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
    if (node.kind === 'micro') return '·';
    if (node.type === 'group') return '▤';
    if (node.type === 'stack') return '▱';
    if (node.type === 'split-column') return '◫';
    if (node.kind === 'widget') return children.length ? '▤' : '▫';
    return node.kind === 'page' ? '▣' : '◇';
}

let treeMatches;
const treeSearch = find('tree-search');

function appendTreeBranch(container, entry, level) {
    if (treeMatches && !treeMatches.has(entry.key)) return;
    const children = treeMatches ? entry.children.filter(child => treeMatches.has(child.key)) : entry.children;
    const row = element('div', undefined, 'inspector-tree-row');
    row.dataset.treeKey = entry.key;
    row.setAttribute('role', 'treeitem');
    row.setAttribute('aria-level', level);
    row.setAttribute('aria-label', entry.node.label + (entry.node.type && entry.node.type !== entry.node.label ? ', ' + entry.node.type : ''));
    row.setAttribute('aria-selected', String(entry.key === selection));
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
    line.append(toggle, icon, element('span', entry.node.label, 'inspector-tree-label'));
    if (entry.node.type && entry.node.type !== entry.node.label) {
        line.append(document.createTextNode(' '), element('small', entry.node.type, 'inspector-tree-type'));
    }
    if (editing) {
        const add = editor.alternateFields(entry.key).filter(field =>
            field.property === 'append-widget' || field.property.endsWith('.append-collection'));
        const label = field => field.property === 'append-widget' ? actionLabel(field, entry)
            : 'Add to ' + fieldLabel(field.property.slice(0, -'.append-collection'.length));
        if (add.length === 1) {
            const field = add[0];
            const button = editor.control(entry.key, label(field), field.property, element, entry.node.label, true);
            button.classList.add('inspector-tree-add');
            line.append(button);
        } else if (add.length > 1) {
            const menu = element('details', undefined, 'inspector-tree-add inspector-management');
            const summary = element('summary', '+');
            summary.setAttribute('aria-label', 'Add to ' + entry.node.label);
            const options = element('div', undefined, 'inspector-management-actions');
            for (const field of add) {
                options.append(editor.control(entry.key, label(field), field.property, element, entry.node.label));
            }
            menu.append(summary, options);
            line.append(menu);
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
    const entry = entries.get(key);
    selection = key;
    treeFocus = key;
    if (origin === 'layout') {
        for (let parent = entries.get(key).parent; parent; parent = parent.parent) expanded.add(parent.key);
        renderTree();
        const current = outline.querySelector('[tabindex="0"] > .inspector-tree-line');
        if (editing) revealInPane(outline, current);
        else current?.scrollIntoView({ block: 'nearest' });
    } else {
        outline.querySelector('[aria-selected="true"]')?.setAttribute('aria-selected', 'false');
        outline.querySelector('[tabindex="0"]')?.setAttribute('aria-selected', 'true');
    }
    renderSelection();
    if (editing && narrow.matches) {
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
    if (event.target.closest('.inspector-tree-add')) return;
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
    heading.textContent = entry?.node.label ?? 'Selection';
    properties.replaceChildren();
    if (editing) {
        const context = find('selection-context');
        const trail = [];
        for (let parent = entry?.parent; parent; parent = parent.parent) trail.unshift(parent.node.label);
        if (!trail.length && dashboard.value === globalChoice) trail.push('Global settings');
        if (entry?.node.type && entry.node.type !== entry.node.label) trail.push(fieldLabel(entry.node.type));
        context.textContent = trail.join(' / ');
        context.hidden = !trail.length;
    }
    if (!entry) return;
    const { node } = entry;
    const projectedFields = node.fields ?? [];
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

    const back = element('button', '‹ Structure', 'inspector-back-to-tree');
    back.type = 'button';
    back.setAttribute('aria-label', 'Back to configuration tree');
    back.addEventListener('click', () => {
        selectPanel('structure');
        outline.querySelector('[tabindex="0"]')?.focus();
    });
    properties.append(back);
    if (node.kind === 'sources') {
        properties.append(fileBrowser());
        return;
    }

    const sectionIndex = ['widget-defaults', 'theme-presets'].includes(node.scope);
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
        if (editor.enumerationIncomplete()) explanation = 'No settings were listed for this item. Its capabilities may not have been checked.';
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
        for (const [index, item] of [...items].sort(([left], [right]) => left - right)) {
            const itemLabel = collectionItemName(item) ??
                (singular === 'group' ? 'Group ' + index : 'Untitled ' + singular + ' ' + index);
            const context = parentLabel + ' · ' + itemLabel;
            const card = element('details', undefined, 'inspector-collection-item');
            const key = entry.key + ':' + item.path;
            card.dataset.collectionKey = key;
            card.open = collectionDisclosure.get(key) ?? (items.size === 1 && item.collections.size > 0);
            card.append(element('summary', itemLabel));
            card.addEventListener('toggle', () => {
                if (card.isConnected) collectionDisclosure.set(key, card.open);
            });
            const body = element('div', undefined, 'inspector-collection-body');
            renderCollections(body, entry, item.collections, context);
            renderSettings(body, entry, item.fields, { path: item.path, label: itemLabel, context });
            card.append(body);
            section.append(card);
        }
        container.append(section);
    }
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
    if (node.type && node.type !== node.label) label.append(document.createTextNode(' '), element('small', node.type));
    layoutCards.set(key, button);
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
        [visibleDashboardKey, editor.alternateFields(visibleDashboardKey).filter(field => !isPageManagement(field))],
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
    if (field.property === 'duplicate-widget-to') return 'Duplicate widget to';
    if (field.property !== 'append-widget') return fieldLabel(field.property);
    return field.scope === 'footer' || entry.node.type === 'status-bar' ? 'Add micro-widget' : 'Add widget';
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
    else region.dataset.region = entry.node.label === 'Head widgets' ? 'head' : 'bottom';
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

function ensureLayout(entry) {
    if (!layout || !view) return;
    const globalEntry = entry?.key.startsWith('global.') ? entry : null;
    let globalRoot = globalEntry;
    while (globalRoot?.parent && (!editing || !globalRoot.node.scope?.startsWith('footer-'))) globalRoot = globalRoot.parent;
    const unavailable = editing && Boolean(globalRoot) && !globalRoot.node.scope?.startsWith('footer');
    workspace.toggleAttribute('data-layout-unavailable', unavailable);
    layoutSwitch.hidden = unavailable;
    if (unavailable && workspace.dataset.navigator === 'layout') {
        workspace.dataset.navigator = 'structure';
        if (workspace.dataset.panel === 'layout') workspace.dataset.panel = 'structure';
        layoutSwitch.setAttribute('aria-pressed', 'false');
        panelSwitch.querySelector('[data-panel-target="structure"]').setAttribute('aria-pressed', 'true');
    }
    layoutSwitch.textContent = referencePanelLabels.get(globalRoot?.node.kind) ?? 'Layout';
    if (unavailable || (editing ? !wideEditor.matches : narrow.matches) && workspace.dataset.panel !== 'layout' &&
        (!editing || narrow.matches || workspace.dataset.navigator !== 'layout')) return;
    const key = globalRoot?.key ?? pageKey ?? 'empty';
    if (layoutKey !== key) {
        layoutKey = key;
        layoutCards.clear();
        layoutHeading.textContent = globalRoot ? globalRoot.node.label + (editing ? ' layout' : '') : 'Page layout';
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
    if (editing) revealInPane(layout, layoutCards.get(selection));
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

layout?.addEventListener('toggle', event => {
    const details = event.target;
    if (!details.matches('details[data-layout-group]')) return;
    if (details.open) {
        populateContainer(details);
        updateCards();
        editor.update?.();
    } else {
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
    renderProperties(entry);
    renderManagement();
    ensureLayout(entry);
    editor.update?.();
}

properties.addEventListener('focusin', event => {
    lastCollectionKey = event.target.closest('[data-collection-key]')?.dataset.collectionKey;
});

function showContextPanel() {
    selectPanel('structure');
    properties.parentElement.scrollTop = 0;
}

panelSwitch.addEventListener('click', event => {
    const button = event.target.closest('[data-panel-target]');
    if (!button) return;
    selectPanel(button.dataset.panelTarget);
});

if (editing) {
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

function dividerBounds(divider) {
    const name = divider.dataset.inspectorDivider;
    const other = pane(name === 'structure' ? 'properties' : 'structure').offsetWidth;
    const gap = dividers.reduce((total, item) => total + item.offsetWidth, 0);
    const min = name === 'structure' ? 210 : 360;
    const limit = name === 'structure' ? 400 : 720;
    return [min, Math.max(min, Math.min(limit, workspace.clientWidth - other - gap - 260))];
}

function syncDividerValues() {
    if (!wideEditor.matches || workspace.hasAttribute('data-layout-unavailable')) return;
    for (const divider of dividers) {
        const [min, max] = dividerBounds(divider);
        divider.setAttribute('aria-valuemin', min);
        divider.setAttribute('aria-valuemax', max);
        divider.setAttribute('aria-valuenow', pane(divider.dataset.inspectorDivider).offsetWidth);
    }
}

function setPaneWidth(divider, width) {
    const [min, max] = dividerBounds(divider);
    workspace.style.setProperty('--editor-' + divider.dataset.inspectorDivider, Math.min(max, Math.max(min, width)) + 'px');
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
    divider.addEventListener('lostpointercapture', () => { drag = undefined; });
    divider.addEventListener('keydown', event => {
        const width = pane(name).offsetWidth;
        const [min, max] = dividerBounds(divider);
        const offsets = { ArrowLeft: width - 16 * direction, ArrowRight: width + 16 * direction, Home: min, End: max };
        if (!Object.hasOwn(offsets, event.key)) return;
        event.preventDefault();
        setPaneWidth(divider, offsets[event.key]);
    });
}

sizing?.addEventListener('change', event => {
    for (const { dataset } of dividers) workspace.style.removeProperty('--editor-' + dataset.inspectorDivider);
    workspace.dataset.sizing = event.target.value;
    syncDividerValues();
});
if (editing) {
    let previousWidth;
    new ResizeObserver(() => {
        if (workspace.clientWidth === previousWidth) return;
        previousWidth = workspace.clientWidth;
        for (const { dataset } of dividers) workspace.style.removeProperty('--editor-' + dataset.inspectorDivider);
        syncDividerValues();
    }).observe(workspace);
}
narrow.addEventListener('change', () => selectPanel(workspace.dataset.panel));
if (editing) wideEditor.addEventListener('change', () => selectPanel(workspace.dataset.panel));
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
        layoutExpanded.clear();
        pageByDashboard.clear();
        openSettings.clear();
        collectionDisclosure.clear();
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
    layoutExpanded.clear();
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
