const maxOperations = 16;

// The inspector projection retains all page/column/widget indexes and flattens
// only the synthetic "Child widgets" section around nested widgets.
export function editorFieldKey(field, snapshot) {
    const page = snapshot.pages[field.page];
    if (!page) return undefined;
    const key = 'page.' + field.page;
    if (!field.region && ['center-vertically', 'width'].includes(field.property)) return key + ':' + field.property;
    if (field.property !== 'hide-header' || !field.widgets?.length) return undefined;
    let region;
    switch (field.region) {
    case 'head-widgets': region = 0; break;
    case 'bottom-widgets': region = page.children?.findIndex(node => node.label === 'Bottom widgets'); break;
    case 'widgets': region = field.column + 1; break;
    }
    if (!(region >= 0) || !page.children?.[region]) return undefined;
    return key + '.' + [region, ...field.widgets].join('.') + ':' + field.property;
}

export function createInspectorEditor({ endpoint, find, render, reload, focusSelection }) {
    if (!endpoint) return {
        snapshot() {}, reset() {}, control() {}, alternateFields() { return []; }, blocksRefresh() { return false; },
    };
    const bar = find('edit-bar');
    const status = find('edit-status');
    const mode = find('mode');
    const apply = find('apply');
    const discard = find('discard');
    const check = find('check');
    const refresh = find('refresh');
    let capability, pending, blocked, busy, message, timer;
    let epoch = 0;
    const fields = new Map();
    const draft = new Map();

    function selectedFile() {
        return draft.values().next().value?.field.file;
    }

    function blocksRefresh() {
        return busy || draft.size > 0;
    }

    function update() {
        const editable = capability && fields.size && !blocked && !pending;
        mode.textContent = editable ? 'Editable' : 'Read only';
        bar.hidden = !editable && !pending && !blocked && !message;
        apply.hidden = discard.hidden = !editable;
        check.hidden = !pending || Boolean(blocked);
        apply.disabled = discard.disabled = busy || !draft.size;
        check.disabled = Boolean(busy);
        refresh.disabled = blocksRefresh();
        for (const input of find('properties').querySelectorAll('[data-editor-handle]')) {
            input.disabled = busy || Boolean(selectedFile() && selectedFile() !== input.dataset.editorFile) ||
                (draft.size === maxOperations && !draft.has(input.dataset.editorHandle));
        }
        status.textContent = message || (draft.size
            ? draft.size + (draft.size === 1 ? ' change staged' : ' changes staged') + ' in one file.'
            : 'Stage changes to editable properties.');
    }

    function clearCapability() {
        capability = undefined;
        fields.clear();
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
                const validValue = field.property === 'width'
                    ? Array.isArray(field.options) && typeof field.value === 'string' && field.options.includes(field.value)
                    : typeof field.value === 'boolean';
                if (key && validValue) fields.set(key, field);
            }
            if (!fields.size) {
                message = data.fields.length
                    ? 'Writable properties could not be matched to this snapshot.'
                    : data.sourceProven > 0
                        ? 'Supported properties were found, but their source files do not meet the writable filesystem requirements.'
                        : 'No supported properties have an explicit, verifiable definition in a singly owned source.';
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
        return ['center-vertically', 'width', 'hide-header']
            .map(property => fields.get(key + ':' + property))
            .filter(Boolean);
    }

    function control(key, label, property, create) {
        const field = fields.get(key + ':' + property);
        if (!capability || blocked || pending || !field) return undefined;
        const row = create('label', undefined, 'inspector-edit-field');
        const value = draft.get(field.handle)?.value ?? field.value;
        const toggle = typeof field.value === 'boolean';
        const input = create(toggle ? 'input' : 'select');
        input.setAttribute('aria-label', label);
        input.dataset.editorHandle = field.handle;
        input.dataset.editorFile = field.file;
        if (toggle) {
            input.type = 'checkbox';
            input.checked = value;
            row.append(input, create('span', 'Enabled'));
        } else {
            for (const optionValue of field.options) {
                const option = create('option', optionValue[0].toUpperCase() + optionValue.slice(1));
                option.value = optionValue;
                input.append(option);
            }
            input.value = value;
            row.append(input);
        }
        input.addEventListener('change', () => {
            const next = toggle ? input.checked : input.value;
            if (next === field.value) draft.delete(field.handle);
            else draft.set(field.handle, { field, value: next });
            message = '';
            update();
        });
        return row;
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

    apply.addEventListener('click', async () => {
        if (busy || !capability || !draft.size || pending) return;
        const { revision, csrf } = capability;
        const operations = [...draft.values()].map(({ field, value }) => ({ handle: field.handle, value }));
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
                body: JSON.stringify({ requestId: pending, baseRevision: revision, operations }),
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
    check.addEventListener('click', checkStatus);
    discard.addEventListener('click', () => {
        draft.clear();
        message = 'Staged changes discarded.';
        render();
        update();
        focusSelection();
    });
    return { snapshot, reset, control, alternateFields, blocksRefresh, update };
}
