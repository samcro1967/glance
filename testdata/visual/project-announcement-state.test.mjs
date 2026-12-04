import assert from "node:assert/strict";
import test from "node:test";
globalThis.pageData = {};
const { mergeProjectAcknowledgments, validProjectID } = await import("../../internal/glance/static/js/project-announcement-state.js");

test("Wiki identifiers use literal ASCII and are bounded", () => {
    assert.equal(validProjectID("2026-12-03-welcome"), true);
    for (const id of ["", "unicode‐hyphen", "trailing\n", "../page", "page%2fother", "page?edit", "page#fragment", "https:page", "é", "a".repeat(97)]) {
        assert.equal(validProjectID(id), false, id);
    }
});

test("a displayed acknowledgment snapshot merges with earlier reads without marking later arrivals", () => {
    assert.deepEqual(mergeProjectAcknowledgments(["previous", "both"], ["both", "displayed"]), ["previous", "both", "displayed"]);
    assert.throws(() => mergeProjectAcknowledgments([], ["duplicate", "duplicate"]));
    const capacity = Array.from({ length: 512 }, (_, index) => "notice-" + index);
    assert.throws(() => mergeProjectAcknowledgments(capacity, ["new"]));
    assert.deepEqual(mergeProjectAcknowledgments(capacity, ["notice-0"]), capacity);
});
