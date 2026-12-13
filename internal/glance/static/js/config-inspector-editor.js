const maxOperations = 16;
const maxFiles = 8;
const maxCreationDepth = 4;
const includeFilename = /^[A-Za-z0-9][A-Za-z0-9_\-]{0,79}\.ya?ml$/;
const recentWidgetPreference = 'glance.config-editor.recent-widget-types';

const widgetCategories = [
    ['Time and planning', /clock|calendar|ics-|timer|stopwatch|to-do|date|events/],
    ['Feeds and reading', /news|reddit|rss|lobsters|releases|videos|markdown|on-this-day|quote|wikipedia/],
    ['Tools and links', /search|bookmarks|link|calculator|converter|sudoku|minesweeper|trivia/],
    ['Monitoring and services', /monitor|api|docker|server|extension|stats|torrent|prometheus|traffic/],
    ['Containers', /^(group|stack|split-column|status-bar)$/],
];
const widgetCategory = value => widgetCategories.find(([, pattern]) => pattern.test(value))?.[0] ?? 'More widgets';

function readRecentWidgets() {
    try {
        const values = JSON.parse(globalThis.localStorage?.getItem(recentWidgetPreference));
        return Array.isArray(values) ? values.filter(value => typeof value === 'string' && /^[a-z0-9-]+$/.test(value)).slice(0, 5) : [];
    } catch {
        return [];
    }
}

function rememberWidget(kind) {
    try {
        const previous = readRecentWidgets().filter(existing => existing !== kind);
        globalThis.localStorage?.setItem(recentWidgetPreference, JSON.stringify([kind, ...previous].slice(0, 5)));
    } catch {
        // Creation still works if storage is unavailable.
    }
}

// The same staged form handles creation, renaming and route changes. Its
// confirmation should describe the operation, not the form implementation.
export function stagedFormLabel(property) {
    if (property.startsWith('rename-')) return 'Stage rename';
    if (property === 'change-page-route') return 'Stage route change';
    if (property === 'add-page-include') return 'Stage include';
    if (property === 'retarget-page-include') return 'Stage target change';
    if (property === 'replace-provider-profile') return 'Stage replacement';
    return 'Stage creation';
}

// Presentation only: never use these labels to resolve YAML ownership or keys.
export function widgetDisplayLabel(type, catalog = false) {
    if (type === 'dns-stats') return 'DNS Stats';
    const words = type.replaceAll('-', ' ').replace(/\b(?:api|rss|html|css|url|ics|dns|http|https)\b/g, word => word.toUpperCase());
    return words.replace(catalog ? /\b\w/g : /^./, char => char.toUpperCase());
}

export function structuralPresentation(node, children = []) {
    const column = node.kind === 'section' && /^(Column(?: \d+)?)(?: · (small|medium|full))?$/.exec(node.label);
    if (column) return { title: column[1], width: column[2] };
    if (node.scope === 'page-theme') return { title: 'Page theme' };
    const widget = ['widget', 'micro'].includes(node.kind);
    const inheritedTitle = widget && node.fields?.find(field => field.name === 'title' && field.state === 'inherited' && field.value)?.value;
    const unnamed = widget && node.type && node.label === node.type && !inheritedTitle &&
        !node.fields?.some(field => field.name === 'title' && field.state === 'configured' && field.value === node.label);
    const widgetChildren = children.filter(child => ['widget', 'micro'].includes(child.node?.kind));
    const container = widget && widgetChildren.length > 0;
    const memberNames = unnamed && ['group', 'stack'].includes(node.type) ? widgetChildren.slice(0, 2).map(child => structuralPresentation(child.node).title) : [];
    return {
        title: memberNames.length ? memberNames.join(', ') + (widgetChildren.length > memberNames.length ? ' +' + (widgetChildren.length - memberNames.length) : '') : inheritedTitle || (unnamed ? widgetDisplayLabel(node.type) : node.label),
        count: container ? widgetChildren.length : node.kind === 'collection' ? children.length : undefined,
        type: widget && node.type && !container && !unnamed ? widgetDisplayLabel(node.type) : undefined,
    };
}

export function columnLayoutLabel(layout) {
    return layout.split(',').map(size => size[0].toUpperCase() + size.slice(1)).join(' / ');
}

// The footer compiler swaps the explicit positions of adjacent runtime entries.
// Keep the accepted position values and source coordinates untouched.
export function projectFooterPositions(positions, index, action) {
    const step = action === 'move-up' ? -1 : action === 'move-down' ? 1 : 0;
    const neighbor = index + step;
    const here = positions[index];
    const there = positions[neighbor];
    if (!step || !Number.isInteger(here) || !Number.isInteger(there) ||
        here < 1 || here > 5 || there < 1 || there > 5 || here === there) return;
    return new Map([[index, there], [neighbor, here]]);
}

export function dashboardInitialPageLabels(pages) {
    const labelCounts = new Map();
    for (const { label } of pages) labelCounts.set(label, (labelCounts.get(label) ?? 0) + 1);
    return pages.map(({ label }, index) => labelCounts.get(label) > 1 ? label + ' · Page ' + (index + 1) : label);
}

export function reviewScalar(value) {
    if (typeof value === 'boolean') return value ? 'Enabled' : 'Disabled';
    if (value === '') return 'Empty string';
    return value == null ? 'Not set' : String(value);
}

export function localIconPreview(value, endpoint) {
    if (typeof value !== 'string') return;
    const icon = value.replace(/^auto-invert /, '');
    if (/^twemoji:[0-9a-f]{1,6}(?:-[0-9a-f]{1,6}){0,7}$/.test(icon)) {
        const points = icon.slice(8).split('-').map(part => Number.parseInt(part, 16));
        if (points.every(point => point > 32 && point <= 0x10ffff && !(point >= 0xd800 && point <= 0xdfff))) {
            return { text: String.fromCodePoint(...points) };
        }
    }
    if (/^\/assets\/(?:[a-zA-Z0-9_-][a-zA-Z0-9_.-]*\/)*[a-zA-Z0-9_-][a-zA-Z0-9_.-]*\.(?:svg|png|webp|jpe?g|gif|ico|avif)$/i.test(icon)) {
        const prefix = endpoint.replace(/\/api\/config-inspector\/(?:editor|snapshot)$/, '');
        if (prefix === '' || /^\/(?!\/)[a-zA-Z0-9_/-]*$/.test(prefix)) return { src: prefix + icon };
    }
}

// The capability owns the operation; its path supplies the collection name.
// Keep the same labels in Layout for empty and populated collections.
export function collectionActionLabel(field, collectionLabel) {
    if (!field?.property?.endsWith('.append-collection') && !field?.property?.endsWith('.reset-collection')) return undefined;
    const label = collectionLabel.replace(/([a-z])([A-Z])/g, '$1 $2').replaceAll('-', ' ');
    const singular = label.replace(/ies$/i, 'y').replace(/s$/i, '').toLowerCase();
    return field.property.endsWith('.append-collection') ? 'Add ' + singular : 'Reset ' + label.toLowerCase();
}

export function isStructuralField(field) {
    return ['action', 'add-widget', 'add-item', 'move-column', 'template'].includes(field?.kind) ||
        (field?.kind === 'profile-choice' && ['append-provider-profile', 'replace-provider-profile'].includes(field.property));
}

export function settingsGroups(fields, parentPath = '') {
    const groups = new Map();
    for (const field of fields) {
        const path = field.property.slice(parentPath.length).split('.');
        if (!parentPath && field.scope === 'global' && path.length > 1) {
            path.shift();
            if (field.property.startsWith('theme.presets.')) path.shift();
        }
        const name = path.pop();
        const group = field.group || path.map(segment => segment.charAt(0).toUpperCase() +
            segment.slice(1).replaceAll('-', ' ').replace(/\[(\d+)\]/g, ' $1')).join(' · ');
        if (!groups.has(group)) groups.set(group, []);
        groups.get(group).push({ field, name });
    }
    return groups;
}

// Keep the canonical property path for controls and use its indexed segments
// only to organise the form. Every field and action belongs to one item or list.
export function settingsCollections(fields) {
    const root = { fields: [], collections: new Map() };
    const collectionAt = (parent, path, name) => {
        if (!parent.collections.has(path)) {
            parent.collections.set(path, { name, actions: [], items: new Map() });
        }
        return parent.collections.get(path);
    };
    for (const field of fields) {
        const segments = field.property.split('.');
        const name = segments.pop();
        let parent = root;
        let path = '';
        for (const segment of segments) {
            const prefix = path ? path + '.' : '';
            path = prefix + segment;
            const indexed = /^(.+)\[(\d+)\]$/.exec(segment);
            if (!indexed) continue;
            const [, collectionName, index] = indexed;
            const collection = collectionAt(parent, prefix + collectionName, collectionName);
            if (!collection.items.has(Number(index))) {
                collection.items.set(Number(index), { path, fields: [], collections: new Map() });
            }
            parent = collection.items.get(Number(index));
        }
        // Scalar collection entries are indexed terminal paths, not object
        // members with a further dot segment.
        const scalarItem = /^(.+)\[(\d+)\]$/.exec(name);
        if (scalarItem) {
            const [, collectionName, index] = scalarItem;
            const collection = collectionAt(parent, path ? path + '.' + collectionName : collectionName, collectionName);
            const itemPath = (path ? path + '.' : '') + name;
            if (!collection.items.has(Number(index))) collection.items.set(Number(index), { path: itemPath, fields: [], collections: new Map() });
            collection.items.get(Number(index)).fields.push(field);
            continue;
        }
        if (segments.length && isStructuralField(field) && ['append-collection', 'reset-collection'].includes(name)) {
            collectionAt(parent, path, segments.at(-1)).actions.push(field);
        } else {
            parent.fields.push(field);
        }
    }
    return root;
}

export function globalSettingSection(property) {
    const match = /^(widget-defaults\.global|widget-defaults\.types\.[^.]+|theme\.presets\.[^.]+)\./.exec(property);
    return match ? match[1] + '.' : '';
}

export function collectionItemName(item) {
    if (item.path.startsWith('decorations.schedule[')) {
        const value = key => item.fields.find(field => field.property === item.path + '.' + key && field.state === 'configured')?.value;
        const theme = value('theme');
        const start = value('start');
        const end = value('end');
        if (theme && start && end) return theme.charAt(0).toUpperCase() + theme.slice(1) + ' · ' + start + '–' + end;
    }
    for (const key of ['title', 'name', 'label', 'alias', 'shortcut', 'timezone', 'symbol', 'value']) {
        const field = item.fields.find(field => field.property === item.path + '.' + key);
        if (field?.state === 'redacted' || field?.state === 'source ambiguous' || field?.state === 'default') continue;
        if (typeof field?.value === 'string' && field.value.trim()) return field.value.trim();
    }
    // Only use already exposed, non-secret scalar values with a known display
    // shape. In particular, never promote URLs, paths or arbitrary text.
    const scalar = item.fields.find(field => field.property === item.path && field.state === 'configured');
    if (['integer', 'decimal'].includes(scalar?.kind) && Number.isFinite(scalar.value)) return String(scalar.value);
    if (scalar?.kind === 'color' && typeof scalar.value === 'string' && /^#[0-9a-f]{3,8}$/i.test(scalar.value)) return scalar.value;
}

// The inspector projection retains all page/column/widget indexes and flattens
// only the synthetic "Child widgets" section around nested widgets.
export function editorFieldKey(field, snapshot) {
    if (!/^[a-z][a-z0-9-]*(?:\[\d+\])?(?:\.[a-zA-Z0-9][a-zA-Z0-9_-]*(?:\[\d+\])?)*$/.test(field.property) || !fieldKind(field)) return undefined;
    if (['group-siblings', 'duplicate-dashboard', 'duplicate-widget', 'duplicate-item',
        'duplicate-page', 'duplicate-widget-to', 'move-to-column', 'move-widgets-to'].includes(field.property) ||
        (snapshot.dashboards?.[field.dashboard]?.label === 'Default' &&
            ['add-existing-page', 'remove-dashboard'].includes(field.property))) return undefined;
    if (field.scope === 'root-page-file') {
        return Number.isSafeInteger(field.includeReference) && field.includeReference > 1 ?
            'root-file.' + field.includeReference + ':' + field.property : undefined;
    }
    if (field.scope === 'global') {
        const scope = field.property.startsWith('theme.presets.') ? 'theme-presets' : field.property.split('.', 1)[0];
        const index = snapshot.global?.findIndex(node => node.scope === scope);
        return index >= 0 ? 'global.' + index + ':' + field.property : undefined;
    }
    if (field.scope === 'footer') {
        const index = snapshot.global?.findIndex(node => node.scope === 'footer-' + field.region);
        return index >= 0 && (field.widgets?.length || ['append-widget', 'append-provider-profile'].includes(field.property))
            ? 'global.' + [index, ...(field.widgets ?? [])].join('.') + ':' + field.property : undefined;
    }
    if (field.scope === 'dashboard-layout') {
        if (!snapshot.dashboards?.[field.dashboard]) return undefined;
        if (field.options) field.optionLabels = Object.fromEntries(field.options.map(index => [index, snapshot.pages[index]?.label ?? index]));
        return 'dashboard-tools.' + field.dashboard + ':' + field.property;
    }
    const page = snapshot.pages[field.page];
    if (!page) return undefined;
    const key = 'page.' + field.page;
    if (field.dashboard !== undefined) {
        return snapshot.dashboards?.[field.dashboard]?.pages.includes(field.page) && isStructuralField(field)
            ? 'dashboard.' + field.dashboard + '.' + key + ':' + field.property : undefined;
    }
    if (field.scope === 'column') {
        return page.children?.[field.column + 1] ? key + '.' + (field.column + 1) + ':' + field.property : undefined;
    }
    if (!field.region) {
        if (field.property.startsWith('theme.')) {
            const theme = page.children?.findIndex(node => node.scope === 'page-theme');
            return theme >= 0 ? key + '.' + theme + ':' + field.property : undefined;
        }
        return key + ':' + field.property;
    }
    if (!field.widgets?.length && !['append-widget', 'append-provider-profile'].includes(field.property)) return undefined;
    let region;
    switch (field.region) {
    case 'head-widgets': region = 0; break;
    case 'bottom-widgets': region = page.children?.findIndex(node => node.label === 'Bottom widgets'); break;
    case 'widgets': region = field.column + 1; break;
    }
    if (!(region >= 0) || !page.children?.[region]) return undefined;
    return key + '.' + [region, ...(field.widgets ?? [])].join('.') + ':' + field.property;
}

const validatedTextKinds = new Set([
    'display-title', 'duration', 'color', 'icon', 'timezone', 'cron',
    'decoration-icon', 'asset-image', 'search-shortcut-url', 'market-link-template',
    'search-bang-template', 'search-engine-template', 'hacker-news-comments-template',
    'reddit-comments-template', 'video-link-template',
]);

function fieldKind(field) {
    if (field.kind === 'profile-choice') {
        return typeof field.value === 'string' && Array.isArray(field.options) ? 'enum' : undefined;
    }
    if (field.value === null && field.state === 'default') {
        if (['text', 'docker-label-flag'].includes(field.kind) && Array.isArray(field.options) && field.options.length) return 'enum';
        if (['boolean', 'integer', 'decimal', 'text'].includes(field.kind)) return field.kind;
        if (validatedTextKinds.has(field.kind)) return 'text';
        if (field.kind === 'url') return 'url';
    }
    if (validatedTextKinds.has(field.kind)) return typeof field.value === 'string' ? 'text' : undefined;
    switch (field.kind) {
    case 'action': return typeof field.value === 'boolean' ? 'action' : undefined;
    case 'add-widget':
    case 'move-column': return field.value === '' && Array.isArray(field.options) ? 'enum' : undefined;
    case 'template':
    case 'add-item': return field.value === '' ? 'text' : undefined;
    case 'boolean': return typeof field.value === 'boolean' ? 'boolean' : undefined;
    case 'integer': return Number.isSafeInteger(field.value) ? 'integer' : undefined;
    case 'decimal': return Number.isFinite(field.value) ? 'decimal' : undefined;
    case 'url': return typeof field.value === 'string' ? 'url' : undefined;
    case 'docker-label-flag':
    case 'text':
        if (typeof field.value !== 'string') return undefined;
        if (!field.options) return 'text';
        return Array.isArray(field.options) && (field.value === '' || field.options.includes(field.value)) ? 'enum' : undefined;
    }
}

export function createInspectorEditor({ endpoint, find, render, reload, focusSelection, create, selectionLabel, contextScope, describeSource, sharedDashboardLabels,
    draftChanged, markDraftChanges, describeSelection }) {
    if (!endpoint) return {
        snapshot() {}, navigate() {}, reset() {}, finishRefresh() {}, control() {}, alternateFields() { return []; }, enumerationIncomplete() { return false; }, blocksRefresh() { return false; },
        dashboardRemovalBlockedByAccess() { return false; },
    };
    const bar = find('edit-bar');
    const status = find('edit-status');
    const limits = find('edit-limits');
    const mode = find('mode');
    const pendingCount = find('pending-count');
    const apply = find('apply');
    const discard = find('discard');
    const retryControls = find('retry-controls');
    const discardDialog = find('discard-dialog');
    const undo = find('undo');
    const redo = find('redo');
    const check = find('check');
    const refresh = find('refresh');
    const review = find('review');
    const reviewSubmit = find('review-submit');
    const reviewImpact = find('review-impact');
    const reviewConfirm = find('review-confirm');
    const library = find('library');
    const librarySearch = find('library-search');
    const libraryCategory = find('library-category');
    const libraryCategoryLabel = find('library-category-label');
    const libraryList = find('library-list');
    let capability, pending, blocked, busy, message, timer;
    let epoch = 0;
    let snapshotResult, loadedScope, desiredScope, scopeLoad;
    let loading = false;
    let refreshing = false;
    let paused = false;
    let expired = false;
    let structuralChange;
    const fields = new Map();
    const fieldsByNode = new Map();
    const draft = new Map();
    const past = [];
    const future = [];
    let libraryChoice, includeChoice;
    const includeDialog = find('include-dialog');
    const includeInput = find('include-name');


    function changeDraft(handle, next) {
        if (!canMutate()) return;
        const previous = draft.get(handle);
        if (previous === next || previous && next && previous.reset === next.reset &&
            JSON.stringify(previous.value) === JSON.stringify(next.value)) return;
        past.push([...draft]);
        if (past.length > 32) past.shift();
        future.length = 0;
        if (next === undefined) draft.delete(handle);
        else draft.set(handle, next);
    }

    function restoreDraft(from, to) {
        if (!from.length || !canMutate()) return;
        to.push([...draft]);
        const restored = from.pop();
        draft.clear();
        for (const [handle, change] of restored) draft.set(handle, change);
        message = draft.size ? '' : 'No staged changes.';
        render();
        update();
        if (globalThis.document?.activeElement === globalThis.document?.body) focusSelection();
    }

    function protectDraft(event) {
        event.preventDefault();
        event.returnValue = true;
    }

    function draftFiles() {
        return new Set([...draft.values()].map(change => change.field.file));
    }

    function blocksRefresh() {
        return refreshing || loading || busy || draft.size > 0;
    }

    function canMutate() {
        return !refreshing && !loading && !busy && !paused && !blocked && !pending &&
            Date.parse(capability?.expires) > Date.now();
    }

    function enumerationIncomplete() {
        const enumeration = capability?.enumeration;
        return enumeration?.selectorLimit === true || enumeration?.fieldLimit === true;
    }

    function update() {
        const editable = capability && (fields.size || draft.size) && !paused && !blocked && !pending;
        const verifying = refreshing || loading;
        mode.textContent = refreshing ? 'Refreshing' : loading ? 'Loading' : paused ? 'Editing paused' : editable ? 'Editable' : expired ? 'Read only · Session expired' : 'Read only';
        mode.dataset.display = verifying ? 'refreshing' : editable ? 'editable' : expired ? 'expired' : 'status';
        mode.dataset.editorScope = verifying ? '' : loadedScope ?? '';
        pendingCount.hidden = !draft.size;
        pendingCount.textContent = draft.size ? draft.size + (draft.size === 1 ? ' pending change' : ' pending changes') : '';
        limits.hidden = loading || !enumerationIncomplete();
        limits.textContent = limits.hidden ? '' :
            'Editing options are incomplete because this configuration context reached an editor enumeration limit. Shown controls are available. Other controls may not have been checked.';
        bar.hidden = !loading && !draft.size && !future.length && !pending && !blocked && !message;
        const controlsAvailable = canMutate();
        undo.disabled = !past.length || !controlsAvailable;
        redo.disabled = !future.length || !controlsAvailable;
        if (draft.size) globalThis.addEventListener?.('beforeunload', protectDraft);
        else globalThis.removeEventListener?.('beforeunload', protectDraft);
        apply.hidden = !editable || !draft.size;
        discard.hidden = !(editable || paused) || !draft.size;
        retryControls.hidden = !paused;
        retryControls.disabled = verifying || busy;
        check.hidden = !pending || Boolean(blocked);
        apply.disabled = !controlsAvailable || !draft.size;
        discard.disabled = verifying || busy || !draft.size;
        check.disabled = verifying || Boolean(busy);
        refresh.disabled = blocksRefresh();
        for (const trigger of find('content').querySelectorAll('[data-editor-menu]')) {
            trigger.disabled = !controlsAvailable;
        }
        const stagedAction = isStructuralField(draft.values().next().value?.field);
        const files = draftFiles();
        const controls = [...find('content').querySelectorAll('[data-editor-handle]'),
            ...find('item-actions').querySelectorAll('[data-editor-handle]')];
        for (const input of controls) {
            input.disabled = !controlsAvailable || (files.size >= maxFiles && !files.has(input.dataset.editorFile)) ||
                ((stagedAction || input.dataset.editorAction === 'true' || draft.size === maxOperations) &&
                    draft.size > 0 && !draft.has(input.dataset.editorHandle));
            const row = input.closest?.('[data-setting-kind]');
            const staged = row?.querySelector('[data-setting-staged]');
            if (staged) {
                const change = draft.get(input.dataset.editorHandle);
                staged.hidden = !change;
                staged.textContent = change?.reset ? 'Reset staged' : 'Change staged';
            }
        }
        const staged = draft.values().next().value;
        const change = isStructuralField(staged?.field) ? staged : undefined;
        const visibleChange = paused ? undefined : change;
        if (visibleChange !== structuralChange) {
            structuralChange = visibleChange;
            draftChanged?.(visibleChange);
        }
        markDraftChanges?.(new Set(paused ? [] : [...draft.values()].map(item => item.key)));
        const draftStatus = !staged ? (message ? '' : 'No staged changes.')
            : stagedAction ? staged.label + ' staged. Apply or discard it to make other edits.'
                : draft.size === maxOperations ? draft.size + ' changes staged. Apply or discard to stage more.'
            : draft.size + (draft.size === 1 ? ' change staged across ' : ' changes staged across ') + files.size + (files.size === 1 ? ' source.' : ' sources.');
        status.textContent = loading ? 'Loading editing controls…' : [message, editable && draftStatus].filter(Boolean).join(' ');
    }

    function closeMutationDialogs() {
        for (const dialog of [review, discardDialog, library, includeDialog]) {
            if (dialog.open) dialog.close();
        }
        libraryChoice = includeChoice = undefined;
    }

    function clearCapability() {
        closeMutationDialogs();
        paused = false;
        capability = loadedScope = undefined;
        fields.clear();
        fieldsByNode.clear();
        draft.clear();
        past.length = future.length = 0;
        clearTimeout(timer);
    }

    function reset(accessLost = false, snapshotRefresh = false) {
        epoch++;
        snapshotResult = desiredScope = scopeLoad = undefined;
        loading = expired = false;
        refreshing = snapshotRefresh;
        clearCapability();
        if (accessLost) {
            pending = blocked = message = undefined;
        } else if (!pending && !blocked) {
            message = '';
        }
        update();
    }

    function finishRefresh() {
        refreshing = false;
        update();
    }

    // Only the active context is displayed. Keep staged operations and their
    // exact opaque handles across navigation; serialize requests so an older
    // response cannot evict handles from a newer context on the server.
    function navigate(retry = false) {
        if (!contextScope || !snapshotResult || pending || blocked) return;
        desiredScope = contextScope();
        if (scopeLoad) return scopeLoad;
        if (paused && !retry) return;
        if (!paused && capability && loadedScope === desiredScope) return;
        // Only current draft handles are retained by the server during a scope
        // change. Do not restore history that could include evicted handles.
        const historyUnavailable = Boolean(draft.size && (past.length || future.length));
        past.length = future.length = 0;
        const current = ++epoch;
        loading = true;
        closeMutationDialogs();
        fields.clear();
        fieldsByNode.clear();
        render();
        update();
        scopeLoad = (async () => {
            while (current === epoch && (paused || !capability || loadedScope !== desiredScope)) {
                const scope = desiredScope;
                if (!await requestCapability(snapshotResult, current, scope) || current !== epoch) break;
                loadedScope = scope;
            }
            if (current === epoch && !paused && draft.size && capability) {
                const retained = retry ? 'Editing resumed. Review the retained draft before applying.' : historyUnavailable ?
                    'Draft retained. Undo and Redo are scoped to this view. Remove individual changes in Review.' : '';
                message = [retained, message].filter(Boolean).join(' ');
            }
        })().finally(() => {
            if (current !== epoch) return;
            scopeLoad = undefined;
            loading = false;
            refreshing = false;
            render();
            update();
        });
        return scopeLoad;
    }

    async function snapshot(result) {
        if (blocked || pending || result.rejected) return;
        if (contextScope) {
            snapshotResult = result;
            return navigate();
        }
        const current = ++epoch;
        await requestCapability(result, current);
        if (current === epoch) {
            render();
            update();
        }
    }

    function capabilityFailure(text, scoped, retryable = false) {
        if (scoped) {
            const staged = draft.size;
            if (retryable) {
                paused = true;
                if (staged) text += ' Your draft is retained. Retry editing or discard the draft.';
            } else {
                clearCapability();
                if (staged) text += ' The draft could not be verified and was cleared. Review and stage the changes again.';
            }
        }
        message = text;
        return false;
    }

    async function requestCapability(result, current, scope) {
        const scoped = scope !== undefined;
        const prior = capability;
        const query = new URLSearchParams();
        const headers = {};
        if (scoped) {
            query.set('scope', scope);
            if (prior) {
                headers['X-Glance-Config-Base'] = prior.revision;
                if (draft.size) headers['X-Glance-Config-Retain'] = [...draft.keys()].join(',');
            }
        }
        try {
            const response = await fetch(endpoint + (scoped ? '?' + query : ''), { cache: 'no-store', credentials: 'same-origin', headers, signal: AbortSignal.timeout(30000) });
            if (current !== epoch) return false;
            if (!response.ok) {
                switch (response.status) {
                case 401:
                case 403:
                case 404:
                    return capabilityFailure('Editing access changed. Sign in or refresh the workspace.', scoped);
                case 409:
                    return capabilityFailure('Editing needs a current snapshot with verifiable sources. Refresh and review the configuration.', scoped);
                case 422:
                    return capabilityFailure('Editing requires a configuration that passes strict validation.', scoped);
                default:
                    return capabilityFailure('Editing is unavailable. Retry editing or refresh the workspace.', scoped,
                        response.status === 429 || response.status >= 500);
                }
            }
            const data = await response.json();
            if (current !== epoch) return false;
            const expires = Date.parse(data.expires);
            if (data.snapshotRevision !== result.revision || !(expires > Date.now()) ||
                !Array.isArray(data.fields) || typeof data.revision !== 'string' || typeof data.csrf !== 'string' ||
                (scoped && data.scope !== scope) ||
                (scoped && prior && (data.revision !== prior.revision || data.csrf !== prior.csrf))) {
                return capabilityFailure('Editing could not verify the current snapshot. Refresh the workspace.', scoped);
            }
            capability = data;
            paused = false;
            fields.clear();
            fieldsByNode.clear();
            message = '';
            for (const field of data.fields) {
                const key = editorFieldKey(field, result.snapshot);
                if (!key) continue;
                fields.set(key, field);
                const node = key.slice(0, key.lastIndexOf(':'));
                if (!fieldsByNode.has(node)) fieldsByNode.set(node, []);
                fieldsByNode.get(node).push(field);
            }
            if (!fields.size && !enumerationIncomplete()) {
                message = data.fields.length
                    ? 'Writable properties could not be matched to this snapshot.'
                    : data.sourceProven > 0
                        ? 'Supported properties were found, but their source files do not meet the writable filesystem requirements.'
                        : 'No supported edits could be verified for the current configuration.';
            }
            clearTimeout(timer);
            timer = setTimeout(() => {
                if (current !== epoch || pending) return;
                const hadDraft = draft.size > 0;
                reset();
                expired = true;
                message = 'The edit session expired. Refresh to start a new session.';
                if (hadDraft) message += ' Staged changes were discarded. Review and stage them again after refreshing.';
                render();
                update();
            }, expires - Date.now());
            return true;
        } catch {
            if (current !== epoch) return false;
            return capabilityFailure('Unable to load editing controls.', scoped, true);
        }
    }

    function alternateFields(key) {
        if (!capability || loading || paused || blocked || pending) return [];
        return fieldsByNode.get(key) ?? [];
    }

    // This is explanatory metadata for the loaded scope, not permission to
    // stage an operation. A removal still needs a normal issued write handle.
    function dashboardRemovalBlockedByAccess(index) {
        if (!capability || loading || paused || blocked || pending) return false;
        return (capability.scope === 'dashboard:' + index || capability.scope?.startsWith('page:' + index + ':')) &&
            capability.dashboardRemovalBlockedByAccess === true;
    }

    function control(key, label, property, create, context, compact = false, dashboardLabel) {
        const controlKey = key + ':' + property;
        const field = fields.get(controlKey);
        if (!capability || loading || paused || blocked || pending || !field) return undefined;
        const canUseControl = () => canMutate() && fields.get(controlKey) === field;
        const row = create(field.kind === 'template' ? 'div' : 'label', undefined, 'inspector-edit-field');
        const proposed = draft.get(field.handle);
        const value = proposed?.value ?? field.value;
        const newInclude = Array.isArray(value) && value[0] === 'new-include';
        let templateInclude;
        const kind = fieldKind(field);
        const resetLabel = field.scope !== 'global' && field.property.startsWith('theme.') ? 'Use inherited value' : 'Use default';
        const includeFile = field.property.endsWith('extract-include') || field.property.endsWith('attach-include');
        const stage = change => {
            const sharedDashboards = field.optionSharedDashboards?.[change.value];
            const stagedField = sharedDashboards === undefined ? field : { ...field, sharedDashboards };
            const selection = isStructuralField(field) ? describeSelection?.(key, field) : undefined;
            changeDraft(field.handle, { field: stagedField, key, label, context: context ?? selectionLabel?.(field), dashboardLabel, selection, ...change });
        };
        if (includeFile) {
            const trigger = create('button', proposed ? label + ' · ' + proposed.value : label);
            trigger.type = 'button';
            trigger.setAttribute('aria-label', label);
            trigger.dataset.editorHandle = field.handle;
            trigger.dataset.editorFile = field.file;
            trigger.dataset.editorAction = 'true';
            trigger.addEventListener('click', () => {
                if (!canUseControl()) return;
                find('include-heading').textContent = label;
                find('include-help').textContent = field.property.endsWith('attach-include')
                    ? 'Enter a sibling YAML file that already contains the same definition.'
                    : 'Create a sibling YAML file from this definition and reference it here.';
                includeInput.pattern = includeFilename.source;
                includeInput.value = draft.get(field.handle)?.value ?? '';
                includeChoice = filename => {
                    stage({ value: filename });
                    message = '';
                    trigger.textContent = label + ' · ' + filename;
                    update();
                };
                includeDialog.showModal();
            });
            return trigger;
        }
        if (field.kind === 'add-widget') {
            const trigger = create('button');
            const showChoice = staged => {
                const text = staged ? 'Change ' + label.toLowerCase() + ' choice' : label;
                trigger.textContent = compact ? (staged ? '…' : '+') : /^(Add|Reference) /.test(label) && !staged ? '+ ' + text : text;
                trigger.setAttribute('aria-label', text);
                trigger.title = text;
            };
            showChoice(Boolean(proposed));
            trigger.type = 'button';
            trigger.dataset.editorAction = 'true';
            trigger.dataset.editorHandle = field.handle;
            trigger.dataset.editorFile = field.file;
            trigger.addEventListener('click', () => {
                if (!canUseControl()) return;
                libraryChoice = { field, label, choose: choice => {
                    if (!canUseControl()) return;
                    stage({ value: choice });
                    if (field.catalog === 'widget' || field.catalog === 'micro') {
                        const creation = Array.isArray(choice) && choice[0] === 'new-include' ? choice[2] : choice;
                        const type = Array.isArray(creation) ? creation[0] : creation;
                        if (field.options.includes(type)) rememberWidget(type);
                    }
                    message = '';
                    update();
                    library.close();
                    showChoice(true);
                }};
                const searchLabel = find('library-search-label');
                find('library-heading').textContent = field.creationFields ? label :
                    field.catalog === 'widget-defaults' ? label : field.catalog === 'micro' ? 'Micro-widget library' : 'Widget library';
                searchLabel.textContent = field.catalog === 'widget-defaults' ? 'Find a widget type' : field.catalog === 'micro' ? 'Search micro-widgets' : 'Search widgets';
                librarySearch.value = '';
                configureCategories(field);
                searchLabel.hidden = librarySearch.hidden = field.options.length === 1;
                const formContext = ['create-dashboard', 'add-page-include'].includes(field.property) ? '' : context;
                find('library-context').textContent = formContext ?? '';
                find('library-context').hidden = !formContext;
                showLibraryForm(false);
                populateLibrary();
                if (field.options.length === 1) configureCreation(field.options[0]);
                library.showModal();
                if (field.options.length === 1 && !find('library-form-heading').hidden) find('library-form-heading').focus();
            });
            return trigger;
        }
        if (kind === 'action') {
            const glyph = {
                'move-up': '↑', 'move-down': '↓', 'move-page-up': '↑', 'move-page-down': '↓',
                'move-dashboard-up': '↑', 'move-dashboard-down': '↓',
                'move-column-left': '←', 'move-column-right': '→',
                'remove-item': '−', 'remove-widget': '−', 'remove-column': '−', 'remove-page': '−',
                'remove-from-dashboard': '−', 'remove-dashboard': '−',
                'duplicate-widget': '⧉', 'duplicate-item': '⧉',
            }[property.split('.').at(-1)];
            const action = create('button');
            const showAction = staged => {
                const text = staged ? 'Undo ' + label.toLowerCase() : label;
                action.textContent = !staged && glyph ? (compact ? glyph : glyph + ' ' + text) : text;
                action.setAttribute('aria-label', text);
                action.title = text;
            };
            showAction(Boolean(proposed));
            action.type = 'button';
            action.dataset.editorAction = 'true';
            action.dataset.editorHandle = field.handle;
            action.dataset.editorFile = field.file;
            action.addEventListener('click', () => {
                if (!canUseControl()) return;
                if (draft.has(field.handle)) changeDraft(field.handle);
                else if (!draft.size) stage({ value: true });
                showAction(draft.has(field.handle));
                message = '';
                update();
            });
            return action;
        }
        const input = create(kind === 'enum' ? 'select' : field.kind === 'template' ? 'textarea' : 'input');
        input.setAttribute('aria-label', label);
        input.dataset.editorHandle = field.handle;
        input.dataset.editorFile = field.file;
        if (isStructuralField(field)) input.dataset.editorAction = 'true';
        const booleanState = kind === 'boolean' ? create('span') : undefined;
        if (booleanState) {
            const usingDefault = proposed?.reset || (!proposed && field.state === 'default');
            input.type = 'checkbox';
            row.classList?.add('inspector-checkbox-label');
            input.checked = !proposed?.reset && value === true;
            // The effective default may be a known boolean, but it is still
            // an omitted override. Keep its mixed state distinct from explicit values.
            input.indeterminate = value === null || Boolean(usingDefault);
            booleanState.textContent = usingDefault ? resetLabel : input.checked ? 'Enabled' : 'Disabled';
            row.append(input, booleanState);
        } else if (kind === 'enum') {
            if (isStructuralField(field) || value === null || value === '') {
                const placeholder = create('option', label);
                placeholder.value = '';
                input.append(placeholder);
            }
            for (const optionValue of field.options) {
                const label = field.property === 'change-column-sizes' ? optionValue.replaceAll(',', ' / ') : optionValue;
                const caption = field.optionLabels?.[optionValue] ?? label[0].toUpperCase() + label.slice(1);
                const option = create('option', caption);
                option.value = optionValue;
                input.append(option);
            }
            input.value = value ?? '';
            row.append(input);
        } else if (field.kind === 'template') {
            input.rows = 5;
            input.maxLength = 8192;
            input.spellcheck = false;
            input.placeholder = '<p>Dashboard content</p>';
            input.value = newInclude ? value[2] : value;
            row.append(input);
            if (field.createInclude) {
                const storage = create('details', undefined, 'inspector-template-file');
                storage.append(create('summary', 'Save replacement in a new include'));
                storage.open = newInclude;
                templateInclude = includeFilenameField(storage);
                templateInclude.value = newInclude ? value[1] : '';
                storage.append(create('small', 'Leave blank to replace the content at its current location.'));
                row.append(storage);
            }
        } else {
            input.type = ['text', 'url'].includes(kind) ? kind : 'number';
            if (['text', 'url'].includes(kind)) input.maxLength = 160;
            else input.step = kind === 'integer' ? '1' : 'any';
            input.value = value ?? '';
            if (field.kind === 'duration') input.placeholder = '15m';
            if (field.kind === 'color') input.placeholder = '240 8 9';
            if (field.kind === 'icon' || field.kind === 'decoration-icon') input.placeholder = 'mdi:home';
            if (field.kind === 'asset-image') input.placeholder = '/assets/background.png';
            if (field.kind === 'cron') input.placeholder = '15 6 * * *';
            if (field.kind === 'search-shortcut-url') input.placeholder = '/dashboard or https://example.org';
            if (field.kind === 'market-link-template') input.placeholder = 'https://example.org/chart/{SYMBOL}';
            if (field.kind === 'add-item') input.placeholder = label;
            row.append(input);
        }
        const icon = field.kind === 'icon' ? localIconPreview(value, endpoint) : undefined;
        if (icon) {
            const preview = create(icon.src ? 'img' : 'span', icon.text, 'inspector-icon-preview');
            preview.setAttribute('aria-hidden', 'true');
            if (icon.src) {
                preview.alt = '';
                preview.src = icon.src;
            }
            row.prepend(preview);
        }
        const reset = field.canReset ? create('button') : undefined;
        const labelReset = () => {
            const removing = draft.get(field.handle)?.reset;
            const description = (removing ? 'Keep override' : resetLabel) + ' for ' + label;
            reset.textContent = removing ? 'Keep override' : '↶';
            reset.setAttribute('aria-label', description);
            reset.title = description;
            reset.dataset.resetStaged = String(Boolean(removing));
        };
        const stageInput = () => {
            if (!canUseControl()) return;
            const numeric = kind === 'integer' || kind === 'decimal';
            const next = kind === 'boolean' ? input.checked : numeric ? input.valueAsNumber : input.value;
            if (numeric && (!Number.isFinite(next) || (kind === 'integer' && !Number.isSafeInteger(next)))) {
                input.value = draft.get(field.handle)?.value ?? field.value;
                message = 'Enter a valid ' + (kind === 'integer' ? 'whole number.' : 'number.');
                update();
                return;
            }
            const filename = templateInclude?.value ?? '';
            if (filename && !includeFilename.test(filename)) {
                changeDraft(field.handle);
                message = 'Enter a filename in this source directory ending in .yml or .yaml.';
                update();
                return;
            }
            if (next === field.value && field.state !== 'default') changeDraft(field.handle);
            else stage({ value: filename ? ['new-include', filename, next] : next });
            if (booleanState) booleanState.textContent = input.checked ? 'Enabled' : 'Disabled';
            if (reset) labelReset();
            message = '';
            update();
        };
        input.addEventListener(['add-item', 'template'].includes(field.kind) ? 'input' : 'change', stageInput);
        templateInclude?.addEventListener('input', stageInput);
        if (!reset) return row;
        const wrapper = create('div', undefined, 'inspector-edit-property');
        reset.type = 'button';
        reset.dataset.editorHandle = field.handle;
        reset.dataset.editorFile = field.file;
        reset.dataset.editorReset = '';
        labelReset();
        reset.addEventListener('click', () => {
            if (!canUseControl()) return;
            const removing = draft.get(field.handle)?.reset;
            if (removing) changeDraft(field.handle);
            else stage({ reset: true });
            message = removing ? '' : 'Override will be removed on Apply.';
            render();
            update();
            [...find('content').querySelectorAll('[data-editor-reset]')]
                .find(button => button.dataset.editorHandle === field.handle)?.focus();
        });
        wrapper.append(row, reset);
        return wrapper;
    }

    function loseEditorAccess() {
        pending = undefined;
        clearCapability();
        message = 'Editing access changed. Sign in or refresh the snapshot.';
        // The independent inspector request determines whether the view
        // may remain on screen.
        return reload({ message });
    }

    async function finish(result) {
        switch (result.outcome) {
        case 'activated':
        case 'no-change': {
            // Scalar updates to existing indexed members can change their
            // display labels without changing their collection coordinates.
            // Never use this shortcut for insertion, removal, or reordering.
            const preserveCollectionCoordinates = draft.size > 0 && [...draft.values()].every(({ field, reset }) =>
                !isStructuralField(field) && !reset && /\[\d+\]/.test(field.property));
            pending = undefined;
            clearCapability();
            message = '';
            await reload({
                preserveRevision: result.revision,
                ...(preserveCollectionCoordinates ? { preserveCollectionCoordinates: true } : {}),
                message: result.outcome === 'activated' ? 'Changes applied.' : 'No configuration changes were needed.',
            });
            focusSelection();
            return;
        }
        case 'busy':
            pending = undefined;
            clearCapability();
            await reload({ message: 'No changes were applied. Too many recent Apply operations. Wait for earlier transaction receipts to expire (up to 10 minutes), then stage changes again.' });
            focusSelection();
            return;
        case 'rejected': {
            const retry = result.reason === 'restricted-template'
                ? 'Template rejected. Use permitted markup and only the JSON paths granted for this widget.'
                : result.reason === 'include-source'
                    ? 'Include rejected. Enter a safe sibling filename with an equivalent definition when attaching.'
                    : '';
            if (retry && capability && Date.parse(capability.expires) > Date.now()) {
                pending = undefined;
                message = retry + ' Your draft is still staged.';
                render();
                update();
                status.focus();
                return;
            }
        }
            // Fall through to reload when a rejection cannot be retried.
        case 'conflict':
        case 'unavailable':
            pending = undefined;
            clearCapability();
            await reload({ message: result.outcome === 'conflict'
                ? 'Configuration changed. Review the refreshed snapshot and stage changes again.'
                : result.reason === 'restricted-template'
                    ? 'The template was rejected. Use permitted markup and only the JSON paths granted for this widget.'
                    : result.reason === 'include-source'
                        ? 'The include was rejected. Use a safe sibling filename and an independently verified, equivalent fragment when attaching.'
                        : 'The edit was rejected. Review the refreshed configuration before trying again.' });
            focusSelection();
            return;
        case 'persisted-inactive':
        case 'uncertain':
            blocked = true;
            message = result.outcome === 'uncertain'
                ? 'Glance could not verify the final result. Review recovery on the server before editing again.'
                : 'Configuration was written, but Glance did not activate it. Review recovery on the server before editing again.';
            update();
            status.focus();
            return;
        default:
            message = 'Apply is still unresolved. Check its status before making another edit.';
            update();
            status.focus();
        }
    }

    async function checkStatus() {
        if (!pending || blocked || busy || refreshing || loading) return;
        busy = true;
        update();
        try {
            const response = await fetch(endpoint + '/transactions/' + pending, {
                cache: 'no-store', credentials: 'same-origin',
            });
            if ([401, 403].includes(response.status)) await loseEditorAccess();
            else if (response.ok) await finish(await response.json());
            else await finish({});
        } catch {
            await finish({});
        } finally {
            busy = false;
            update();
        }
    }

    function showLibraryForm(active) {
        library.dataset.step = active ? 'settings' : 'types';
        find('library-form-heading').hidden = !active || Boolean(libraryChoice?.field.creationFields);
        find('library-back').hidden = !active || libraryChoice.field.options.length <= 1;
        find('library-submit').hidden = !active;
        libraryCategory.hidden = libraryCategoryLabel.hidden = active || libraryCategory.childElementCount <= 1;
    }

    function configureCategories(field) {
        const grouped = ['widget', 'micro'].includes(field.catalog);
        const available = new Set(grouped ? field.options.map(widgetCategory) : []);
        libraryCategory.replaceChildren(...['All categories', ...widgetCategories.map(([name]) => name), 'More widgets']
            .filter(name => name === 'All categories' || available.has(name))
            .map(name => {
                const option = create('option', name);
                option.value = name === 'All categories' ? '' : name;
                return option;
            }));
        libraryCategory.value = '';
    }

    function populateLibrary() {
        libraryList.replaceChildren();
        if (!libraryChoice) return;
        const filter = librarySearch.value.trim().toLowerCase();
        const { field } = libraryChoice;
        const grouped = field.catalog === 'widget' || field.catalog === 'micro';
        const category = libraryCategory.value;
        const recent = grouped && !filter && !category ? readRecentWidgets().filter(value => field.options.includes(value)) : [];
        const categories = new Map();
        const categoryOrder = widgetCategories.map(([name]) => name).concat('More widgets');
        const available = field.options.filter(value => !recent.includes(value));
        if (grouped) available.sort((left, right) => categoryOrder.indexOf(widgetCategory(left)) - categoryOrder.indexOf(widgetCategory(right)));
        const ordered = [...recent, ...available];
        const schema = new Map(snapshotResult?.snapshot?.schema?.filter(type => type.kind === field.catalog)
            .map(type => [type.type, type.description]));
        for (const value of ordered) {
            if (category && widgetCategory(value) !== category) continue;
            const description = grouped && schema.get(value);
            if (![value.replaceAll('-', ' '), value, description].some(text => text && text.toLowerCase().includes(filter))) continue;
            const title = grouped || field.catalog === 'widget-defaults' ? widgetDisplayLabel(value, true) :
                value.split('-').map(part => part[0].toUpperCase() + part.slice(1)).join(' ');
            const item = create('button', title, 'inspector-library-item');
            item.type = 'button';
            if (description) {
                item.setAttribute('aria-label', title);
                item.setAttribute('aria-description', description);
                item.append(create('small', description, 'inspector-library-description'));
            }
            item.addEventListener('click', () => configureCreation(value));
            if (grouped) {
                const title = recent.includes(value) ? 'Recently used' : widgetCategory(value);
                if (!categories.has(title)) {
                    const section = create('section', undefined, 'inspector-library-category');
                    section.append(create('h3', title));
                    categories.set(title, section);
                    libraryList.append(section);
                }
                categories.get(title).append(item);
            } else libraryList.append(item);
        }
        if (!libraryList.childElementCount) libraryList.append(create('p', 'No matching widgets.'));
    }

    function includeFilenameField(container) {
        const group = create('div', undefined, 'inspector-include-field');
        group.append(create('span', 'New include filename (optional)'));
        const input = create('input');
        input.type = 'text';
        input.setAttribute('aria-label', 'New include filename (optional)');
        input.placeholder = 'example.yml';
        input.maxLength = 85;
        input.pattern = includeFilename.source;
        input.autocomplete = 'off';
        input.spellcheck = false;
        group.append(input);
        container.append(group);
        return input;
    }

    function renderDashboardInitialPage(field, form) {
        const pageLabels = dashboardInitialPageLabels(snapshotResult?.snapshot?.pages ?? []);
        const options = {};
        if (field.initialPages?.length) options.existing = 'Use existing page';
        if (field.initialLayouts?.length) options.new = 'Create new page';
        const mode = renderCreationFields([{
            name: 'initial-page', label: 'Initial page', kind: 'text', required: true,
            options: Object.keys(options), optionLabels: options, placeholder: 'Choose an initial page',
        }], form);
        const details = create('div', undefined, 'inspector-creation-nested');
        form.append(details);
        let selection;
        mode.firstRequired.addEventListener('change', () => {
            details.replaceChildren();
            selection = undefined;
            if (mode.firstRequired.value === 'existing') {
                const optionLabels = Object.fromEntries(field.initialPages.map(index => [index, pageLabels[index]]));
                details.append(create('p', 'The new dashboard will share this page. Changes to the page appear on every dashboard that uses it.', 'inspector-muted'));
                selection = renderCreationFields([{
                    name: 'page', label: 'Existing page', kind: 'text', required: true,
                    options: field.initialPages, optionLabels, placeholder: 'Select an existing page',
                }], details);
            } else if (mode.firstRequired.value === 'new') {
                const optionLabels = Object.fromEntries(field.initialLayouts.map(layout => [layout, columnLayoutLabel(layout)]));
                selection = renderCreationFields([
                    { name: 'page-name', label: 'New page name', kind: 'text', required: true },
                    { name: 'columns', label: 'Initial column layout', kind: 'text', required: true, options: field.initialLayouts, optionLabels, placeholder: 'Select a column layout' },
                ], details);
            }
        });
        return () => {
            const values = selection?.collect();
            return values ? [...mode.collect(), ...values] : null;
        };
    }

    function configureCreation(kind) {
        const choice = libraryChoice;
        if (!choice || !canMutate()) return;
        if (!choice.field.catalog && !choice.field.creationFields) {
            choice.choose(kind);
            return;
        }
        const metadata = choice.field.creationFields ?? capability.creation?.[choice.field.catalog + ':' + kind] ?? [];
        libraryList.replaceChildren();
        find('library-search-label').hidden = librarySearch.hidden = true;
        showLibraryForm(true);
        const formHeading = find('library-form-heading');
        formHeading.textContent = 'Configure ' + (['rss', 'custom-api', 'dns-stats'].includes(kind) ?
            widgetDisplayLabel(kind) : kind.replaceAll('-', ' '));
        const form = create('form', undefined, 'inspector-creation-form');
        form.id = 'inspector-create-form';
        if (choice.field.catalog === 'widget-defaults') {
            form.append(create('p', 'Select at least one setting. The available settings depend on the widget type.', 'inspector-muted'));
        }
        // Each nested form emits the same name/value pairs as the root.
        // Optional containers are disabled until explicitly included, so
        // required child inputs never force an omitted parent into YAML.
        const mainFields = new Set();
        if (['widget', 'micro'].includes(choice.field.catalog) && !choice.field.creationFields) {
            mainFields.add('title');
            const collection = metadata.find(field => !field.required && ['collection', 'widget-list', 'named-list'].includes(field.kind));
            if (collection) mainFields.add(collection.name);
        }
        const fields = renderCreationFields(metadata, form, 0, mainFields);
        const initialPage = choice.field.property === 'create-dashboard' && renderDashboardInitialPage(choice.field, form);
        let include;
        if (choice.field.createInclude) {
            const storage = create('details', undefined, 'inspector-creation-storage');
            storage.append(create('summary', 'Save in a separate YAML file'));
            include = includeFilenameField(storage);
            form.append(storage);
            include.addEventListener('invalid', () => { storage.open = true; });
        }
        const submit = find('library-submit');
        submit.textContent = stagedFormLabel(choice.field.property);
        form.addEventListener('submit', event => {
            event.preventDefault();
            if (!library.open || libraryChoice !== choice || !canMutate()) return;
            const values = fields.collect();
            const page = initialPage ? initialPage() : [];
            if (values !== null && page !== null && (choice.field.catalog !== 'widget-defaults' || values.length)) {
                const creation = [kind, ...values, ...page];
                choice.choose(include?.value ? ['new-include', include.value, creation] : creation);
            }
        });
        const requiresNamedSettings = choice.field.property.endsWith('.add-named-entry');
        const updateSubmit = () => {
            submit.disabled = fields.unavailable || requiresNamedSettings && !fields.collect()?.length;
        };
        if (requiresNamedSettings) {
            form.addEventListener('input', updateSubmit);
            form.addEventListener('change', updateSubmit);
        }
        updateSubmit();
        libraryList.append(form);
        (fields.firstRequired ?? (formHeading.hidden ? submit : formHeading)).focus();
    }

    function renderCreationFields(metadata, container, depth = 0, mainFields) {
        const optional = create('details');
        optional.append(create('summary', 'Optional settings'));
        const fields = [];
        let firstRequired;
        let unavailable = false;
        for (const field of metadata) {
            const labelText = (field.label ?? field.name.replaceAll('-', ' ')) + (field.required ? ' (required)' : '');
            const featured = !field.required && mainFields?.has(field.name);
            const optionalSection = featured ? container : optional;
            if (field.kind === 'unavailable') {
                container.append(create('p', labelText + '. ' + (field.reason || 'This setting is unavailable in the editor.')));
                unavailable = unavailable || field.required;
                continue;
            }
            if (['mapping', 'collection', 'scalar-list', 'widget-list', 'named-list'].includes(field.kind)) {
                if (depth >= maxCreationDepth) {
                    container.append(create('p', labelText + ': nested creation limit reached. Add this item after creating its parent.'));
                    unavailable = unavailable || field.required;
                    continue;
                }
                const group = create('fieldset', undefined, 'inspector-creation-group');
                group.append(create('legend', labelText));
                const contents = create('fieldset', undefined, 'inspector-creation-contents');
                group.append(contents);
                let collect;
                if (field.kind === 'mapping') {
                    const nested = renderCreationFields(field.children ?? [], contents, depth + 1);
                    if (field.nonEmpty) contents.append(create('p', 'Select at least one setting.', 'inspector-muted'));
                    collect = () => {
                        const values = nested.collect();
                        return field.nonEmpty && !values?.length ? null : values;
                    };
                    unavailable = unavailable || field.required && nested.unavailable;
                } else {
                    const items = [];
                    const missingRequired = fields => fields.some(child => child.required &&
                        (child.kind === 'unavailable' || missingRequired(child.children ?? [])));
                    unavailable = unavailable || field.required && missingRequired(field.children ?? []);
                    const rows = create('div');
                    const add = create('button', 'Add ' + field.name.replaceAll('-', ' ') + ' item');
                    add.type = 'button';
                    const renderRows = () => {
                        rows.replaceChildren(...items.map(item => item.row));
                        add.disabled = items.length >= 16;
                    };
                    const appendItem = () => {
                        if (items.length >= 16) return;
                        const row = create('fieldset', undefined, 'inspector-creation-group');
                        let nested;
                        let type;
                        if (field.kind === 'widget-list') {
                            // Resolve the selected registry entry lazily. Catalog entries
                            // are shared and bounded; choosing a container never renders
                            // an infinitely recursive tree of its possible children.
                            const label = create('label', 'Widget type (required)');
                            type = create('select');
                            type.required = true;
                            const placeholder = create('option', 'Select type');
                            placeholder.value = '';
                            type.append(placeholder);
                            for (const kind of field.options ?? []) {
                                const option = create('option', kind.replaceAll('-', ' '));
                                option.value = kind;
                                type.append(option);
                            }
                            type.value = '';
                            label.append(type);
                            const settings = create('div');
                            row.append(label, settings);
                            type.addEventListener('change', () => {
                                settings.replaceChildren();
                                nested = undefined;
                                const metadata = capability.creation?.[field.catalog + ':' + type.value];
                                if (!field.options.includes(type.value) || !metadata) return;
                                nested = renderCreationFields(metadata, settings, depth + 1);
                            });
                        } else {
                            nested = renderCreationFields(field.children ?? [], row, depth + 1);
                        }
                        const item = { row, collect() {
                            const values = nested?.collect() ?? null;
                            if (values === null) return null;
                            if (type) return [type.value, ...values];
                            if (field.kind !== 'scalar-list') return values;
                            return values.length === 2 && values[0] === 'value' ? values[1] : null;
                        } };
                        const remove = create('button', 'Remove item');
                        remove.type = 'button';
                        remove.addEventListener('click', () => {
                            items.splice(items.indexOf(item), 1);
                            renderRows();
                        });
                        row.append(remove);
                        items.push(item);
                        renderRows();
                    };
                    add.addEventListener('click', appendItem);
                    contents.append(rows, add);
                    if (field.required) appendItem();
                    collect = () => {
                        if ((field.required || field.kind === 'named-list') && !items.length) return null;
                        const values = items.map(item => item.collect());
                        return values.includes(null) ? null : values;
                    };
                }
                let include;
                if (!field.required) {
                    const includeLabel = create('label', 'Set ' + field.name.replaceAll('-', ' '));
                    include = create('input');
                    include.type = 'checkbox';
                    include.checked = false;
                    contents.disabled = true;
                    includeLabel.append(include);
                    include.addEventListener('change', () => { contents.disabled = !include.checked; });
                    // Put the opt-in outside the disabled fieldset.
                    const section = create('div', undefined, 'inspector-creation-nested');
                    section.append(includeLabel, group);
                    if (featured) section.dataset.creationFeatured = field.name;
                    optionalSection.append(section);
                } else {
                    container.append(group);
                }
                fields.push({ field, include, collect });
                continue;
            }
            const label = create('label', labelText);
            const optionalBoolean = field.kind === 'boolean' && !field.required;
            const input = create(field.options?.length || optionalBoolean ? 'select' : field.kind === 'restricted-template' ? 'textarea' : 'input');
            input.required = field.required && field.kind !== 'boolean';
            if (optionalBoolean) {
                for (const [value, text] of [['', 'Use default'], ['true', 'Enabled'], ['false', 'Disabled']]) {
                    const option = create('option', text);
                    option.value = value;
                    input.append(option);
                }
            } else if (field.options?.length) {
                if (!field.options.includes(field.default)) {
                    const placeholder = create('option', field.placeholder);
                    placeholder.value = '';
                    input.append(placeholder);
                }
                for (const value of field.options) {
                    const option = create('option', field.optionLabels?.[value] ?? value);
                    option.value = value;
                    input.append(option);
                }
            } else if (field.kind === 'boolean') {
                input.type = 'checkbox';
                input.checked = field.default === true;
            } else if (field.kind === 'restricted-template') {
                input.rows = 5;
                input.maxLength = 8192;
                input.spellcheck = false;
                input.placeholder = '<p>Dashboard content</p>';
            } else if (['integer', 'decimal'].includes(field.kind)) {
                input.type = 'number';
                input.step = field.kind === 'integer' ? '1' : 'any';
            } else {
                input.type = field.kind === 'url' ? 'url' : 'text';
                input.maxLength = 160;
                if (field.kind === 'page-route') {
                    input.pattern = '[a-z0-9]+(-[a-z0-9]+)*';
                    input.maxLength = 80;
                    input.placeholder = 'operations-notes';
                    input.title = 'Use lowercase letters, digits and single hyphens.';
                    input.spellcheck = false;
                    input.autocomplete = 'off';
                }
                if (field.kind === 'page-file') {
                    input.pattern = '(?:pages/)?' + includeFilename.source.slice(1, -1);
                    input.placeholder = 'pages/example.yml';
                    input.spellcheck = false;
                    input.autocomplete = 'off';
                }
            }
            if (input.type !== 'checkbox') input.value = optionalBoolean ? '' : field.default ?? '';
            label.append(input);
            let included;
            if (field.required) {
                container.append(label);
                firstRequired ??= input;
            } else if (optionalBoolean) {
                if (featured) label.dataset.creationFeatured = field.name;
                optionalSection.append(label);
                included = () => input.value !== '';
            } else {
                const row = create('div', undefined, 'inspector-creation-option');
                const includeLabel = create('label', 'Override', 'inspector-creation-override');
                const include = create('input');
                include.type = 'checkbox';
                include.checked = false;
                include.setAttribute('aria-label', 'Set ' + field.name.replaceAll('-', ' '));
                includeLabel.append(include);
                input.addEventListener('input', () => { include.checked = true; });
                input.addEventListener('change', () => { include.checked = true; });
                include.addEventListener('change', () => {
                    if (!include.checked) {
                        if (input.type === 'checkbox') input.checked = field.default === true;
                        else input.value = field.default ?? '';
                    }
                });
                row.append(label, includeLabel);
                if (featured) row.dataset.creationFeatured = field.name;
                optionalSection.append(row);
                included = () => include.checked;
            }
            fields.push({ field, included, collect() {
                if (optionalBoolean) return input.value === 'true';
                const current = input.type === 'checkbox' ? input.checked : input.value;
                const value = input.type === 'number' ? input.valueAsNumber : current;
                if (input.type === 'number' && !Number.isFinite(value)) {
                    input.focus();
                    return null;
                }
                return value;
            } });
        }
        if (optional.childElementCount > 1) container.append(optional);
        return { firstRequired, unavailable, collect() {
            if (unavailable) return null;
            const values = [];
            for (const { field, include, included, collect } of fields) {
                if (!field.required && !(included ? included() : include?.checked)) continue;
                const value = collect();
                if (value === null) return null;
                values.push(field.name, value);
            }
            return values;
        } };
    }

    function reviewValue(value) {
        if (Array.isArray(value)) {
            if (value[0] === 'new-include') return reviewValue(value[2]);
            if (value[0] === 'item') {
                for (const key of ['title', 'name', 'slug', 'url']) {
                    const index = value.findIndex((part, i) => i % 2 === 1 && part === key);
                    const label = index < 0 ? undefined : value[index + 1];
                    if (typeof label === 'string' && label.trim()) return label.trim();
                }
            }
            const count = (value.length - 1) / 2;
            return value[0].replaceAll('-', ' ') + (count ? ' with ' + count +
                (count === 1 ? ' configured setting' : ' configured settings') : '');
        }
        return reviewScalar(value);
    }

    function reviewStructure(field, value, selection) {
        const action = field.property.split('.').at(-1);
        const { trail = [], members = [], siblings = [], index = -1 } = selection ?? {};
        const subject = trail.at(-1);
        const location = trail.slice(0, -1).join(' / ');
        const inLocation = location ? ' in ' + location : '';
        if (action === 'ungroup' && members.length) {
            return 'Replace the group wrapper' + inLocation + ' with its members, in order: ' + members.join(', ') + '.';
        }
        if (['remove-widget', 'remove-item'].includes(action) && subject) {
            const remaining = siblings.filter((name, i) => i !== index);
            return 'Remove ' + subject + inLocation + '.' +
                (members.length ? ' Its members are also removed: ' + members.join(', ') + '.' : '') +
                (index >= 0 && remaining.length ? ' Remaining, in order: ' + remaining.join(', ') + '.' : '');
        }
        if (['move-up', 'move-down', 'move-column-left', 'move-column-right', 'move-page-up', 'move-page-down'].includes(action) && index >= 0) {
            const earlier = action.endsWith('-up') || action.endsWith('-left');
            const neighbor = siblings[index + (earlier ? -1 : 1)];
            if (neighbor) return 'Place ' + subject + (earlier ? ' before ' : ' after ') + neighbor + inLocation + '.';
        }
        if (['append-widget', 'add-widget-after'].includes(action) && subject) {
            return 'Add ' + reviewValue(value) + (action === 'add-widget-after' ?
                ' directly after ' + subject + inLocation : ' at the end of ' + trail.join(' / ')) + '.';
        }
        if (action === 'create-dashboard') {
            const dashboard = value[2];
            if (value[4] === 'existing') {
                const page = dashboardInitialPageLabels(snapshotResult?.snapshot?.pages ?? [])[value[6]] ?? 'the selected page';
                return 'Create ' + dashboard + ' with the shared page ' + page + '. Changes to that page appear on every dashboard that uses it.';
            }
            return 'Create ' + dashboard + ' with the independent page ' + value[6] + ' (' + columnLayoutLabel(value[8]) + ').';
        }
        if (action === 'change-column-sizes') {
            return 'Set column sizes in order to ' + value.replaceAll(',', ' / ') + '. Widgets stay in their existing columns.';
        }
        if (['insert-column-before', 'insert-column-after', 'add-column'].includes(action) && subject) {
            return 'Insert a ' + value + ' column ' + (action === 'add-column' ? 'after the existing columns on ' + subject :
                (action === 'insert-column-before' ? 'before ' : 'after ') + subject + inLocation) + '.';
        }
        if (action === 'add-existing-page') {
            const name = field.optionLabels?.[value];
            if (name) return 'Reference ' + name + ' in this dashboard. The existing page definition is kept.';
        }
        if (field.kind === 'action') return trail.length ? 'Location · ' + trail.join(' / ') : '';
        return reviewValue(value);
    }

    function openReview() {
        if (!canMutate() || !draft.size || review.open) return;
        const list = find('review-list');
        list.replaceChildren();
        const impacts = [];
        let affectsDashboards = false;
        const groups = new Map();
        const files = new Set();
        for (const [handle, { field, label, context, dashboardLabel, selection, value, reset }] of draft) {
            const row = create('li');
            const summaryLabel = label;
            row.append(create('strong', [field.property === 'create-dashboard' ? '' : context, summaryLabel].filter(Boolean).join(' · ')));
            const previous = field.state !== 'default' ? reviewValue(field.value)
                : field.value == null || field.value === '' ? 'Not set' : 'Default (' + reviewValue(field.value) + ')';
            const description = reset ? (field.scope !== 'global' && field.property.startsWith('theme.') ? 'Use inherited value' : 'Use default')
                : field.kind === 'template' ? 'Replace template content'
                : isStructuralField(field) ? reviewStructure(field, value, selection)
                : previous + ' → ' + reviewValue(value);
            if (description) row.append(create('span', description));
            const remove = create('button', 'Remove from draft');
            remove.type = 'button';
            remove.setAttribute('aria-label', 'Remove ' + label + ' from draft');
            remove.addEventListener('click', () => {
                if (!review.open || !canMutate()) return;
                changeDraft(handle);
                review.close();
                render();
                update();
                if (draft.size) openReview();
                else focusSelection();
            });
            row.append(remove);
            const sources = field.optionSources?.[field.property === 'create-dashboard' ? value[4] : value] ?? field.sources;
            const action = field.property.split('.').at(-1);
            if (['add-page-include', 'create-page-include', 'retarget-page-include'].includes(action)) {
                const filename = value[value.indexOf('filename', 1) + 1];
                const destination = action === 'create-page-include' ? 'Create and include ' :
                    action === 'retarget-page-include' ? 'Change the target to ' : 'Include ';
                row.append(create('small', destination + filename + '.'));
                const dashboardIndex = value.indexOf('dashboard', 1);
                if (dashboardIndex >= 0) row.append(create('small', 'Add to ' + value[dashboardIndex + 1] + '.'));
            }
            if (Array.isArray(value) && value[0] === 'new-include') {
                row.append(create('small', 'Create ' + value[1] + ' and reference it from the selected source.'));
            } else if (action === 'extract-include') {
                row.append(create('small', 'Create ' + value + ' and reference it from the selected source.'));
            } else if (action === 'attach-include') {
                row.append(create('small', 'Reference ' + value + ' if it defines the same configuration. Its file is kept.'));
            } else if (action === 'inline-include') {
                row.append(create('small', 'Copy the definition inline. Its file is kept.'));
            }
            const groupSources = sources?.length ? [...new Set(sources)].sort() : [];
            for (const source of groupSources) files.add(source);
            if (!groupSources.length) files.add(field.file);
            const groupKey = JSON.stringify(groupSources.length ? ['sources', ...groupSources] : ['target', field.file]);
            if (!groups.has(groupKey)) {
                const group = create('li', undefined, 'inspector-review-group');
                const labels = [...new Set(groupSources.map(source => describeSource?.(source) ?? 'Configuration file'))];
                const title = create('h3', labels.join(', ') || 'Configuration file', 'inspector-review-source');
                const rows = create('ul', undefined, 'inspector-review-operations');
                group.append(title, rows);
                groups.set(groupKey, rows);
                list.append(group);
            }
            groups.get(groupKey).append(row);
            if (field.property === 'remove-page-include') {
                const dashboards = field.affectedDashboards ?? [];
                affectsDashboards ||= dashboards.length > 0;
                impacts.push('Remove the page reference and keep its file.' + (dashboards.length ?
                    ' Remove membership from ' + dashboards.join(', ') + '.' : ''));
            } else if (field.property === 'remove-from-dashboard') {
                impacts.push('Remove ' + (context || 'this page') + ' from ' + (dashboardLabel || 'this dashboard') + '. The page definition will be kept.');
            } else if (field.property === 'remove-page') {
                impacts.push('Delete ' + (context || 'this page') + ' and its dashboard references.');
            } else if (field.property === 'change-page-route') {
                impacts.push('Change the route for ' + (context || 'this page') + ' and update its dashboard references. Old URLs may stop working.');
                if (field.accessRuleMigration) {
                    impacts.push('Update existing access and guest rules for this page so current permissions follow the new route.');
                }
            } else if (field.property === 'append-provider-profile') {
                impacts.push('Activate a new widget with the operator-defined provider settings for this profile.');
            } else if (field.property === 'replace-provider-profile') {
                impacts.push('Replace this widget’s entire definition with the selected operator-defined profile.');
            } else if (field.property === 'remove-provider-profile') {
                impacts.push('Remove the widget that matches the operator-defined profile.');
            } else if (field.property === 'remove-dashboard') {
                impacts.push('Remove ' + (context || 'this dashboard') + '. Its page definitions will be kept.');
            } else if (field.property.endsWith('.reset-collection')) {
                impacts.push('Remove the configured list and use its default.');
            } else if (action === 'ungroup') {
                impacts.push('Remove the group wrapper and keep its members in their current order.');
            } else if (action === 'remove-column') {
                impacts.push('Remove this empty column and its column settings.');
            } else if (action === 'remove-widget') {
                impacts.push('Remove this widget and any widgets it contains.');
            } else if (field.property.startsWith('remove-') || field.property.endsWith('.remove-item') || field.property.endsWith('.remove-named-entry')) {
                impacts.push('Remove this item from the configuration.');
            }
            if (field.preservesIncludes) {
                impacts.push('Detached include files will be kept unchanged.');
            }
            if (field.sharedDashboards > 1 && field.property !== 'remove-from-dashboard') {
                affectsDashboards = true;
                const names = sharedDashboardLabels?.(field) ?? [];
                impacts.push((context || 'This selection') + ' affects ' + field.sharedDashboards + ' dashboards' +
                    (names.length === field.sharedDashboards ? ' (' + names.join(', ') + ').' : '.'));
            }
        }
        find('review-summary').textContent = draft.size + (draft.size === 1 ? ' change' : ' changes') +
            ' in ' + files.size + (files.size === 1 ? ' configuration file' : ' configuration files');
        const impactText = [...new Set(impacts)].join(' ');
        find('review-text').textContent = affectsDashboards
            ? 'I acknowledge the impact of these changes on the affected dashboards. ' + impactText : impactText;
        reviewImpact.hidden = !impacts.length;
        reviewConfirm.checked = false;
        reviewSubmit.disabled = !reviewImpact.hidden;
        review.showModal();
        find('review-summary').previousElementSibling?.focus();
    }

    reviewSubmit.addEventListener('click', async () => {
        if (!canMutate() || !draft.size || !review.open || (!reviewImpact.hidden && !reviewConfirm.checked)) return;
        const { revision, csrf } = capability;
        const changes = [...draft.values()];
        const shared = changes.some(({ field }) => field.sharedDashboards > 1 || field.affectedDashboards?.length || field.accessRuleMigration);
        const operations = changes.map(({ field, value, reset }) => reset ? { handle: field.handle, reset } : { handle: field.handle, value });
        // getRandomValues is available on explicitly approved HTTP origins.
        pending = Array.from(crypto.getRandomValues(new Uint8Array(16)),
            byte => byte.toString(16).padStart(2, '0')).join('');
        review.close();
        busy = true;
        message = 'Applying changes…';
        render();
        update();
        status.focus();
        try {
            const response = await fetch(endpoint + '/transactions', {
                method: 'POST', credentials: 'same-origin', cache: 'no-store',
                headers: { 'Content-Type': 'application/json', 'X-Glance-Config-CSRF': csrf },
                body: JSON.stringify({ requestId: pending, baseRevision: revision, confirmShared: shared, operations }),
            });
            if ([401, 403, 404].includes(response.status)) await loseEditorAccess();
            else await finish(await response.json());
        } catch {
            await finish({});
        } finally {
            busy = false;
            update();
        }
    });
    apply.addEventListener('click', openReview);
    retryControls.addEventListener('click', () => navigate(true));
    find('review-close').addEventListener('click', () => review.close());
    reviewConfirm.addEventListener('change', () => { reviewSubmit.disabled = !reviewConfirm.checked; });
    librarySearch.addEventListener('input', populateLibrary);
    libraryCategory.addEventListener('change', populateLibrary);
    find('library-back').addEventListener('click', () => {
        showLibraryForm(false);
        find('library-search-label').hidden = librarySearch.hidden = false;
        populateLibrary();
        librarySearch.focus();
    });
    find('library-close').addEventListener('click', () => library.close());
    find('include-cancel').addEventListener('click', () => includeDialog.close());
    find('include-form').addEventListener('submit', event => {
        event.preventDefault();
        if (!includeDialog.open || !canMutate() || !includeChoice || !includeFilename.test(includeInput.value)) return;
        includeChoice(includeInput.value);
        includeDialog.close();
    });
    includeDialog.addEventListener('close', () => { includeChoice = undefined; });
    library.addEventListener('close', () => { libraryChoice = undefined; });
    check.addEventListener('click', checkStatus);
    undo.addEventListener('click', () => restoreDraft(past, future));
    redo.addEventListener('click', () => restoreDraft(future, past));
    discard.addEventListener('click', () => {
        if (draft.size && !busy && !loading && !refreshing && !pending) discardDialog.showModal();
    });
    find('discard-cancel').addEventListener('click', () => discardDialog.close());
    find('discard-confirm').addEventListener('click', () => {
        if (!discardDialog.open || refreshing || loading || busy || pending) return;
        discardDialog.close();
        draft.clear();
        past.length = future.length = 0;
        message = 'Staged changes discarded.';
        render();
        update();
        focusSelection();
    });
    return { snapshot, navigate, reset, finishRefresh, control, alternateFields, blocksRefresh, enumerationIncomplete, dashboardRemovalBlockedByAccess, update,
        transactionPending: () => Boolean(pending),
        contextVerified: () => Boolean(capability && !loading && !paused && !blocked && !pending),
        contextStatus: () => refreshing || loading ? 'loading' : paused ? 'paused' : '',
        isStaged: handle => draft.has(handle) };
}
