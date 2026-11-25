const maxOperations = 16;

export function isStructuralField(field) {
    return ['action', 'add-widget', 'add-item', 'move-column'].includes(field?.kind);
}

export function settingsGroups(fields) {
    const groups = new Map();
    for (const field of fields) {
        const path = field.property.split('.');
        if (field.scope === 'global' && path.length > 1) path.shift();
        const name = path.pop();
        const group = field.group || path.map(segment => segment.charAt(0).toUpperCase() +
            segment.slice(1).replaceAll('-', ' ').replace(/\[(\d+)\]/g, ' $1')).join(' · ');
        if (!groups.has(group)) groups.set(group, []);
        groups.get(group).push({ field, name });
    }
    return groups;
}

// The inspector projection retains all page/column/widget indexes and flattens
// only the synthetic "Child widgets" section around nested widgets.
export function editorFieldKey(field, snapshot) {
    if (!/^[a-z][a-z0-9-]*(?:\[\d+\])?(?:\.[a-z][a-z0-9-]*(?:\[\d+\])?)*$/.test(field.property) || !fieldKind(field)) return undefined;
    if (field.scope === 'global') {
        const scope = field.property.split('.', 1)[0];
        const index = snapshot.global?.findIndex(node => node.scope === scope);
        return index >= 0 ? 'global.' + index + ':' + field.property : undefined;
    }
    if (field.scope === 'footer') {
        const index = snapshot.global?.findIndex(node => node.scope === 'footer-' + field.region);
        return index >= 0 && (field.widgets?.length || field.property === 'append-widget')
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
    if (!field.region) return key + ':' + field.property;
    if (!field.widgets?.length && field.property !== 'append-widget') return undefined;
    let region;
    switch (field.region) {
    case 'head-widgets': region = 0; break;
    case 'bottom-widgets': region = page.children?.findIndex(node => node.label === 'Bottom widgets'); break;
    case 'widgets': region = field.column + 1; break;
    }
    if (!(region >= 0) || !page.children?.[region]) return undefined;
    return key + '.' + [region, ...(field.widgets ?? [])].join('.') + ':' + field.property;
}

function fieldKind(field) {
    if (field.value === null && field.state === 'default') {
        if (['boolean', 'integer', 'decimal', 'text'].includes(field.kind)) return field.kind;
        if (['duration', 'color'].includes(field.kind)) return 'text';
    }
    switch (field.kind) {
    case 'action': return typeof field.value === 'boolean' ? 'action' : undefined;
    case 'add-widget':
    case 'move-column': return field.value === '' && Array.isArray(field.options) ? 'enum' : undefined;
    case 'add-item': return field.value === '' ? 'text' : undefined;
    case 'boolean': return typeof field.value === 'boolean' ? 'boolean' : undefined;
    case 'integer': return Number.isSafeInteger(field.value) ? 'integer' : undefined;
    case 'decimal': return Number.isFinite(field.value) ? 'decimal' : undefined;
    case 'duration':
    case 'color':
        return typeof field.value === 'string' ? 'text' : undefined;
    case 'text':
        if (typeof field.value !== 'string') return undefined;
        if (!field.options) return 'text';
        return Array.isArray(field.options) && field.options.includes(field.value) ? 'enum' : undefined;
    }
}

export function createInspectorEditor({ endpoint, find, render, reload, focusSelection, create, selectionLabel }) {
    if (!endpoint) return {
        snapshot() {}, reset() {}, control() {}, alternateFields() { return []; }, enumerationIncomplete() { return false; }, blocksRefresh() { return false; },
    };
    const bar = find('edit-bar');
    const status = find('edit-status');
    const limits = find('edit-limits');
    const mode = find('mode');
    const apply = find('apply');
    const discard = find('discard');
    const check = find('check');
    const refresh = find('refresh');
    const review = find('review');
    const reviewSubmit = find('review-submit');
    const reviewImpact = find('review-impact');
    const reviewConfirm = find('review-confirm');
    const library = find('library');
    const librarySearch = find('library-search');
    const libraryList = find('library-list');
    let capability, pending, blocked, busy, message, timer;
    let epoch = 0;
    const fields = new Map();
    const fieldsByNode = new Map();
    const draft = new Map();
    let libraryChoice;

    function selectedFile() {
        return draft.values().next().value?.field.file;
    }

    function blocksRefresh() {
        return busy || draft.size > 0;
    }

    function enumerationIncomplete() {
        const enumeration = capability?.enumeration;
        return enumeration?.selectorLimit === true || enumeration?.fieldLimit === true;
    }

    function update() {
        const editable = capability && fields.size && !blocked && !pending;
        mode.textContent = editable ? 'Editable' : 'Read only';
        limits.hidden = !enumerationIncomplete();
        limits.textContent = limits.hidden ? '' :
            'Editing options are incomplete because this configuration reached an editor enumeration limit. Shown controls are available. Other controls may not have been checked.';
        bar.hidden = !editable && !pending && !blocked && !message;
        apply.hidden = discard.hidden = !editable;
        check.hidden = !pending || Boolean(blocked);
        apply.disabled = discard.disabled = busy || !draft.size;
        check.disabled = Boolean(busy);
        refresh.disabled = blocksRefresh();
        const stagedAction = isStructuralField(draft.values().next().value?.field);
        const controls = find('content').querySelectorAll('[data-editor-handle]');
        for (const input of controls) {
            input.disabled = busy || Boolean(selectedFile() && selectedFile() !== input.dataset.editorFile) ||
                ((stagedAction || input.dataset.editorAction === 'true' || draft.size === maxOperations) &&
                    draft.size > 0 && !draft.has(input.dataset.editorHandle));
        }
        status.textContent = message || (draft.size
            ? draft.size + (draft.size === 1 ? ' change staged' : ' changes staged') + ' in one file.'
            : '');
    }

    function clearCapability() {
        if (review.open) review.close();
        if (library.open) library.close();
        libraryChoice = undefined;
        capability = undefined;
        fields.clear();
        fieldsByNode.clear();
        draft.clear();
        clearTimeout(timer);
    }

    function reset(accessLost = false) {
        epoch++;
        clearCapability();
        if (accessLost) {
            pending = blocked = message = undefined;
        } else if (!pending && !blocked) {
            message = '';
        }
        update();
    }

    async function snapshot(result) {
        if (blocked || pending || result.rejected) return;
        const current = ++epoch;
        try {
            const response = await fetch(endpoint, { cache: 'no-store', credentials: 'same-origin' });
            if (current !== epoch) return;
            if (!response.ok) {
                switch (response.status) {
                case 401:
                case 403:
                case 404:
                    message = 'Editing access changed. Sign in or refresh the workspace.';
                    break;
                case 409:
                    message = 'Editing needs a current snapshot with verifiable sources. Refresh and review the configuration.';
                    break;
                case 422:
                    message = 'Editing requires a configuration that passes strict validation.';
                    break;
                default:
                    message = 'Editing is unavailable. Check the deployment, recovery directory and latest configuration reload.';
                }
                update();
                return;
            }
            const data = await response.json();
            if (current !== epoch) return;
            const expires = Date.parse(data.expires);
            if (data.snapshotRevision !== result.revision || !(expires > Date.now()) ||
                !Array.isArray(data.fields) || typeof data.revision !== 'string' || typeof data.csrf !== 'string') {
                message = 'Editing could not verify the current snapshot. Refresh the workspace.';
                update();
                return;
            }
            capability = data;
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
            timer = setTimeout(() => {
                if (current !== epoch || pending) return;
                reset();
                message = 'The edit session expired. Refresh the snapshot before staging changes.';
                render();
                update();
            }, expires - Date.now());
            render();
            update();
        } catch {
            if (current !== epoch) return;
            message = 'Unable to load editing controls.';
            update();
        }
    }

    function alternateFields(key) {
        if (!capability || blocked || pending) return [];
        return fieldsByNode.get(key) ?? [];
    }

    function control(key, label, property, create, context, compact = false) {
        const field = fields.get(key + ':' + property);
        if (!capability || blocked || pending || !field) return undefined;
        const row = create('label', undefined, 'inspector-edit-field');
        const proposed = draft.get(field.handle);
        const value = proposed?.value ?? field.value;
        const kind = fieldKind(field);
        const stage = change => draft.set(field.handle, { field, label, context: context ?? selectionLabel?.(field), ...change });
        if (field.kind === 'add-widget') {
            const trigger = create('button');
            const showChoice = staged => {
                const text = staged ? 'Change ' + label.toLowerCase() + ' choice' : label;
                trigger.textContent = compact ? (staged ? '…' : '+') : '+ ' + text;
                trigger.setAttribute('aria-label', text);
                trigger.title = text;
            };
            showChoice(Boolean(proposed));
            trigger.type = 'button';
            trigger.dataset.editorAction = 'true';
            trigger.dataset.editorHandle = field.handle;
            trigger.dataset.editorFile = field.file;
            trigger.addEventListener('click', () => {
                libraryChoice = { field, label, choose: choice => {
                    stage({ value: choice });
                    message = '';
                    update();
                    library.close();
                    showChoice(true);
                }};
                const searchLabel = find('library-search-label');
                find('library-heading').textContent = field.creationFields ? label :
                    field.catalog === 'micro' ? 'Micro-widget library' : 'Widget library';
                searchLabel.textContent = field.catalog === 'micro' ? 'Search micro-widgets' : 'Search widgets';
                librarySearch.value = '';
                searchLabel.hidden = librarySearch.hidden = field.options.length === 1;
                populateLibrary();
                if (field.options.length === 1) configureCreation(field.options[0]);
                library.showModal();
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
                if (draft.has(field.handle)) draft.delete(field.handle);
                else if (!draft.size) stage({ value: true });
                showAction(draft.has(field.handle));
                message = '';
                update();
            });
            return action;
        }
        const input = create(kind === 'enum' ? 'select' : 'input');
        input.setAttribute('aria-label', label);
        input.dataset.editorHandle = field.handle;
        input.dataset.editorFile = field.file;
        if (isStructuralField(field)) input.dataset.editorAction = 'true';
        if (kind === 'boolean') {
            input.type = 'checkbox';
            input.checked = value === true;
            input.indeterminate = value === null;
            row.append(input, create('span', 'Enabled'));
        } else if (kind === 'enum') {
            if (isStructuralField(field)) {
                const placeholder = create('option', label);
                placeholder.value = '';
                input.append(placeholder);
            }
            for (const optionValue of field.options) {
                const option = create('option', field.optionLabels?.[optionValue] ?? optionValue[0].toUpperCase() + optionValue.slice(1));
                option.value = optionValue;
                input.append(option);
            }
            input.value = value ?? '';
            row.append(input);
        } else {
            input.type = kind === 'text' ? 'text' : 'number';
            if (kind === 'text') input.maxLength = 160;
            else input.step = kind === 'integer' ? '1' : 'any';
            input.value = value ?? '';
            if (field.kind === 'duration') input.placeholder = '15m';
            if (field.kind === 'color') input.placeholder = '240 8 9';
            if (field.kind === 'add-item') input.placeholder = label;
            row.append(input);
        }
        input.addEventListener(field.kind === 'add-item' ? 'input' : 'change', () => {
            const numeric = kind === 'integer' || kind === 'decimal';
            const next = kind === 'boolean' ? input.checked : numeric ? input.valueAsNumber : input.value;
            if (numeric && (!Number.isFinite(next) || (kind === 'integer' && !Number.isSafeInteger(next)))) {
                input.value = draft.get(field.handle)?.value ?? field.value;
                message = 'Enter a valid ' + (kind === 'integer' ? 'whole number.' : 'number.');
                update();
                return;
            }
            if (next === field.value && field.state !== 'default') draft.delete(field.handle);
            else stage({ value: next });
            message = '';
            update();
        });
        if (!field.canReset) return row;
        const wrapper = create('div', undefined, 'inspector-edit-property');
        const reset = create('button', proposed?.reset ? 'Keep override' : 'Use default');
        reset.type = 'button';
        reset.dataset.editorHandle = field.handle;
        reset.dataset.editorFile = field.file;
        reset.setAttribute('aria-label', (proposed?.reset ? 'Keep override for ' : 'Use default for ') + label);
        reset.addEventListener('click', () => {
            if (proposed?.reset) draft.delete(field.handle);
            else stage({ reset: true });
            message = proposed?.reset ? '' : 'Override will be removed on Apply.';
            render();
            update();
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
        case 'no-change':
            pending = undefined;
            message = '';
            await reload({
                preserveRevision: result.revision,
                message: result.outcome === 'activated' ? 'Changes applied.' : 'No configuration changes were needed.',
            });
            focusSelection();
            return;
        case 'rejected':
        case 'conflict':
        case 'busy':
        case 'unavailable':
            pending = undefined;
            await reload({ message: result.outcome === 'conflict'
                ? 'Configuration changed. Review the refreshed snapshot and stage changes again.'
                : 'The edit was rejected. Review the refreshed configuration before trying again.' });
            focusSelection();
            return;
        case 'persisted-inactive':
        case 'uncertain':
            blocked = true;
            message = result.outcome === 'uncertain'
                ? 'Glance could not verify the final result. Review recovery on the server before editing again.'
                : 'The file changed, but Glance did not activate it. Review recovery on the server before editing again.';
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
        if (!pending || blocked || busy) return;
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

    function populateLibrary() {
        libraryList.replaceChildren();
        if (!libraryChoice) return;
        const filter = librarySearch.value.trim().toLowerCase();
        for (const value of libraryChoice.field.options) {
            if (!value.replaceAll('-', ' ').includes(filter) && !value.includes(filter)) continue;
            const title = value.split('-').map(part => part[0].toUpperCase() + part.slice(1)).join(' ');
            const item = create('button', title, 'inspector-library-item');
            item.type = 'button';
            item.addEventListener('click', () => configureCreation(value));
            libraryList.append(item);
        }
        if (!libraryList.childElementCount) libraryList.append(create('p', 'No matching widgets.'));
    }

    function configureCreation(kind) {
        const choice = libraryChoice;
        if (!choice.field.catalog && !choice.field.creationFields) {
            choice.choose(kind);
            return;
        }
        const metadata = choice.field.creationFields ?? capability.creation?.[choice.field.catalog + ':' + kind] ?? [];
        libraryList.replaceChildren();
        find('library-search-label').hidden = librarySearch.hidden = true;
        const form = create('form', undefined, 'inspector-creation-form');
        form.append(create('h3', choice.field.creationFields
            ? choice.field.property.endsWith('.append-collection') ? 'Configure new item' : choice.label
            : 'Configure ' + kind.replaceAll('-', ' ')));
        const optional = create('details');
        optional.append(create('summary', 'Optional settings'));
        const fields = [];
        for (const field of metadata) {
            const label = create('label', field.name.replaceAll('-', ' ') + (field.required ? ' (required)' : ''));
            const input = create(field.options?.length ? 'select' : 'input');
            input.required = field.required;
            if (field.options?.length) {
                if (!field.options.includes(field.default)) input.append(create('option'));
                for (const value of field.options) {
                    const option = create('option', value);
                    option.value = value;
                    input.append(option);
                }
            } else if (field.kind === 'boolean') {
                input.type = 'checkbox';
                input.checked = field.default === true;
            } else if (['integer', 'decimal'].includes(field.kind)) {
                input.type = 'number';
                input.step = field.kind === 'integer' ? '1' : 'any';
            } else {
                input.type = field.kind === 'url' ? 'url' : 'text';
                input.maxLength = 160;
            }
            if (input.type !== 'checkbox') input.value = field.default ?? '';
            label.append(input);
            (field.required ? form : optional).append(label);
            fields.push({ field, input, initial: input.type === 'checkbox' ? input.checked : input.value });
        }
        if (optional.childElementCount > 1) form.append(optional);
        const buttons = create('div', undefined, 'inspector-actions');
        if (choice.field.options.length > 1) {
            const back = create('button', 'Back to types');
            back.type = 'button';
            back.addEventListener('click', () => {
                librarySearch.hidden = false;
                populateLibrary();
                librarySearch.focus();
            });
            buttons.append(back);
        }
        const submit = create('button', choice.field.property.startsWith('rename-') ? 'Stage rename' : 'Stage creation');
        submit.type = 'submit';
        buttons.append(submit);
        form.append(buttons);
        form.addEventListener('submit', event => {
            event.preventDefault();
            const values = [kind];
            for (const { field, input, initial } of fields) {
                const current = input.type === 'checkbox' ? input.checked : input.value;
                if (current !== initial || field.required) {
                    values.push(field.name, input.type === 'number' ? input.valueAsNumber : current);
                }
            }
            choice.choose(values);
        });
        libraryList.append(form);
        (fields.find(item => item.field.required)?.input ?? submit).focus();
    }

    function reviewValue(value) {
        if (Array.isArray(value) && value[0] === 'item' && value[1] === 'name') return String(value[2]);
        if (Array.isArray(value)) return value[0].replaceAll('-', ' ') +
            (value.length > 1 ? ' with ' + (value.length - 1) / 2 + ' configured settings' : '');
        if (typeof value === 'boolean') return value ? 'Enabled' : 'Disabled';
        return value === null || value === '' ? 'Not set' : String(value);
    }

    function openReview() {
        if (busy || !capability || !draft.size || pending || review.open) return;
        const list = find('review-list');
        list.replaceChildren();
        const impacts = [];
        for (const { field, label, context, value, reset } of draft.values()) {
            const row = create('li');
            row.append(create('strong', [context, label].filter(Boolean).join(' · ')));
            const description = reset ? 'Use default'
                : field.kind === 'action' ? 'Staged action'
                : isStructuralField(field) ? reviewValue(value)
                : (field.state === 'default' ? 'Default (' + reviewValue(field.value) + ')' : reviewValue(field.value)) +
                    ' → ' + reviewValue(value);
            row.append(create('span', description));
            list.append(row);
            if (field.property.startsWith('remove-') || field.property.endsWith('.remove-item')) {
                impacts.push('Remove this item from the configuration.');
            }
            if (field.sharedDashboards > 1) {
                impacts.push((context || 'This selection') + ' affects ' + field.sharedDashboards + ' dashboards.');
            }
        }
        find('review-text').textContent = [...new Set(impacts)].join(' ');
        reviewImpact.hidden = !impacts.length;
        reviewConfirm.checked = false;
        reviewSubmit.disabled = !reviewImpact.hidden;
        review.showModal();
    }

    reviewSubmit.addEventListener('click', async () => {
        if (busy || !capability || !draft.size || pending || !review.open || (!reviewImpact.hidden && !reviewConfirm.checked)) return;
        const { revision, csrf } = capability;
        const changes = [...draft.values()];
        const shared = changes.some(({ field }) => field.sharedDashboards > 1);
        const operations = changes.map(({ field, value, reset }) => reset ? { handle: field.handle, reset } : { handle: field.handle, value });
        pending = crypto.randomUUID();
        clearCapability();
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
    find('review-close').addEventListener('click', () => review.close());
    reviewConfirm.addEventListener('change', () => { reviewSubmit.disabled = !reviewConfirm.checked; });
    librarySearch.addEventListener('input', populateLibrary);
    find('library-close').addEventListener('click', () => library.close());
    library.addEventListener('close', () => { libraryChoice = undefined; });
    check.addEventListener('click', checkStatus);
    discard.addEventListener('click', () => {
        draft.clear();
        message = 'Staged changes discarded.';
        render();
        update();
        focusSelection();
    });
    return { snapshot, reset, control, alternateFields, blocksRefresh, enumerationIncomplete, update, isStaged: handle => draft.has(handle) };
}
