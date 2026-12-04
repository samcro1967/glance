import assert from "node:assert/strict";
import fs from "node:fs/promises";
import test from "node:test";

const diagnosticsURL = "data:text/javascript,export function frontendDiagnosticError() {}";
const encodeModule = source => `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
const shared = (await fs.readFile("internal/glance/static/js/personal-state.js", "utf8"))
    .replace("./diagnostics.js", diagnosticsURL);
const source = (await fs.readFile("internal/glance/static/js/release-announcement-state.js", "utf8"))
    .replace("./personal-state.js", encodeModule(shared));

const {
    parseReleaseVersion,
    compareReleaseVersions,
    highestAcknowledgedRelease,
    shouldAnnounceRelease,
    createReleaseAnnouncementState,
} = await import(encodeModule(source));

const older = "v1.2.3-samcro1967.r009";
const current = "v1.2.3-samcro1967.r010";
const newer = "v1.2.3-samcro1967.r100";

test("Formal release versions use numeric component ordering", () => {
    assert.equal(compareReleaseVersions(current, older), 1);
    assert.equal(compareReleaseVersions(newer, current), 1);
    assert.equal(compareReleaseVersions(older, newer), -1);
    assert.equal(compareReleaseVersions(current, current), 0);
    assert.equal(compareReleaseVersions("v1.3.0-samcro1967.r001", newer), 1);
    assert.equal(compareReleaseVersions("v2.0.0-samcro1967.r001", newer), 1);
    assert.equal(compareReleaseVersions("v1.2.4-samcro1967.r001", newer), 1);

    for (const invalid of [
        null, undefined, 123, {}, "", "dev", "v1.2.3",
        "v1.2.3-other.r001", current + "\n",
        "v9223372036854775808.0.0-samcro1967.r001",
    ]) {
        assert.equal(parseReleaseVersion(invalid), null);
    }
});

test("Automatic announcements require notes and a newer formal release", () => {
    assert.equal(shouldAnnounceRelease(current, null, true), true);
    assert.equal(shouldAnnounceRelease(current, older, true), true);
    assert.equal(shouldAnnounceRelease(current, current, true), false);
    assert.equal(shouldAnnounceRelease(older, current, true), false);
    assert.equal(shouldAnnounceRelease(current, newer, true), false);
    assert.equal(shouldAnnounceRelease(newer, current, true), true);
    assert.equal(shouldAnnounceRelease(current, null, false), false);
    assert.equal(shouldAnnounceRelease("dev", null, true), false);
    assert.equal(highestAcknowledgedRelease(newer, older), newer);
    assert.equal(highestAcknowledgedRelease(null, current), current);
});

async function withEnvironment(callback) {
    const previous = {
        pageData: globalThis.pageData,
        localStorage: globalThis.localStorage,
        fetch: globalThis.fetch,
    };
    const values = new Map();
    const requests = [];
    globalThis.pageData = {
        baseURL: "/glance",
        personalStateEnabled: true,
        searchHistoryScope: "alice",
        releaseAnnouncementServerState: false,
    };
    globalThis.localStorage = {
        getItem: key => values.get(key) ?? null,
        setItem: (key, value) => values.set(key, String(value)),
        removeItem: key => values.delete(key),
    };
    globalThis.fetch = async (url, options = {}) => {
        requests.push({ url, options });
        const status = options.method === "POST" ? 204 : 404;
        return { status, ok: status === 204 };
    };

    try {
        await callback(values, requests);
    } finally {
        Object.assign(globalThis, previous);
    }
}

test("Browser acknowledgments remain bounded and scoped", async () => {
    await withEnvironment(async (values, requests) => {
        const first = createReleaseAnnouncementState(pageData);
        const staleTab = createReleaseAnnouncementState(pageData);

        assert.equal(await first.load(), null);
        first.acknowledge(current);
        first.acknowledge(newer);
        staleTab.acknowledge(older);
        assert.equal(await first.load(), newer);
        assert.equal(values.size, 1);

        const otherUser = createReleaseAnnouncementState({
            ...pageData, searchHistoryScope: "bob",
        });
        const otherInstance = createReleaseAnnouncementState({
            ...pageData, baseURL: "/other",
        });
        assert.equal(await otherUser.load(), null);
        assert.equal(await otherInstance.load(), null);
        assert.equal(requests.length, 0);
    });
});

test("Server acknowledgments never migrate browser state", async () => {
    await withEnvironment(async (values, requests) => {
        createReleaseAnnouncementState(pageData).acknowledge(newer);

        const server = createReleaseAnnouncementState({
            ...pageData, releaseAnnouncementServerState: true,
        });
        assert.equal(await server.load(), null);
        server.acknowledge(current);
        await new Promise(resolve => setTimeout(resolve, 0));

        assert.equal(values.size, 1);
        assert.equal(requests.length, 2);
        assert.equal(requests[0].url, "/glance/api/personal-state/release-announcement/installed");
        assert.equal(requests[1].options.method, "POST");
        assert.equal(requests[1].options.body, JSON.stringify(current));
        assert.equal(requests[1].options.keepalive, true);
    });
});

 test("Acknowledgment reports persistence success and failure", async () => {
    await withEnvironment(async () => {
        const state = createReleaseAnnouncementState(pageData);
        assert.equal(await state.acknowledge(current), true);
        assert.equal(await state.acknowledge("dev"), false);
        let failed = false;
        const server = createReleaseAnnouncementState({...pageData, releaseAnnouncementServerState: true}, () => { failed = true; });
        globalThis.fetch = async () => ({ok: false, status: 503});
        assert.equal(await server.acknowledge(current), false);
        assert.equal(failed, true);
    });
});
