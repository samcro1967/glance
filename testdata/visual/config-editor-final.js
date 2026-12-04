const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

const footerFixture = [
    "  left: # keep the region comment",
    "    - type: link",
    "      title: Weather",
    "      url: https://weather.example.test/",
    "      position: 3 # weather placement",
    "    - type: link",
    "      title: GlanceApp",
    "      url: https://glance.example.test/",
    "      position: 1 # glance placement",
].join("\n");

async function prepare(directory) {
    const config = path.join(directory, "config");
    const root = path.join(config, "glance.yml");
    const bookmarks = ["- name: Bookmarks review", "  columns:"];
    for (const [size, title, group] of [["small", "Tech Links and Social Media", "Reference"], ["full", "Shopping and Entertainment", "Shopping"], ["small", "Google & Weather", "Weather"]]) {
        bookmarks.push("    - size: " + size, "      widgets:", "        - type: group", "          title: " + title,
            "          widgets:", "            - type: bookmarks", "              title: " + group + " bookmarks",
            "              groups:", "                - title: " + group, "                  links:");
        for (let i = 1; i <= 19; i++) bookmarks.push("                    - title: " + (group === "Weather" && i === 19 ? "The Weather Channel" : group + " link " + i),
            "                      url: https://example.test/" + group.toLowerCase() + "/" + i);
    }
    bookmarks.push("        - type: astronomy", "          title: Night sky", "          latitude: 38.81", "          longitude: -90.7",
        "          timezone: America/Chicago", "          at: 2026-12-02T21:00:00-06:00", "          sections: [sun, moon] # keep");
    await fs.writeFile(path.join(config, "final-bookmarks.yml"), bookmarks.join("\n") + "\n", { mode: 0o600 });
    const source = await fs.readFile(root, "utf8");
    await fs.writeFile(root, source.replace("  left: [] # keep the region comment", footerFixture)
        .replace(/^dashboards:/m, "  $include: final-bookmarks.yml\ndashboards:")
        .replace(/^  Default:/m, "  Default:\n    - bookmarks-review")
        .replace("  Workbench: [second-fixture]\n  Included: [included-news]\n",
            '  "Test":\n    - "second-fixture"\n\n  Admin:\n    - included-news\n    # - disabled-page\n    - second-fixture # keep\n'));
}

const ui = (page, name) => page.locator("[data-inspector-" + name + "]");
const button = (page, name) => page.getByRole("button", { name, exact: true });

async function verifyFooterPreview({ page, base, root, capture, selectItem, submitReview }) {
    const before = await fs.readFile(root, "utf8");
    const editable = () => ui(page, "mode").filter({ hasText: /^Editable$/ }).waitFor();
    const lanes = () => ui(page, "layout").locator(".inspector-footer-map > section").allTextContents();
    const dashboard = await page.context().newPage();
    const dashboardOrder = async () => {
        await dashboard.goto(base + "/editor-fixture");
        return (await dashboard.locator(".footer-micro-group-left a").allTextContents()).map(text => text.trim());
    };
    const item = () => selectItem(page, "GlanceApp, link", ["Footer", "Footer left"]);
    const position = page.locator(".inspector-property").filter({ has: page.locator("dt", { hasText: /^Position$/ }) });
    const stage = async direction => {
        await item();
        await button(page.locator("[data-layout-management]"), "Move " + direction).click();
    };
    const apply = async () => {
        const [result] = await Promise.all([
            page.waitForResponse(reply => new URL(reply.url()).pathname.endsWith("/editor/transactions") && reply.request().method() === "POST"),
            submitReview(page, button(page, "Review & apply")),
        ]);
        assert.equal((await result.json()).outcome, "activated");
        await editable();
    };
    try {
        await ui(page, "dashboard").selectOption("global");
        await editable();
        await item();
        assert.deepEqual(await dashboardOrder(), ["GlanceApp", "Weather"]);
        const accepted = await lanes();
        assert.match(accepted[0], /Position 1.*GlanceApp/);
        assert.equal(await position.getByRole("spinbutton", { name: "Position", exact: true }).inputValue(), "1");
        await stage("down");
        const preview = await lanes();
        assert.match(preview[0], /Position 1.*Weather/);
        assert.match(preview[1], /Position 3.*GlanceApp/);
        assert.match(await position.innerText(), /3\s+Staged position/);
        await capture("footer-draft");
        await selectItem(page, "Weather, link", ["Footer", "Footer left"]);
        assert.match(await position.innerText(), /1\s+Staged position/);
        await item();
        assert.equal(await fs.readFile(root, "utf8"), before);
        await button(page, "Show accepted layout").click();
        assert.deepEqual(await lanes(), accepted);
        assert.equal(await position.getByRole("spinbutton", { name: "Position", exact: true }).inputValue(), "1");
        await button(page, "Preview draft").click();
        assert.deepEqual(await lanes(), preview);
        await button(page, "Undo").click();
        assert.deepEqual(await lanes(), accepted);
        await button(page, "Redo").click();
        assert.deepEqual(await lanes(), preview);
        await button(page, "Discard").click();
        await button(page, "Discard draft").click();
        assert.deepEqual(await lanes(), accepted);
        await stage("down");
        await button(page, "Review & apply").click();
        assert.match(await ui(page, "review").innerText(), /Place GlanceApp after Weather/);
        await capture("footer-review");
        await page.keyboard.press("Escape");
        await apply();
        assert.equal(await fs.readFile(root, "utf8"),
            before.replace("position: 3 # weather", "position: 1 # weather").replace("position: 1 # glance", "position: 3 # glance"));
        assert.deepEqual(await dashboardOrder(), ["Weather", "GlanceApp"]);
        await stage("up");
        assert.deepEqual(await lanes(), accepted);
        await apply();
        assert.equal(await fs.readFile(root, "utf8"), before);
        assert.deepEqual(await dashboardOrder(), ["GlanceApp", "Weather"]);
        await ui(page, "dashboard").selectOption({ label: "Default" });
        await editable();
        console.log("Footer draft, selected positions, review, exact YAML and runtime matched in both directions.");
    } finally {
        await dashboard.close();
    }
}

async function verifyRefreshGating(page, selectItem, capture) {
    const editable = () => ui(page, "mode").filter({ hasText: /^Editable$/ }).waitFor();
    await ui(page, "dashboard").selectOption("global");
    await editable();
    await selectItem(page, "Footer left", ["Footer"]);
    const add = button(page, "Add micro-widget");
    await add.click();
    const library = ui(page, "library");
    await library.waitFor();
    const oldAction = await add.elementHandle();
    const oldChoice = await button(library, "Clock").elementHandle();
    const snapshot = Promise.withResolvers();
    const capability = Promise.withResolvers();
    const snapshotHeld = Promise.withResolvers();
    const capabilityHeld = Promise.withResolvers();
    await page.route("**/api/config-inspector/snapshot", async route => {
        snapshotHeld.resolve();
        await snapshot.promise;
        await route.continue();
    });
    await page.route("**/api/config-inspector/editor?scope=**", async route => {
        capabilityHeld.resolve();
        await capability.promise;
        await route.continue();
    });
    const check = async () => {
        assert.equal(await ui(page, "mode").innerText(), "Refreshing");
        assert.equal(await library.isVisible(), false);
        assert.equal(await page.locator("[data-editor-handle]:enabled:visible").count(), 0);
        await oldAction.evaluate(action => action.focus());
        await page.keyboard.press("Enter");
        await oldAction.dispatchEvent("click");
        await oldChoice.dispatchEvent("click");
        assert.equal(await page.locator("dialog[open]").count(), 0);
        assert.equal(await ui(page, "pending-count").isVisible(), false);
    };
    try {
        // A browser restore can refresh while its prior view has a modal open.
        await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true })));
        await snapshotHeld.promise;
        await check();
        await capture("refresh-gated");
        snapshot.resolve();
        await capabilityHeld.promise;
        await check();
    } finally {
        snapshot.resolve();
        capability.resolve();
        await page.unrouteAll({ behavior: "wait" });
    }
    await editable();
    await add.focus();
    await page.keyboard.press("Enter");
    await library.waitFor();
    await page.keyboard.press("Escape");
    assert.equal(await add.evaluate(action => document.activeElement === action), true);
    await ui(page, "dashboard").selectOption({ label: "Default" });
    await editable();
    console.log("Snapshot and capability refresh blocked stale keyboard and dialog actions, then restored editing.");
}

async function run({ browser, directory, base, workspace, signIn, selectItem, submitReview }) {
    const baseline = process.env.GLANCE_EDITOR_FINAL_BASELINE === "1";
    const file = path.join(directory, "config/final-bookmarks.yml");
    const original = await fs.readFile(file, "utf8");
    for (const [device, width, height] of [["desktop", 1440, 900], ["tablet", 820, 1010], ["mobile", 390, 844]]) {
        for (const light of [false, true]) {
            const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width, height }, hasTouch: width < 1100 });
            const id = device + (light ? "-light" : "-dark");
            try {
                await signIn(context, "fixture-layout-writer", base);
                if (light) await context.addCookies([{ name: "theme", value: "daylight", url: base }]);
                const page = await context.newPage();
                const errors = [];
                page.on("pageerror", error => errors.push(error.message));
                const capture = async name => {
                    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), name + " overflow");
                    if (process.env.GLANCE_EDITOR_SCREENSHOTS) {
                        await page.screenshot({ path: path.join(process.env.GLANCE_EDITOR_SCREENSHOTS, id + "-" + name + ".png") });
                    }
                };
                const editable = () => ui(page, "mode").filter({ hasText: /^Editable$/ }).waitFor();
                const pane = name => page.locator("[data-panel-target=" + name + "]");
                const choose = async name => {
                    await ui(page, "page").selectOption({ label: name });
                    await editable();
                    if (width < 1100) await pane("layout").click();
                };
                await page.goto(base + workspace);
                await editable();
                if (!baseline && device === "desktop" && !light) {
                    const root = path.join(directory, "config/glance.yml");
                    const before = await fs.readFile(root, "utf8");
                    const testBlock = '  "Test":\n    - "second-fixture"\n';
                    const adminBlock = "  Admin:\n    - included-news\n    # - disabled-page\n    - second-fixture # keep\n";
                    assert.ok(before.includes(testBlock + "\n" + adminBlock));
                    const dashboard = ui(page, "dashboard");
                    const chooseDashboard = async label => {
                        await dashboard.selectOption({ label });
                        await editable();
                    };
                    const menu = async kind => {
                        const trigger = page.locator('[data-navigation-actions="' + kind + '"]');
                        await trigger.click();
                        const panel = ui(page, "item-actions");
                        await panel.waitFor();
                        assert.equal(await ui(page, "item-actions-title").textContent(), kind === "dashboard" ? "Configuration" : "Page");
                        return panel;
                    };
                    const checkMovement = async (label, up, down) => {
                        await chooseDashboard(label);
                        const panel = await menu("dashboard");
                        assert.equal(await button(panel, "Move dashboard up").count(), Number(up));
                        assert.equal(await button(panel, "Move dashboard down").count(), Number(down));
                        await page.keyboard.press("Escape");
                    };
                    await checkMovement("Default", false, true);
                    await checkMovement("Test", true, true);
                    await checkMovement("Admin", true, false);
                    await menu("page");
                    await page.keyboard.press("Escape");
                    const move = async (label, direction, expected) => {
                        await chooseDashboard(label);
                        await button(await menu("dashboard"), "Move dashboard " + direction).click();
                        const [result] = await Promise.all([
                            page.waitForResponse(response => new URL(response.url()).pathname === "/api/config-inspector/editor/transactions" && response.request().method() === "POST"),
                            submitReview(page, button(page, "Review & apply")),
                        ]);
                        assert.equal((await result.json()).outcome, "activated");
                        await editable();
                        assert.equal(await fs.readFile(root, "utf8"), expected);
                        assert.equal(await dashboard.locator("option:checked").textContent(), label);
                    };
                    const swapped = before.replace(testBlock + "\n" + adminBlock, adminBlock + "\n" + testBlock);
                    await move("Test", "down", swapped);
                    await move("Test", "up", before);
                    await move("Admin", "up", swapped);
                    await move("Admin", "down", before);
                    await chooseDashboard("Default");
                    console.log("Dashboard movement in both directions preserved commented memberships and restored exact YAML; menu headings passed.");
                    await verifyFooterPreview({ page, base, root, capture, selectItem, submitReview });
                    await verifyRefreshGating(page, selectItem, capture);
                }
                assert.equal(await page.locator("meta[name=color-scheme]").getAttribute("content"), light ? "light" : "dark");
                await choose("Hearth review");
                if (width < 1100) await pane("structure").click();
                await selectItem(page, "A long family schedule title that should remain readable in a very narrow nested panel, clock",
                    ["Hearth review", "Column 1 · medium", "Recipes and routines, group", "Morning routine, group", "Daily reading and notes, group"]);
                if (width < 1100) await pane("layout").click();
                await capture("hearth-long-title");
                await button(page, "Focus Column 3 · medium").click();
                await ui(page, "layout").getByText("Empty region", { exact: true }).waitFor();
                await capture("hearth-column-3");
                await choose("Bookmarks review");
                const layout = ui(page, "layout");
                await capture("bookmarks-columns");
                const columns = layout.locator(".inspector-columns > [data-width]");
                if (!baseline && width >= 1100) {
                    const widths = () => columns.evaluateAll(items => items.map(item => item.offsetWidth));
                    const equal = await widths();
                    assert.ok(Math.max(...equal) - Math.min(...equal) <= 1, String(equal));
                    const divider = page.getByRole("separator", { name: "Resize Column 1", exact: true });
                    await divider.press("End");
                    assert.ok((await widths())[0] > equal[0]);
                    const changed = await widths();
                    assert.equal(changed[1], 160);
                    assert.equal(await divider.getAttribute("aria-valuemin"), "160");
                    await page.reload();
                    await editable();
                    assert.deepEqual(await widths(), changed);
                    await button(page, "Reset column widths").click();
                    assert.deepEqual(await widths(), equal);
                    const box = await divider.boundingBox();
                    await page.mouse.move(box.x + box.width / 2, box.y + 24);
                    await page.mouse.down();
                    await page.mouse.move(box.x + box.width / 2 + 26, box.y + 24);
                    await page.mouse.up();
                    assert.ok((await widths())[0] > equal[0]);
                    await capture("bookmarks-resized");
                    await button(page, "Reset column widths").click();
                    assert.equal(await fs.readFile(file, "utf8"), original);
                }
                await button(page.getByRole("group", { name: "Layout disclosure" }), "Expand all").click();
                const deep = button(layout, "The Weather Channel");
                await deep.click();
                if (!baseline && width >= 740) {
                    const groups = layout.locator('[data-layout-group-boundary][data-layout-collection="collection-item"]');
                    assert.deepEqual(await groups.evaluateAll(items => items.map(item => item.querySelector("button").title)),
                        ["Reference", "Shopping", "Weather"]);
                    assert.equal(await ui(page, "outline").locator("[data-layout-group-boundary]").count(), 0);
                    assert.equal(await layout.locator('[data-layout-collection="collection"][data-layout-group-boundary]').count(), 0);
                    await capture("bookmarks-named-boundaries");
                }
                if (width >= 740) {
                    assert.equal(await deep.getAttribute("aria-pressed"), "true");
                    const management = page.locator("[data-layout-management]");
                    await button(management, "Move up").waitFor();
                    const name = page.locator("#inspector-selection");
                    assert.equal(await name.textContent(), "The Weather Channel");
                }
                await capture("bookmarks-deep-selection");
                if (width < 740) await button(page, "Back to Layout").click();
                if (!baseline) {
                    const tools = page.locator("[data-layout-management]");
                    await button(tools, "Move up").waitFor();
                    const box = await tools.boundingBox();
                    assert.ok(box.y >= -1 && box.y + box.height <= height, "Layout management scrolled away: " + JSON.stringify(box));
                    assert.equal(await ui(page, "selection-context").getByRole("button").count(), 0);
                }
                if (width < 1100) await pane("structure").click();
                await selectItem(page, "Night sky, astronomy", ["Bookmarks review", "Column 3 · small"]);
                await capture("astronomy-settings");
                if (width < 740) await pane("structure").click();
                await selectItem(page, baseline ? "Section 1" : "Sun",
                    ["Bookmarks review", "Column 3 · small", "Night sky, astronomy", "Sections"]);
                await capture("astronomy-section");
                if (!baseline && device === "desktop" && !light) {
                    const value = page.getByRole("combobox", { name: "Value", exact: true });
                    await value.selectOption("events");
                    await submitReview(page, button(page, "Review & apply"));
                    await editable();
                    assert.equal(await fs.readFile(file, "utf8"), original.replace("[sun, moon]", "[events, moon]"));
                    await value.selectOption("sun");
                    await submitReview(page, button(page, "Review & apply"));
                    await editable();
                    assert.equal(await fs.readFile(file, "utf8"), original);
                    await choose("Hearth review");
                    if (width < 1100) await pane("layout").click();
                    const sizes = page.getByRole("combobox", { name: "Dashboard column sizes", exact: true });
                    const hearthFile = path.join(directory, "config/hearth.yml");
                    const hearthBefore = await fs.readFile(hearthFile, "utf8");
                    await sizes.selectOption("small,full,small");
                    assert.equal(await sizes.inputValue(), "small,full,small");
                    assert.equal(await fs.readFile(hearthFile, "utf8"), hearthBefore);
                    assert.deepEqual(await layout.locator(".inspector-columns > [data-width]").evaluateAll(items => items.map(item => item.dataset.width)),
                        ["small", "full", "small"]);
                    await button(page, "Review & apply").click();
                    await capture("dashboard-sizes-review");
                    await button(ui(page, "review"), "Apply changes").click();
                    await editable();
                    const after = await fs.readFile(hearthFile, "utf8");
                    assert.deepEqual([...after.matchAll(/^    - size: (.+)$/gm)].map(match => match[1]), ["small", "full", "small"]);
                    await sizes.selectOption("medium,medium,medium");
                    await submitReview(page, button(page, "Review & apply"));
                    await editable();
                    assert.equal(await fs.readFile(hearthFile, "utf8"), hearthBefore);
                }
                let delivered = false;
                await page.clock.install();
                await page.route("**/api/config-inspector/editor?scope=**", async route => {
                    const response = await route.fetch();
                    const data = await response.json();
                    delivered = true;
                    await route.fulfill({ response, json: { ...data, expires: new Date(Date.now() + 10000).toISOString() } });
                });
                await choose("Editor fixture");
                if (width < 1100) await pane("structure").click();
                await selectItem(page, "Editor fixture");
                if (width < 740) await pane("properties").click();
                const secondFile = path.join(directory, "config/glance.yml");
                const beforeExpiry = await fs.readFile(secondFile, "utf8");
                await page.getByRole("combobox", { name: "Width", exact: true }).selectOption("wide");
                await button(page, "Review & apply").click();
                await ui(page, "review").waitFor();
                await page.clock.fastForward(11000);
                await ui(page, "edit-status").filter({ hasText: /session expired/ }).waitFor();
                assert.ok(delivered);
                assert.equal(await button(page, "Review & apply").isVisible(), false);
                assert.equal(await ui(page, "review").isVisible(), false);
                assert.match(await ui(page, "edit-status").textContent(), /Staged changes were discarded/);
                assert.equal(await fs.readFile(secondFile, "utf8"), beforeExpiry);
                assert.equal(await button(page, "Refresh").isEnabled(), true);
                await page.evaluate(() => window.scrollTo(0, 0));
                if (!baseline) assert.equal(await ui(page, "mode").textContent(), "Read only · Session expired");
                await capture("expired");
                await page.unrouteAll({ behavior: "wait" });
                await button(page, "Refresh").click();
                await editable();
                assert.deepEqual(errors, []);
                assert.equal(await fs.readFile(file, "utf8"), original);
                console.log("Final editor scenarios passed", id);
            } finally {
                await context.close();
            }
        }
    }
}

if (require.main === module) prepare(process.argv[2]).catch(error => { console.error(error); process.exitCode = 1; });
module.exports = { run };
