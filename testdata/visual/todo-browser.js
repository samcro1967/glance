const assert = require("node:assert/strict");
const { chromium } = require("playwright");

const widget = ".visual-fixture-to-do";
const input = widget + " .todo-input textarea";
const key = "todo-visual-qa-todo";
const path = "/api/personal-state/todo/visual-qa-todo";

async function eventually(predicate, description) {
    for (let attempt = 0; attempt < 100; attempt++) {
        if (await predicate()) return;
        await new Promise(resolve => setTimeout(resolve, 100));
    }
    throw new Error("Timed out: " + description);
}

async function rendered(page, selector = widget) {
    return page.locator(selector + " .todo-item-text")
        .evaluateAll(fields => fields.map(field => field.value));
}

async function stored(page, server) {
    return page.evaluate(async ({key, path, server}) => {
        if (!server) return JSON.parse(localStorage.getItem(key) || "[]");

        const response = await fetch(path, {
            cache: "no-store",
            headers: {
                "X-Glance-Personal-Scope": pageData.searchHistoryScope,
            },
        });
        if (response.status === 404) return [];
        if (!response.ok) throw new Error("State HTTP " + response.status);
        return response.json();
    }, {key, path, server});
}

async function add(page, text) {
    await page.evaluate(({selector, value}) => {
        const field = document.querySelector(selector);
        field.value = value;
        field.dispatchEvent(new Event("input", {bubbles: true}));
        field.dispatchEvent(new KeyboardEvent("keydown", {
            key: "Enter", bubbles: true, cancelable: true,
        }));
    }, {selector: input, value: text});
}

async function run(browser, origin, server = false) {
    const aContext = await browser.newContext();
    const bContext = server ? await browser.newContext() : aContext;

    try {
        if (server) {
            for (const context of [aContext, bContext]) {
                const result = await context.request.post(origin + "/api/authenticate", {
                    data: {username: "todo-test", password: "fixture-password"},
                });
                assert.equal(result.status(), 200);
            }
        }

        const pages = [await aContext.newPage(), await bContext.newPage()];
        const errors = [];
        for (const page of pages) {
            page.on("pageerror", error => errors.push(error.message));
        }

        await Promise.all(pages.map(page => page.goto(origin + "/utilities")));

        for (const page of pages) {
            await eventually(
                () => page.locator(input).isEnabled(),
                "To-do initialization"
            );
        }

        for (let round = 1; round <= 3; round++) {
            await Promise.all(pages.map((page, index) =>
                add(page, "Round " + round + " client " + index)));

            await new Promise(resolve => setTimeout(resolve, 1500));

            for (const [index, page] of pages.entries()) {
                console.log("Round", round, "client", index, JSON.stringify({
                    stored: await stored(page, server),
                    rendered: await rendered(page),
                    errors,
                }));
            }

            await eventually(async () => {
                const tasks = await stored(pages[0], server);
                return tasks.length === round * 2;
            }, "concurrent writes round " + round);
        }

        const tasks = await stored(pages[0], server);
        assert.equal(new Set(tasks.map(task => task.id)).size, 6);
        assert.equal(new Set(tasks.map(task => task.text)).size, 6);

        for (const page of pages) {
            await page.evaluate(() => window.dispatchEvent(new Event("focus")));
            await eventually(async () =>
                (await rendered(page)).length === 6,
                "cross-client synchronization");
        }

        if (server) {
            for (const page of pages) {
                await eventually(async () =>
                    (await rendered(page, ".visual-fixture-to-do-mirror")).length === 6,
                    "same-page matching widget IDs");
            }

            const incorrectScope = await pages[0].evaluate(async path =>
                (await fetch(path, {
                    headers: {"X-Glance-Personal-Scope": "wrong-identity"},
                })).status, path);

            assert.equal(incorrectScope, 403);
            console.log("PASS To-do mismatched session identity rejected");
        }

        await Promise.all(pages.map(page => page.reload()));

        for (const page of pages) {
            await eventually(async () =>
                (await rendered(page)).length === 6,
                "persistence after reload");
        }

        assert.deepEqual(errors, []);
        console.log("PASS To-do " + (server ? "server" : "browser-local") +
            " concurrent persistence and synchronization");
    } finally {
        await aContext.close();
        if (bContext !== aContext) await bContext.close();
    }
}

module.exports = { run };

if (require.main === module) {
    (async () => {
        const browser = await chromium.launch({
            executablePath: process.env.GLANCE_VISUAL_CHROME || "/usr/bin/google-chrome",
            args: ["--no-sandbox"],
        });
        try {
            await run(browser, "http://127.0.0.1:18080", process.argv.includes("--server"));
        } finally {
            await browser.close();
        }
    })().catch(error => {
        console.error(error);
        process.exitCode = 1;
    });
}
