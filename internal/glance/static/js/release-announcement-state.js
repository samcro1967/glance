import { createPersonalState } from "./personal-state.js";

const RELEASE_PATTERN = /^v([0-9]+)\.([0-9]+)\.([0-9]+)-samcro1967\.r([0-9]+)$/;
const MAX_RELEASE_COMPONENT = 9223372036854775807n;

export function parseReleaseVersion(version) {
    if (typeof version !== "string" || version.length > 126) return null;
    const match = RELEASE_PATTERN.exec(version);
    if (!match || match[0] !== version) return null;
    const components = match.slice(1).map(value => BigInt(value));
    return components.every(value => value <= MAX_RELEASE_COMPONENT) ? components : null;
}

export function compareReleaseVersions(left, right) {
    const a = parseReleaseVersion(left);
    const b = parseReleaseVersion(right);
    if (!a || !b) return null;

    for (let i = 0; i < a.length; i++) {
        if (a[i] < b[i]) return -1;
        if (a[i] > b[i]) return 1;
    }
    return 0;
}

export function highestAcknowledgedRelease(previous, incoming) {
    if (!parseReleaseVersion(incoming)) return previous;
    if (!parseReleaseVersion(previous)) return incoming;
    return compareReleaseVersions(incoming, previous) > 0 ? incoming : previous;
}

export function shouldAnnounceRelease(installed, acknowledged, notesAvailable) {
    if (!notesAvailable || !parseReleaseVersion(installed)) return false;
    if (!parseReleaseVersion(acknowledged)) return true;
    return compareReleaseVersions(installed, acknowledged) > 0;
}

export function createReleaseAnnouncementState(data, onError) {
    const server = data.releaseAnnouncementServerState === true;
    const id = server ? "installed" : `${data.baseURL}:${data.searchHistoryScope}:installed`;
    const state = createPersonalState("release-announcement", id, {
        storage: server ? "server" : "browser",
        keepalive: true,
        onError,
        mergeLocal: highestAcknowledgedRelease,
    });

    return {
        load() {
            return state.load(null, value => parseReleaseVersion(value) !== null);
        },
        acknowledge(version) {
            if (!parseReleaseVersion(version)) return false;
            if (!server && globalThis.navigator?.locks) {
                return navigator.locks.request(`glance-release-announcement:${id}`, () => state.save(version));
            }
            return state.save(version);
        },
    };
}
