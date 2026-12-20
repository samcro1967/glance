import { createRevisionedPersonalState } from "./personal-state.js";

export function newTodoTaskID() {
    return Array.from(
        crypto.getRandomValues(new Uint8Array(16)),
        byte => byte.toString(16).padStart(2, "0")
    ).join("");
}

// Legacy entries have text and checked fields but no persistent identity.
// Normalize without changing task text, completion status, or ordering.
export function normalizeTodoItems(items) {
    if (!Array.isArray(items)) {
        throw new Error("Invalid stored to-do list");
    }

    const seen = new Set();

    return items.map(item => {
        if (!item || typeof item !== "object" || Array.isArray(item)) {
            throw new Error("Invalid stored to-do task");
        }
        if (item.text !== undefined && typeof item.text !== "string") {
            throw new Error("Invalid stored to-do task text");
        }
        if (item.checked !== undefined && typeof item.checked !== "boolean") {
            throw new Error("Invalid stored to-do completion state");
        }

        let id = item.id;
        if (typeof id !== "string" || id === "" || seen.has(id)) {
            do {
                id = newTodoTaskID();
            } while (seen.has(id));
        }

        seen.add(id);

        return {
            id,
            text: item.text ?? "",
            checked: item.checked ?? false,
        };
    });
}

// Apply one intentional operation to the latest authoritative list.
// Never replace the entire list with a stale widget snapshot.
export function applyTodoOperation(items, operation) {
    const index = items.findIndex(item => item.id === operation.id);

    switch (operation.type) {
        case "add": {
            if (index !== -1) return items;

            const task = {
                id: operation.id,
                text: operation.text,
                checked: false,
            };

            return operation.prepend ? [task, ...items] : [...items, task];
        }

        case "delete":
            return index === -1
                ? items
                : items.filter(item => item.id !== operation.id);

        case "edit":
        case "check": {
            if (index === -1) {
                throw new Error("This task was deleted by another client");
            }

            const field = operation.type === "edit" ? "text" : "checked";
            const current = items[index][field];

            // Repeating a completed request is harmless.
            if (current === operation.value) return items;

            // Do not silently overwrite a concurrent edit to the same field.
            if (current !== operation.previous) {
                throw new Error("This task was changed by another client");
            }

            return items.map((item, i) =>
                i === index ? { ...item, [field]: operation.value } : item
            );
        }

        case "move": {
            if (index === -1) {
                throw new Error("This task was deleted by another client");
            }
            if (operation.beforeID === operation.id) return items;

            const next = items.filter(item => item.id !== operation.id);
            const before = operation.beforeID === null
                ? next.length
                : next.findIndex(item => item.id === operation.beforeID);

            if (before === -1) {
                throw new Error("The destination task was deleted by another client");
            }

            next.splice(before, 0, items[index]);
            return next;
        }

        default:
            throw new Error("Unsupported to-do task operation");
    }
}

export function createTodoStorage(id, options = {}) {
    const state = createRevisionedPersonalState("todo", id, {
        server: pageData.personalStateSessionAvailable === true,
        headers: {
            "X-Glance-Personal-Scope": pageData.searchHistoryScope,
        },
        ...options,
    });

    return {
        key: state.key,
        server: state.server,

        load() {
            return state.transact(normalizeTodoItems);
        },

        mutate(operation) {
            return state.transact(items =>
                applyTodoOperation(normalizeTodoItems(items), operation)
            );
        },
    };
}


const sharedTodoLists = new Map();

export function getSharedTodoList(id) {
    if (sharedTodoLists.has(id)) return sharedTodoLists.get(id);

    const storage = createTodoStorage(id);
    const listeners = new Set();
    let current = null;
    let queue = Promise.resolve();
    let refreshing = null;
    let interval = null;

    function notify(error = null) {
        for (const listener of listeners) {
            listener(current, error);
        }
    }

    function enqueue(operation) {
        const result = queue.then(operation);
        queue = result.catch(() => {});
        return result;
    }

    function refresh() {
        if (refreshing) return refreshing;

        refreshing = enqueue(async () => {
            try {
                current = await storage.load();
                notify();
                return true;
            } catch (error) {
                notify(error);
                return false;
            } finally {
                refreshing = null;
            }
        });

        return refreshing;
    }

    function stopPolling() {
        clearInterval(interval);
        interval = null;
    }

    function startPolling() {
        if (!storage.server || interval !== null) return;
        interval = setInterval(() => {
            if (document.visibilityState === "visible") refresh();
        }, 15000);
    }

    window.addEventListener("storage", event => {
        if (!storage.server && (event.key === storage.key || event.key === null)) {
            refresh();
        }
    });

    window.addEventListener("focus", refresh);
    window.addEventListener("pagehide", stopPolling);
    window.addEventListener("pageshow", () => {
        startPolling();
        refresh();
    });

    document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "visible") refresh();
    });

    startPolling();

    const controller = {
        refresh,

        subscribe(listener) {
            listeners.add(listener);
            listener(current, null);
            return () => listeners.delete(listener);
        },

        mutate(operation) {
            return enqueue(async () => {
                current = await storage.mutate(operation);
                notify();
                return current;
            });
        },
    };

    sharedTodoLists.set(id, controller);
    refresh();
    return controller;
}
