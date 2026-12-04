import { createPersonalState } from "./personal-state.js";

export const projectAcknowledgmentLimit = 512;
export const projectDisplayLimit = 20;

export function validProjectID(id) {
    return typeof id === "string" && id.length <= 96 &&
        /^[a-z0-9]+(?:-[a-z0-9]+)*$/.exec(id)?.[0] === id;
}

function validIDs(ids, limit = projectAcknowledgmentLimit) {
    return Array.isArray(ids) && ids.length <= limit && ids.every(validProjectID) &&
        new Set(ids).size === ids.length;
}

export function mergeProjectAcknowledgments(previous, incoming) {
    if (!validIDs(previous) || !validIDs(incoming, projectDisplayLimit)) throw new Error("Invalid announcement state");
    const union = [...new Set([...previous, ...incoming])];
    if (union.length > projectAcknowledgmentLimit) throw new Error("Announcement state is full");
    return union;
}

// A single transaction reads and merges the scope record, including when
// multiple tabs write at the same time or Web Locks are unavailable over HTTP.
function browserProjectState(scope) {
    const database = new Promise((resolve, reject) => {
        const request = indexedDB.open("glance-project-announcement", 1);
        request.onupgradeneeded = () => request.result.createObjectStore("read");
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
    });
    async function transaction(ids) {
        const db = await database;
        return new Promise((resolve, reject) => {
            const tx = db.transaction("read", ids ? "readwrite" : "readonly");
            const store = tx.objectStore("read");
            let value;
            const request = store.get(scope);
            request.onsuccess = () => {
                try {
                    const old = request.result ?? [];
                    if (!validIDs(old)) throw new Error("Invalid announcement state");
                    value = ids ? mergeProjectAcknowledgments(old, ids) : old;
                    if (ids) store.put(value, scope);
                } catch {
                    tx.abort();
                }
            };
            tx.oncomplete = () => resolve(value);
            tx.onabort = () => reject(tx.error ?? new Error("Announcement state transaction failed"));
        });
    }
    return { load: () => transaction(), acknowledge: ids => transaction(ids) };
}

export function createProjectAnnouncementState(data, server) {
    const scope = data.searchHistoryScope;
    if (!server) return browserProjectState(`${data.baseURL}:${scope}`);
    let failed = false;
    const state = createPersonalState("project-announcement", "read", {
        storage: "server",
        timeout: 8000,
        headers: { "X-Glance-Personal-Scope": scope },
        onError: () => { failed = true; },
    });
    return {
        async load() {
            failed = false;
            const ids = await state.load([], validIDs);
            if (failed) throw new Error("Announcement state unavailable");
            return ids;
        },
        async acknowledge(ids) {
            if (!validIDs(ids, projectDisplayLimit) || !await state.save(ids)) {
                throw new Error("Announcement state could not be saved");
            }
            return ids;
        },
    };
}
