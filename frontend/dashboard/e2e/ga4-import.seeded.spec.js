const { createHash, randomUUID } = require("node:crypto");
const { test: base, expect } = require("playwright/test");
const { DASHBOARD_LANG_LOCALES } = require("../src/app/core/i18n/supported-locales");
const { login } = require("./support/auth");
const example = require("../../../tests/fixtures/imports/ga4/ga4-views-v1.json");

const filename = "ga4-views-v1.json";
const manager = "/import-export/import";

function snapshotFor(host) {
    // Use the synthetic property and stream of the Go export fixture. The
    // exporter fingerprints the host too, and the decoder requires the final LF.
    const source = createHash("sha256").update(`ga4:web:987654:123456:${host}`).digest("hex");
    return Buffer.from(JSON.stringify({ ...example, host, source_sha256: source }, null, 2) + "\n");
}

async function getJSON(page, path) {
    const response = await page.request.get(path);
    await expect(response).toBeOK();
    return response.json();
}

async function selectSite(page, domain) {
    const selector = page.locator('app-site-selector [role="combobox"]:visible').first();
    await expect(selector).toBeVisible();
    if (!(await selector.innerText()).includes(domain)) {
        await selector.click();
        await page.getByRole("option").getByText(domain, { exact: true }).click();
    }
    await expect(selector).toContainText(domain);
}

const test = base.extend({
    importSite: async ({ page }, use) => {
        await page.setViewportSize({ width: 1440, height: 1024 });
        await login(page, manager);
        const sites = await getJSON(page, "/api/sites");
        const seed = sites.find((site) => site.domain === "acme-analytics.io");
        expect(seed, "Expected the seeded dashboard").toBeTruthy();

        const domain = `ga4-${randomUUID()}.example.test`;
        const headers = { Origin: new URL(page.url()).origin };
        const created = await page.request.post("/api/sites", { headers, data: { domain } });
        await expect(created).toBeOK();
        const site = await created.json();
        expect(site.domain).toBe(domain);
        expect(site.id).toBeTruthy();
        expect(sites.some((existing) => existing.id === site.id)).toBe(false);

        try {
            await use({ id: site.id, domain, seed });
        } finally {
            // Site deletion also clears GA4 stages and jobs if the test failed mid-upload.
            const deleted = await page.request.delete(`/api/sites/${site.id}`, { headers });
            await expect(deleted).toBeOK();
        }
    }
});

for (const [lang, locale] of Object.entries(DASHBOARD_LANG_LOCALES)) {
    test(`GA4 preflight shows the 60-day cutoff and requires a keyboard host choice on mobile in ${locale}`, async ({ page }) => {
        const { imports } = require(`../public/i18n/${lang}.json`);
        const labels = imports.ga4.oauth;
        const today = Date.now();
        const daysAgo = (n) => new Date(today - n * 86400000).toISOString().slice(0, 10);
        const dates = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeZone: "UTC" });
        const sites = new Map();
        const writes = [];
        const discovery = Promise.withResolvers();
        const property = { property_id: "987654", display_name: "Fixture", time_zone: "UTC" };
        let destination;
        await page.route("**/api/user/bootstrap", async (route) => {
            const response = await route.fetch();
            const bootstrap = await response.json();
            bootstrap.preferences.default_locale = lang;
            for (const site of bootstrap.sites) {
                site.data_retention_days = 60;
                sites.set(site.id, site.domain);
            }
            await route.fulfill({ response, json: bootstrap });
        });
        // No Google connection, shared site changes or import jobs.
        await page.route("**/api/sites/*/imports/ga4/oauth/**", async (route) => {
            const request = route.request();
            const path = new URL(request.url()).pathname;
            if (request.method() !== "GET") {
                writes.push({ path, body: request.postDataJSON() });
                return route.fulfill({ status: 400, json: {} });
            }
            if (path.endsWith("/status")) return route.fulfill({ json: { configured: true, connected: true } });
            if (path.endsWith("/properties")) return route.fulfill({ json: { properties: [property] } });
            if (!path.endsWith("/properties/987654/streams")) return route.abort();
            destination = path.split("/")[3];
            await discovery.promise;
            return route.fulfill({ json: { ...property, streams: [{ stream_id: "123456", host: "other.example.test", display_name: "Store" }] } });
        });
        await page.setViewportSize({ width: 390, height: 844 });
        await login(page, manager);
        await expect(page.locator("html")).toHaveAttribute("lang", lang);
        await page.getByRole("button", { name: /Google Analytics 4/ }).press("Enter");
        await expect(page.getByTestId("import-retention")).toContainText(imports.retention.replace("{{date}}", dates.format(new Date(daysAgo(60)))));
        const review = page.getByTestId("ga4-oauth-review");
        const start = page.getByTestId("ga4-oauth-import").getByRole("button");
        try {
            const select = page.getByRole("combobox", { name: labels.property, exact: true });
            await expect(select).toBeEnabled();
            await select.press("Home");
            await expect(page.getByRole("option", { name: /Fixture/ })).toBeVisible();
            await page.keyboard.press("Enter");
            await expect(review).toContainText(labels.hostsLoading);
            await expect(start).toBeDisabled();
        } finally {
            discovery.resolve();
        }
        const domain = sites.get(destination);
        expect(domain).toBeTruthy();
        await expect(review).toContainText(labels.hostMismatch.replace("{{domain}}", domain));
        await page.locator("#ga4-oauth-from").fill(daysAgo(90));
        await page.locator("#ga4-oauth-to").fill(daysAgo(1));
        await expect(start).toBeDisabled();
        expect(writes).toEqual([]);
        await page.getByRole("combobox", { name: labels.host, exact: true }).press("End");
        await page.keyboard.press("Enter");
        await expect(review).toContainText(domain);
        await expect(review).toContainText(dates.formatRange(new Date(daysAgo(90)), new Date(daysAgo(1))));
        await expect(review).toContainText(labels.allHosts);
        await expect(page.getByText(labels.overlapNote, { exact: true })).toBeVisible();
        await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
        await start.press("Enter");
        await expect.poll(() => writes).toEqual([{ path: `/api/sites/${destination}/imports/ga4/oauth/import`, body: { property_id: "987654", from: daysAgo(90), to: daysAgo(1), host: "" } }]);
    });
}

test("rejects a renamed Google key locally, imports GA4 web views and confirms deletion of the whole range", async ({ page, request, importSite }) => {
    test.setTimeout(120_000);
    const { id, domain, seed } = importSite;
    const importsPath = `/api/sites/${id}/imports`;
    await page.setViewportSize({ width: 1480, height: 784 });
    await page.goto(manager, { waitUntil: "domcontentloaded" });
    await selectSite(page, domain);
    await page.getByRole("button", { name: /Google Analytics 4/ }).click();

    // Other seeded specs can change the demo account's locale. Use the rendered language.
    const language = new Intl.Locale(await page.locator("html").getAttribute("lang")).language;
    const { imports, common } = require(`../public/i18n/${language}.json`);
    const writes = [];
    page.on("request", (req) => {
        const path = new URL(req.url()).pathname;
        if (req.method() !== "GET" && path.includes("/imports/")) writes.push(`${req.method()} ${path}`);
    });

    const input = page.locator('p-fileupload input[type="file"]');
    const upload = page.getByRole("button", { name: imports.actions.uploadValidate, exact: true });
    const file = { name: filename, mimeType: "application/json" };
    await input.setInputFiles({ ...file, buffer: Buffer.from(JSON.stringify({ type: "service_account", private_key: "synthetic" })) });
    await upload.click();
    await expect(page.getByText(imports.ga4.invalid.replace("{{file}}", filename), { exact: true })).toBeVisible();
    expect(writes).toEqual([]);
    expect((await getJSON(page, importsPath)).imports).toEqual([]);

    await input.setInputFiles({ ...file, buffer: snapshotFor(domain) });
    await upload.click();
    const history = page.locator("app-ga4-history");
    const range = `${example.from} – ${example.to}`;
    await expect(history).toContainText(range, { timeout: 30_000 });
    await expect(history).toContainText(example.time_zone);
    await expect(page.locator("app-imports aside")).toContainText(imports.ga4.title);
    expect(writes).toContain(`POST ${importsPath}/ga4/uploads`);
    const jobs = (await getJSON(page, importsPath)).imports;
    expect(jobs).toHaveLength(1);
    expect(jobs[0]).toMatchObject({ provider: "ga4", site_id: id, status: "validated", manifest: { rows_accepted: 7, overlap: { policy: "separate_history" } } });
    const jobId = jobs[0].id;
    const jobPath = `${importsPath}/${jobId}`;
    const viewsPath = `${jobPath}/ga4-views`;

    await page.getByRole("button", { name: imports.actions.startImport, exact: true }).click();
    const days = example.days.map(({ date, views }) => ({ date, views: String(views) }));
    await expect(history.getByText("28", { exact: true })).toBeVisible({ timeout: 30_000 });
    await expect(history).toHaveCSS("display", "block");
    await expect(history.locator("li time")).toHaveText(days.map((day) => day.date));
    await expect(history.locator("li strong")).toHaveText(days.map((day) => day.views));
    expect(await getJSON(page, jobPath)).toMatchObject({ status: "completed", rows_imported: 7 });
    expect(await getJSON(page, viewsPath)).toMatchObject({ time_zone: "UTC", total_views: "28", days });
    // page.request shares the signed-in browser session. The request fixture is anonymous.
    expect((await page.request.get(`/api/sites/${seed.id}/imports/${jobId}/ga4-views`)).status()).toBe(404);
    expect((await request.get(viewsPath)).status()).toBe(401);

    await selectSite(page, seed.domain);
    await expect(history).toHaveCount(0);
    await selectSite(page, domain);
    await page.locator('app-imports a[href*="/import-export/activity"]').click();
    const open = page.getByTestId("ga4-open");
    await expect(open).toContainText(imports.ga4.originalRange.replace("{{range}}", range));
    // At desktop width the pinned actions must fit beside every data column.
    const row = page.getByRole("row").filter({ has: open });
    const overlap = () =>
        row.evaluate(({ cells }) => {
            const [lastData, actions] = Array.from(cells).slice(-2);
            return lastData.getBoundingClientRect().right - actions.getBoundingClientRect().left;
        });
    await expect.poll(overlap).toBeLessThanOrEqual(1);
    await open.press("Enter");
    const dialog = page.getByRole("dialog", { name: imports.ga4.title });
    await expect(dialog.getByText("28", { exact: true })).toBeVisible();
    await expect(dialog.locator("button:focus")).toHaveAccessibleName(common.actions.close);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(open).toBeFocused();

    const remove = page.getByRole("button", { name: imports.ga4.deleteLabel.replace("{{id}}", jobId), exact: true });
    const confirmation = page.getByRole("alertdialog", { name: imports.ga4.deleteTitle });
    await remove.press("Enter");
    await expect(confirmation).toContainText(domain);
    await expect(confirmation).toContainText(jobId);
    await expect(confirmation).toContainText(range);
    await expect(confirmation).toContainText(example.time_zone);
    await expect(confirmation).toContainText(imports.ga4.deleteWarning);
    await confirmation.getByRole("button", { name: common.actions.cancel, exact: true }).click();
    await expect(confirmation).toBeHidden();
    await expect(remove).toBeFocused();
    expect(writes.filter((write) => write.startsWith("DELETE "))).toEqual([]);
    expect((await getJSON(page, viewsPath)).total_views).toBe("28");

    await remove.click();
    await confirmation.getByRole("button", { name: imports.actions.delete, exact: true }).click();
    await expect(page.getByText(imports.history.empty, { exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: imports.history.title })).toBeFocused();
    await expect(history).toHaveCount(0);
    expect(writes.filter((write) => write.startsWith("DELETE "))).toEqual([`DELETE ${jobPath}`]);
    expect((await page.request.get(viewsPath)).status()).toBe(404);
});
