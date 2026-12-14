const { test, expect } = require("playwright/test");
const { login } = require("./support/auth");

test("export previews and confirms account scope, then downloads a compressed site takeout", async ({ page }) => {
    await page.setViewportSize({ width: 1110, height: 866 });
    await login(page, "/import-export/export");
    const originalLocale = await currentLocale(page);
    await setLocale(page, "de");
    const extraSite = await createSite(page);

    try {
        await page.goto("/import-export/export", { waitUntil: "domcontentloaded" });

        const { importExport } = require("../public/i18n/de.json");
        const copy = importExport.export;
        await expect(page.getByRole("heading", { name: importExport.title, level: 1, exact: true }).first()).toBeVisible();
        await expect(page.locator("html")).toHaveAttribute("lang", /de/i);
        await page.getByRole("button", { name: copy.account, exact: true }).click();
        await page.locator('label[for="format-json"]').click();
        await page.getByRole("button", { name: copy.prepare.replace("{{format}}", "JSON") }).click();
        const confirmation = page.getByRole("dialog", { name: copy.confirm });
        await expect(confirmation).toBeVisible();
        const allSitesDownload = page.waitForEvent("download");
        const allSitesResponse = page.waitForResponse((response) => response.url().includes("/api/user/takeout?format=json") && response.ok());
        await confirmation.getByRole("button", { name: copy.allSites.primaryAction }).click();
        const [allSitesDownloadEvent] = await Promise.all([allSitesDownload, allSitesResponse]);
        expect(allSitesDownloadEvent.suggestedFilename().toLowerCase()).toContain(".json");

        await page.getByRole("button", { name: copy.oneSite, exact: true }).click();
        await page.locator("#export-site").click();
        await page.getByRole("option", { name: extraSite.domain }).click();
        await page.locator('label[for="format-csv"]').click();
        await page.locator('label[for="export-compress"]').click();
        await expect(page.locator("app-import-export-export-page aside")).toContainText(".csv.gz");
        const siteDownload = page.waitForEvent("download");
        const siteResponse = page.waitForResponse((response) => response.url().includes(`/api/sites/${extraSite.id}/takeout?format=csv.gz`) && response.ok());
        await page.getByRole("button", { name: copy.prepare.replace("{{format}}", "CSV") }).click();
        const [siteDownloadEvent] = await Promise.all([siteDownload, siteResponse]);
        expect(siteDownloadEvent.suggestedFilename().toLowerCase()).toContain(".csv.gz");
    } finally {
        await deleteSite(page, extraSite.id);
        await setLocale(page, originalLocale);
    }
});

async function setLocale(page, locale) {
    const response = await page.request.put("/api/user/preferences", {
        headers: originHeaders(page),
        data: { default_locale: locale }
    });
    const body = await response.text();
    expect(response.ok(), `set locale returned ${response.status()}: ${body}`).toBeTruthy();
}

async function currentLocale(page) {
    const response = await page.request.get("/api/user/preferences");
    const body = await response.text();
    expect(response.ok(), `get locale returned ${response.status()}: ${body}`).toBeTruthy();
    return JSON.parse(body).default_locale || "en";
}

async function createSite(page) {
    const domain = `site-export-e2e-${Date.now()}.example.test`;
    const response = await page.request.post("/api/sites", {
        headers: originHeaders(page),
        data: { domain }
    });
    const body = await response.text();
    expect(response.ok(), `create site returned ${response.status()}: ${body}`).toBeTruthy();
    return JSON.parse(body);
}

async function deleteSite(page, siteId) {
    const response = await page.request.delete(`/api/sites/${siteId}`, {
        headers: originHeaders(page)
    });
    expect([200, 404]).toContain(response.status());
}

function originHeaders(page) {
    return { Origin: new URL(page.url()).origin };
}
