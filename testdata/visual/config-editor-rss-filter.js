"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

async function run({ browser, directory, base, workspace, signIn, selectItem, submitReview }) {
    const root = path.join(directory, "config/glance.yml");
    const original = await fs.readFile(root, "utf8");
    for (const value of ["RSS filter acceptance", "Docker", "C++", "sponsored", "AT&T", "security", ".NET", "beta"]) {
        assert.ok(original.includes(value), "Fixture missing " + value);
    }
    const context = await browser.newContext({ ignoreHTTPSErrors: true });
    try {
        await signIn(context, "fixture-writer");
        const page = await context.newPage();
        page.setDefaultTimeout(15000);
        assert.equal((await page.goto(base + workspace + "?dashboard=0&page=1")).status(), 200);

        const expand = async item => {
            if (await item.getAttribute("aria-expanded") === "false") {
                await item.locator(":scope > .inspector-tree-line [data-tree-toggle]").click();
            }
        };
        const choose = async item => item.locator(":scope > .inspector-tree-line .inspector-tree-label").click();
        const management = page.locator("[data-layout-management]");
        const review = async () => {
            await submitReview(page, page.getByRole("button", { name: "Review & apply", exact: true }));
            await page.getByText("Changes applied.", { exact: true }).waitFor();
        };
        const selectList = async (level, filter) => {
            await page.reload();
            await page.locator("[data-inspector-mode]").getByText("Editable", { exact: true }).waitFor();
            await selectItem(page, "RSS filter acceptance, rss", ["Second fixture", "Head widgets"]);
            const tree = page.getByRole("tree", { name: "Configuration structure" });
            const rss = tree.getByRole("treeitem", { name: "RSS filter acceptance, rss", exact: true });
            await expand(rss);
            let owner = rss;
            if (level === "feed") {
                const feeds = rss.getByRole("treeitem", { name: "Feeds", exact: true });
                await expand(feeds);
                const feedItems = feeds.locator(":scope > [role=group] > [role=treeitem]");
                assert.equal(await feedItems.count(), 1, "One configured feed must map to one editor tree entry");
                owner = feedItems.first();
                await expand(owner);
                const children = await owner.locator(":scope > [role=group] > [role=treeitem]").evaluateAll(
                    nodes => nodes.map(node => node.getAttribute("aria-label"))
                );
                assert.ok(children.includes("Include") && children.includes("Exclude"),
                    "Per-feed filter collections are not visible: " + JSON.stringify(children));
            }
            const list = owner.getByRole("treeitem", { name: filter, exact: true });
            await choose(list);
            const layout = page.getByRole("button", { name: "Layout", exact: true });
            if (await layout.isVisible()) await layout.click();
            await expand(list);
            const count = await list.locator(":scope > [role=group] > [role=treeitem]").count();
            return { list, count };
        };

        for (const [level, filter, value] of [
            ["widget", "Include", "observability"],
            ["widget", "Exclude", "advertisement"],
            ["feed", "Include", "open source"],
            ["feed", "Exclude", "release candidate"],
        ]) {
            const label = "Add " + filter.toLowerCase();
            const selected = await selectList(level, filter);
            await management.getByRole("button", { name: label, exact: true }).click();
            const dialog = page.getByRole("dialog", { name: label, exact: true });
            await dialog.locator("form.inspector-creation-form input[type=text]").fill(value);
            await dialog.getByRole("button", { name: "Stage creation", exact: true }).click();
            assert.equal(await fs.readFile(root, "utf8"), original, "Staging modified YAML");
            await review();
            const modified = await fs.readFile(root, "utf8");
            assert.ok(modified.includes(value), "Missing persisted " + level + " " + filter);
            const feedURLLines = source => source.split(/\r?\n/)
                .filter(line => /^\s*- url:/.test(line));
            assert.deepEqual(
                feedURLLines(modified),
                feedURLLines(original),
                "Protected feed URL configuration changed"
            );

            const refreshed = await selectList(level, filter);
            await expand(refreshed.list);
            const items = refreshed.list.locator(":scope > [role=group] > [role=treeitem]");
            assert.equal(await items.count(), selected.count + 1, "Added rule absent after reload");
            await choose(items.last());
            await management.getByRole("button", { name: /Remove item/ }).click();
            await review();
            assert.equal(await fs.readFile(root, "utf8"), original,
                "Adding/removing " + level + " " + filter + " did not restore original YAML");
            console.log("PASS: " + level + " " + filter + " add/reload/remove/restoration");
        }
    } finally {
        await context.close();
    }
}

module.exports = { run };
