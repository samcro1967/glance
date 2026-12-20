const assert = require("node:assert/strict");
const { chromium } = require("playwright");

const base = (process.env.GLANCE_VISUAL_URL || "http://127.0.0.1:18080").replace(/\/$/, "");

async function run(browser) {
    async function scenario(requested, guest, expected, denied = false) {
        const context = await browser.newContext();
        try {
            const page = await context.newPage();
            const errors = [];
            page.on("pageerror", error => errors.push(error.message));

            await page.goto(base + requested);
            assert.equal(new URL(page.url()).pathname, "/login");

            if (guest) {
                await page.getByRole("button", { name: "CONTINUE AS GUEST" }).click();
            } else {
                await page.locator("#username").fill("visual-test");
                await page.locator("#password").fill("visual-test-password");
                await page.locator("#login-button").click();
            }

            await page.waitForURL(base + expected);
            await page.waitForLoadState("domcontentloaded");

            if (denied) {
                assert.equal(await page.getByText("This page must not be visible to guests.").count(), 0);
                const response = await page.reload();
                assert.equal(response.status(), 404);
            } else {
                const response = await page.reload();
                assert.equal(response.status(), 200);
            }

            assert.deepEqual(errors, []);
            console.log("PASS Login return:", requested, guest ? "guest" : "local", expected);
        } finally {
            await context.close();
        }
    }

    await scenario("/private", false, "/private");
    await scenario("/home", true, "/home");
    await scenario("/private", true, "/private", true);
    await scenario("/login", false, "/");
    await scenario("/login?return=%2F%2Fexternal.example", false, "/");
}

(async () => {
    const browser = await chromium.launch({
        executablePath: process.env.GLANCE_VISUAL_CHROME || "/usr/bin/google-chrome",
        args: ["--no-sandbox"],
    });
    try {
        await run(browser);
    } finally {
        await browser.close();
    }
})().catch(error => {
    console.error(error);
    process.exitCode = 1;
});
