import assert from "node:assert/strict";
import fs from "node:fs/promises";
import test from "node:test";
import { webcrypto } from "node:crypto";

globalThis.crypto ??= webcrypto;

const source = (await fs.readFile(
    "internal/glance/static/js/todo-state.js", "utf8"
)).replace(
    /^import .*personal-state\.js";$/m,
    ""
);

const { normalizeTodoItems, applyTodoOperation } = await import(
    "data:text/javascript;base64," + Buffer.from(source).toString("base64")
);

const task = (id, text, checked = false) => ({ id, text, checked });

test("legacy tasks retain order, content and completion with stable unique IDs", () => {
    const legacy = [
        { text: "Milk", checked: true },
        { text: "Milk", checked: false },
        { text: "Bread" },
    ];
    const normalized = normalizeTodoItems(legacy);

    assert.deepEqual(
        normalized.map(({ text, checked }) => ({ text, checked })),
        [
            { text: "Milk", checked: true },
            { text: "Milk", checked: false },
            { text: "Bread", checked: false },
        ]
    );
    assert.equal(new Set(normalized.map(item => item.id)).size, 3);
    assert.deepEqual(normalizeTodoItems(normalized), normalized);
});

test("independent additions preserve existing tasks and allow duplicate text", () => {
    const initial = [task("a", "Milk")];
    const next = applyTodoOperation(initial, {
        type: "add", id: "b", text: "Milk",
    });
    assert.deepEqual(next, [task("a", "Milk"), task("b", "Milk")]);
    assert.deepEqual(initial, [task("a", "Milk")]);
    assert.deepEqual(applyTodoOperation(next, {
        type: "add", id: "b", text: "Milk",
    }), next);
});

test("prepend preserves subsequent additions and existing ordering", () => {
    const initial = [task("a", "A"), task("b", "B")];
    assert.deepEqual(applyTodoOperation(initial, {
        type: "add", id: "c", text: "C", prepend: true,
    }), [task("c", "C"), ...initial]);
});

test("concurrent changes to different task fields are preserved", () => {
    const initial = [task("a", "Milk", true), task("b", "Bread")];
    assert.deepEqual(applyTodoOperation(initial, {
        type: "edit", id: "a", previous: "Milk", value: "Whole milk",
    }), [task("a", "Whole milk", true), task("b", "Bread")]);
});

test("stale edits cannot overwrite a concurrent change", () => {
    const initial = [task("a", "Whole milk")];
    assert.throws(() => applyTodoOperation(initial, {
        type: "edit", id: "a", previous: "Milk", value: "Skim milk",
    }), /changed by another client/);

    assert.deepEqual(applyTodoOperation(initial, {
        type: "edit", id: "a", previous: "Milk", value: "Whole milk",
    }), initial);
});

test("deletion is idempotent and stale edits never resurrect deleted tasks", () => {
    const initial = [task("a", "A"), task("b", "B")];
    const remaining = applyTodoOperation(initial, {
        type: "delete", id: "a",
    });
    assert.deepEqual(remaining, [task("b", "B")]);
    assert.deepEqual(applyTodoOperation(remaining, {
        type: "delete", id: "a",
    }), remaining);
    assert.throws(() => applyTodoOperation(remaining, {
        type: "edit", id: "a", previous: "A", value: "Changed",
    }), /deleted by another client/);
});

test("reordering preserves independently added tasks", () => {
    const initial = [task("a", "A"), task("b", "B"), task("c", "C")];
    assert.deepEqual(applyTodoOperation(initial, {
        type: "move", id: "b", beforeID: "a",
    }), [task("b", "B"), task("a", "A"), task("c", "C")]);
    assert.throws(() => applyTodoOperation(initial, {
        type: "move", id: "b", beforeID: "missing",
    }), /destination task was deleted/);
});

test("malformed stored lists are rejected rather than silently replaced", () => {
    assert.throws(() => normalizeTodoItems(null));
    assert.throws(() => normalizeTodoItems([null]));
    assert.throws(() => normalizeTodoItems([{ text: 123 }]));
    assert.throws(() => normalizeTodoItems([{ checked: "true" }]));
});
