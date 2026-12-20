const assert = require("node:assert/strict");
const { chromium } = require("playwright");

const origin = "http://127.0.0.1:18080";
const widget = ".visual-fixture-to-do";
const key = "todo-visual-qa-todo";
const endpoint = "/api/personal-state/todo/visual-qa-todo";

async function eventually(predicate, description) {
    for (let attempt = 0; attempt < 100; attempt++) {
        if (await predicate()) return;
        await new Promise(resolve => setTimeout(resolve, 100));
    }
    throw new Error("Timed out: " + description);
}

async function stored(page, server) {
    return page.evaluate(async ({key, endpoint, server}) => {
        if (!server) return JSON.parse(localStorage.getItem(key) || "[]");
        const response = await fetch(endpoint, {
            cache: "no-store",
            headers: {
                "X-Glance-Personal-Scope": pageData.searchHistoryScope,
            },
        });
        if (response.status === 404) return [];
        if (!response.ok) throw new Error("State HTTP " + response.status);
        return response.json();
    }, {key, endpoint, server});
}

async function delayLocalWrites(page) {
    await page.evaluate(() => new Promise((resolve, reject) => {
        const request = indexedDB.open("glance-personal-state-locks", 1);
        request.onerror = reject;
        request.onsuccess = () => {
            const database = request.result;
            const transaction = database.transaction("locks", "readwrite");
            const store = transaction.objectStore("locks");
            const until = performance.now() + 700;

            transaction.oncomplete = () => database.close();
            transaction.onabort = () => database.close();

            function hold() {
                const read = store.get("navigation-test-lock");
                read.onsuccess = () => {
                    if (performance.now() < until) hold();
                };
            }

            hold();
            resolve();
        };
    }));
}

async function run(browser, server) {
    const context = await browser.newContext();
    try {
        if (server) {
            const response = await context.request.post(
                origin + "/api/authenticate",
                {data: {username: "todo-test", password: "fixture-password"}}
            );
            assert.equal(response.status(), 200);
        }

        const page = await context.newPage();
        const errors = [];
        const dialogs = [];

        page.on("pageerror", error => errors.push(error.message));
        page.on("dialog", async dialog => {
            dialogs.push(dialog.type());
            await dialog.dismiss();
        });

        let failWrites = false;

        if (server) {
            await page.route("**/api/personal-state/todo/*", async route => {
                if (route.request().method() === "POST") {
                    await new Promise(resolve => setTimeout(resolve, 700));
                    if (failWrites) {
                        await route.fulfill({status: 503});
                        return;
                    }
                }
                await route.continue();
            });
        }

        await page.goto(origin + "/utilities");

        const input = page.locator(widget + " .todo-input textarea");
        await eventually(() => input.isEnabled(), "To-do initialization");

        for (const task of ["Buy milk", "Buy bread", "Buy eggs"]) {
            await input.fill(task);
            await input.press("Enter");
        }

        await eventually(async () =>
            (await stored(page, server)).length === 3, "initial task persistence");

        if (!server) await delayLocalWrites(page);

        await page.evaluate(selector => {
            document.querySelector(selector + " .todo-item-checkbox").click();
            Array.from(document.querySelectorAll(".desktop-navigation a"))
                .find(link => link.pathname === "/other").click();
        }, widget).catch(error => {
            if (!error.message.includes("Execution context was destroyed")) throw error;
        });

        await page.waitForURL(origin + "/other", {timeout: 10000});

        await eventually(async () => {
            const tasks = await stored(page, server);
            return tasks.length === 3 && tasks[0].checked === true;
        }, "checkbox persistence after navigation");

        await eventually(() =>
            page.locator(widget + " .todo-item-checkbox").first().isChecked(),
            "checkbox rendering after navigation");

        console.log("PASS Checkbox saved before navigation");

        async function navigateAfterChange(action, destination) {
            await eventually(() => page.locator(widget + " .todo-input textarea").isEnabled(),
                "destination initialization");

            if (!server) await delayLocalWrites(page);

            await page.evaluate(({selector, action, destination}) => {
                const list = document.querySelector(selector);

                if (action === "edit") {
                    const text = list.querySelector(".todo-item-text");
                    text.value = "Buy oat milk";
                    text.dispatchEvent(new Event("input", {bubbles: true}));
                } else if (action === "delete") {
                    list.querySelectorAll(".todo-item-delete")[1].click();
                }

                Array.from(document.querySelectorAll(".desktop-navigation a"))
                    .find(link => link.pathname === destination).click();
            }, {selector: widget, action, destination}).catch(error => {
                if (!error.message.includes("Execution context was destroyed")) throw error;
            });

            await page.waitForURL(origin + destination, {timeout: 15000});
        }

        await navigateAfterChange("edit", "/utilities");
        await eventually(async () =>
            (await stored(page, server))[0]?.text === "Buy oat milk",
            "pending text edit persistence");
        console.log("PASS Debounced text edit saved before navigation");

        await navigateAfterChange("delete", "/other");
        await eventually(async () => {
            const tasks = await stored(page, server);
            return tasks.length === 2 &&
                tasks.map(task => task.text).join("|") === "Buy oat milk|Buy eggs";
        }, "task deletion persistence");
        console.log("PASS Deletion saved before navigation");

        await eventually(async () =>
            await page.locator(widget + " .todo-item").count() === 2,
            "reorder initialization");

        const handle = await page.locator(widget + " .todo-item-drag-handle").first().boundingBox();
        const last = await page.locator(widget + " .todo-item").last().boundingBox();
        assert.ok(handle && last);

        await page.mouse.move(handle.x + handle.width / 2, handle.y + handle.height / 2);
        await page.mouse.down();
        await page.mouse.move(handle.x + handle.width / 2, last.y + last.height + 20, {steps: 12});
        await page.locator(widget + " .todo-items > .drag-and-drop-decoy:last-child").waitFor();
        await page.mouse.up();

        await navigateAfterChange("move", "/utilities");
        await eventually(async () => {
            const tasks = await stored(page, server);
            return tasks.map(task => task.text).join("|") === "Buy eggs|Buy oat milk";
        }, "task reorder persistence");
        console.log("PASS Reordering saved before navigation");

        if (server) {
            await eventually(async () =>
                await page.locator(widget + " .todo-item").count() === 2,
                "failure scenario initialization");

            failWrites = true;

            await page.evaluate(selector => {
                document.querySelector(selector + " .todo-item-checkbox").click();
                Array.from(document.querySelectorAll(".desktop-navigation a"))
                    .find(link => link.pathname === "/other").click();
            }, widget);

            await eventually(async () =>
                (await page.locator(widget + " [role=status]").textContent())
                    .includes("Task change not saved"),
                "failed write status");

            assert.equal(page.url(), origin + "/utilities");
            assert.equal((await stored(page, server))[0].checked, false);

            failWrites = false;
            await page.locator(widget).getByRole("button", {name: "Retry", exact: true}).click();

            await eventually(async () =>
                (await stored(page, server))[0].checked === true,
                "successful retry");

            await page.locator(".desktop-navigation a").filter({hasText: "Other"}).click();
            await page.waitForURL(origin + "/other");

            console.log("PASS Failed write blocks navigation and retry restores persistence");
        }

        assert.deepEqual(dialogs, []);
        assert.deepEqual(errors, []);
        console.log("PASS To-do navigation persistence:", server ? "server" : "browser-local");
    } finally {
        await context.close();
    }
}

(async () => {
    const browser = await chromium.launch({
        executablePath: process.env.GLANCE_VISUAL_CHROME || "/usr/bin/google-chrome",
        args: ["--no-sandbox"],
    });
    try {
        await run(browser, process.argv.includes("--server"));
    } finally {
        await browser.close();
    }
})().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
