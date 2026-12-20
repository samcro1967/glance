import { frontendDiagnosticError } from "./diagnostics.js";

function localStorageKey(namespace, id) {
    return `${namespace}-${id}`;
}

function readLocalValue(key, fallback, validate, sanitizeErrors = false) {
    const raw = localStorage.getItem(key);
    if (raw === null) return { found: false, value: fallback, raw: null };

    try {
        const value = JSON.parse(raw);
        if (!validate(value)) return { found: false, value: fallback, raw: null };
        return { found: true, value, raw };
    } catch (error) {
        const detail = sanitizeErrors ? new Error("Search history parse failed") : error;
        console.error(`Failed to parse local ${key} state`, detail);
        frontendDiagnosticError("personal_state_local_parse_error", detail);
        return { found: false, value: fallback, raw: null };
    }
}

function personalStateEndpoint(namespace, id) {
    const serverID = id || "default";
    return `${pageData.baseURL}/api/personal-state/${encodeURIComponent(namespace)}/${encodeURIComponent(serverID)}`;
}

async function putPersonalState(endpoint, serialized, keepalive = false, headers = {}, timeout) {
    const response = await fetch(endpoint, {
        method: "POST",
        headers: { ...headers, "Content-Type": "application/json" },
        body: serialized,
        keepalive,
        signal: timeout ? AbortSignal.timeout(timeout) : undefined,
    });

    if (!response.ok) {
        throw new Error(`personal state write failed with HTTP ${response.status}`);
    }
}

export function createPersonalState(namespace, id, options = {}) {
    const key = localStorageKey(namespace, id);
    // Search explicitly chooses a storage mode. Server-only state must never
    // migrate/fall back to a shared browser value on logout or server failure.
    const serverOnly = options.storage === "server";
    const enabled = options.storage !== "browser" && pageData.personalStateEnabled === true;
    const endpoint = personalStateEndpoint(namespace, id);
    let writeQueue = Promise.resolve();

    return {
        async load(fallback, validate = () => true) {
            let local = { found: false, value: fallback, raw: null };
            try {
                if (!serverOnly) local = readLocalValue(key, fallback, validate, namespace === "search");
                if (serverOnly && !enabled) throw new Error("server personal state is not enabled");
            } catch (error) {
                options.onError?.();
                frontendDiagnosticError("personal_state_load_error", new Error("Personal state storage unavailable"));
                return fallback;
            }
            if (!enabled) return local.value;

            try {
                const response = await fetch(endpoint, {
                    headers: { ...options.headers, "Accept": "application/json" },
                    signal: options.timeout ? AbortSignal.timeout(options.timeout) : undefined,
                });

                if (response.ok) {
                    const value = await response.json();
                    if (!validate(value)) throw new Error("personal state response has an invalid shape");
                    return value;
                }
                if (response.status !== 404) {
                    throw new Error(`personal state read failed with HTTP ${response.status}`);
                }

                if (local.found && local.raw !== null) {
                    await putPersonalState(endpoint, local.raw);
                    localStorage.removeItem(key);
                }
                return local.value;
            } catch (error) {
                const detail = namespace === "search" ? new Error("Search history read failed") : error;
                console.error(`Failed to load server-side ${namespace} state`, detail);
                frontendDiagnosticError("personal_state_load_error", detail);
                options.onError?.();
                return local.value;
            }
        },

        save(value) {
            const serialized = JSON.stringify(value);
            if (!enabled) {
                try {
                    if (serverOnly) throw new Error("server personal state is not enabled");
                    if (options.mergeLocal) {
                        const previous = readLocalValue(key, null, () => true);
                        value = options.mergeLocal(previous.value, value);
                    }
                    localStorage.setItem(key, JSON.stringify(value));
                    return true;
                } catch (error) {
                    options.onError?.();
                    frontendDiagnosticError("personal_state_save_error", new Error("Personal state storage unavailable"));
                    return false;
                }
            }

            writeQueue = writeQueue
                .then(() => putPersonalState(endpoint, serialized, options.keepalive === true, options.headers, options.timeout))
                .then(() => true)
                .catch(error => {
                    const detail = namespace === "search" ? new Error("Search history write failed") : error;
                    console.error(`Failed to save server-side ${namespace} state`, detail);
                    frontendDiagnosticError("personal_state_save_error", detail);
                    options.onError?.();
                    return false;
                });
            return writeQueue;
        },
    };
}


// Serialize browser-local read/modify/write operations across same-origin tabs.
// IndexedDB holds the authoritative snapshot and serializes mutations.
// localStorage remains a compatibility copy and cross-tab notification source.
async function withPersonalStateLock(key, operation) {
    const database = await new Promise((resolve, reject) => {
        const request = indexedDB.open("glance-personal-state-locks", 1);
        request.onupgradeneeded = () => request.result.createObjectStore("locks");
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(new Error("Personal state lock unavailable"));
        request.onblocked = () => reject(new Error("Personal state lock blocked"));
    });

    try {
        return await new Promise((resolve, reject) => {
            const transaction = database.transaction("locks", "readwrite");
            const request = transaction.objectStore("locks").get(key);
            let result;
            let failure;

            request.onsuccess = () => {
                try {
                    result = operation(request.result, transaction.objectStore("locks"));
                } catch (error) {
                    failure = error;
                    transaction.abort();
                }
            };

            transaction.oncomplete = () => resolve(result);
            transaction.onabort = () => reject(
                failure || new Error("Personal state transaction aborted")
            );
            transaction.onerror = () => reject(
                new Error("Personal state transaction failed")
            );
        });
    } finally {
        database.close();
    }
}

function readRevisionedLocalState(key, validate, raw = localStorage.getItem(key)) {
    if (raw === null) return { raw: null, value: [] };

    const value = JSON.parse(raw);
    if (!validate(value)) {
        throw new Error("Stored personal state has an invalid shape");
    }
    return { raw, value };
}

export function createRevisionedPersonalState(namespace, id, options = {}) {
    const key = localStorageKey(namespace, id);
    const endpoint = personalStateEndpoint(namespace, id);
    const server = options.server ?? pageData.personalStateEnabled === true;
    const validate = options.validate || Array.isArray;

    function apply(value, operation) {
        const next = operation(value);
        if (!validate(next)) {
            throw new Error("Updated personal state has an invalid shape");
        }
        return next;
    }

    async function transactLocal(operation) {
        return withPersonalStateLock(key, (snapshot, store) => {
            const current = readRevisionedLocalState(
                key, validate, snapshot ?? localStorage.getItem(key)
            );
            const next = apply(current.value, operation);
            const serialized = JSON.stringify(next);

            if (current.raw !== null || next.length > 0) {
                if (snapshot !== serialized) {
                    store.put(serialized, key);
                }

                if (localStorage.getItem(key) !== serialized) {
                    localStorage.setItem(key, serialized);
                }
            }

            return next;
        });
    }

    async function transactServer(operation) {
        for (let attempt = 0; attempt < 8; attempt++) {
            const response = await fetch(endpoint, {
                cache: "no-store",
                headers: { ...options.headers, "Accept": "application/json" },
                signal: AbortSignal.timeout(10000),
            });

            let current;
            let local = null;
            let condition;

            if (response.status === 404) {
                local = readRevisionedLocalState(key, validate);
                current = local.value;
                condition = { "If-None-Match": "*" };
            } else if (response.ok) {
                current = await response.json();
                if (!validate(current)) {
                    throw new Error("Server personal state has an invalid shape");
                }
                const revision = response.headers.get("ETag");
                if (!revision) {
                    throw new Error("Server personal state revision missing");
                }
                condition = { "If-Match": revision };
            } else {
                throw new Error("Personal state read failed: HTTP " + response.status);
            }

            const next = apply(current, operation);
            const migrating = local !== null && local.raw !== null;

            if (!migrating && JSON.stringify(next) === JSON.stringify(current)) {
                return next;
            }

            const saved = await fetch(endpoint, {
                method: "POST",
                headers: {
                    ...options.headers,
                    ...condition,
                    "Content-Type": "application/json",
                },
                body: JSON.stringify(next),
                signal: AbortSignal.timeout(10000),
            });

            if (saved.status === 412) continue;

            if (!saved.ok) {
                throw new Error("Personal state write failed: HTTP " + saved.status);
            }

            if (migrating) {
                try {
                    await withPersonalStateLock(key, (snapshot, store) => {
                        if (localStorage.getItem(key) === local.raw &&
                            (snapshot === undefined || snapshot === local.raw)) {
                            store.delete(key);
                            localStorage.removeItem(key);
                        }
                    });
                } catch {
                    // The server write succeeded. Retain the local backup
                    // when its removal cannot be safely coordinated.
                    frontendDiagnosticError(
                        "personal_state_migration_cleanup_error",
                        new Error("Personal state migration cleanup unavailable")
                    );
                }
            }

            return next;
        }

        throw new Error("Personal state changed repeatedly");
    }

    return {
        key,
        server,
        async transact(operation) {
            try {
                return await (
                    server ? transactServer(operation) : transactLocal(operation)
                );
            } catch (error) {
                frontendDiagnosticError(
                    "personal_state_transaction_error",
                    new Error("Personal state transaction unsuccessful")
                );
                throw error;
            }
        },
    };
}
