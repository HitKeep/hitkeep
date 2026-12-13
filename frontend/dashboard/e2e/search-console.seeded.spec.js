const { test, expect } = require("playwright/test");
const { login } = require("./support/auth");

async function useSeededSearchSite(page, locale, domain = "acme-analytics.io") {
    // Keep the real session, capabilities and report responses. Select a
    // deterministic site without persisting preferences for the shared seed.
    await page.route("**/api/user/bootstrap", async (route) => {
        const response = await route.fetch();
        const bootstrap = await response.json();
        bootstrap.sites = bootstrap.sites.filter((site) => site.domain === domain);
        bootstrap.preferences.default_locale = locale;
        await route.fulfill({ response, json: bootstrap });
    });
}

test("links a stale report to the team's recovery controls after access is revoked", async ({ page }) => {
    await useSeededSearchSite(page, "en", "search-reconnect.example.com");
    await login(page, "/search-console");
    const report = page.getByTestId("search-console-drilldown");
    await expect(report).toContainText("Authorization revoked");
    await expect(report).toContainText("Data may be out of date.");
    await report.getByRole("link", { name: "Sync status" }).click();
    await expect(page.getByRole("tab", { name: "Connection", exact: true })).toHaveAttribute("aria-selected", "true");
    await expect(page.getByTestId("gsc-reconnect")).toBeVisible();
    await expect(page.getByText(/Reconnect to refresh access/)).toBeVisible();
});

test("opens the filtered report from the compact dashboard summary without team calls", async ({ page }) => {
    await useSeededSearchSite(page, "en");
    const management = [];
    page.on("request", (request) => {
        if (/\/api\/user\/teams\/[^/]+\/integrations\/google-search-console/.test(request.url())) management.push(request.method());
    });
    await login(page, "/dashboard?range=28d&filter=path:%2Fdocs");
    const summary = page.getByTestId("search-console-summary");
    await expect(summary.getByText("Clicks", { exact: true })).toBeVisible();
    await expect(summary.locator("app-series-chart, app-metric-card-group")).toHaveCount(0);
    await summary.getByRole("link", { name: "Open Search Console" }).click();
    await expect(page.getByRole("tab", { name: "Performance" })).toHaveAttribute("aria-selected", "true");
    await expect(page.getByTestId("search-console-drilldown")).toContainText("self hosted web analytics");
    expect(new URL(page.url()).searchParams.get("filter")).toBe("path:/docs");
    expect(management).toEqual([]);
});

test("explores the published AI audience separately from pages without starting a refresh", async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await useSeededSearchSite(page, "en");
    const writes = [];
    page.on("request", (request) => {
        if (request.method() === "POST" && request.url().includes("/google-search-console/sync-v2")) writes.push(request.method());
    });
    await login(page, "/search-console?tab=explore");
    const report = page.locator("app-search-console-explore");
    const button = (name) => report.getByRole("button", { name, exact: true });
    const group = report.getByRole("group", { name: "Group by" });
    await expect(button("privacy friendly analytics")).toBeVisible();
    await expect(report.locator("app-kpi-card")).toHaveCount(4);
    await button("Google AI").click();
    await expect(report.locator("app-kpi-card")).toHaveCount(3);
    await expect(group.getByRole("button", { name: "Queries" })).toBeDisabled();
    const pageLink = button("https://acme-analytics.io/docs");
    await expect(pageLink).toBeVisible();
    const pageRequest = page.waitForRequest((req) => req.url().includes("/search-console/performance") && !!req.headers()["x-hitkeep-search-page"]);
    await pageLink.click();
    const req = await pageRequest;
    expect(new URL(req.url()).searchParams.has("page")).toBe(false);
    expect(Buffer.from(req.headers()["x-hitkeep-search-page"], "base64url").toString()).toBe("https://acme-analytics.io/docs");
    await expect(group.getByRole("button", { name: "Countries" })).toBeDisabled();
    await button("Overall Web").click();
    await button("Google AI").click();
    await group.getByRole("button", { name: "Countries" }).click();
    await button("DEU").click();
    await expect(group.getByRole("button", { name: "Pages" })).toBeDisabled();
    await group.getByRole("button", { name: "Devices" }).click();
    await expect(button("MOBILE")).toBeVisible();
    await expect(button("DESKTOP")).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    expect(writes).toEqual([]);
});

test("keeps legacy Connection and Performance keyboard accessible on a narrow dark layout", async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await page.addInitScript(() => localStorage.setItem("hk_theme_mode", "dark"));
    await useSeededSearchSite(page, "de");
    await login(page, "/integration/google-search-console");
    await expect(page).toHaveURL(/\/search-console\?tab=connection$/);
    await expect(page.locator("html")).toHaveClass(/\bp-dark\b/);
    const connection = page.getByRole("tab", { name: "Verbindung", exact: true });
    await expect(connection).toHaveAttribute("aria-selected", "true");
    await expect(page.getByTestId("gsc-domain-warning")).toBeVisible();
    await expect(page.getByTestId("gsc-remove-mapping")).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await connection.focus();
    await page.keyboard.press("ArrowLeft");
    await expect(page.getByRole("tab", { name: "Erkunden", exact: true })).toBeFocused();
    await page.keyboard.press("ArrowLeft");
    const performance = page.getByRole("tab", { name: "Leistung", exact: true });
    await expect(performance).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(performance).toHaveAttribute("aria-selected", "true");
    const report = page.getByTestId("search-console-drilldown");
    await expect(report).toHaveAttribute("aria-busy", "false");
    await expect(report.locator("app-kpi-card")).toHaveCount(4);
    await expect(report).toContainText("Durchschn. Position");
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});
