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
    await login(page, "/search-console?tab=performance");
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
    await login(page, "/search-console");
    await expect(page.getByRole("tab", { name: "Performance" })).toHaveAttribute("aria-selected", "true");
    await page.getByRole("tab", { name: "Explore", exact: true }).click();
    const report = page.locator("app-search-console-explore");
    const button = (name) => report.getByRole("button", { name, exact: true });
    const group = report.getByRole("group", { name: "Group by" });
    await expect(button("privacy friendly analytics")).toBeVisible();
    const chart = report.locator("app-search-context-chart");
    await expect(chart.locator(".kpi")).toHaveCount(4);
    const sessions = chart.getByRole("button", { name: /Observed sessions/ });
    const referrals = chart.getByRole("button", { name: /AI referral sessions/ });
    await expect(sessions).toHaveAttribute("aria-pressed", "true");
    await referrals.press("Enter");
    await expect(referrals).toHaveAttribute("aria-pressed", "true");
    await expect(sessions).toHaveAttribute("aria-pressed", "true");
    await referrals.press("Space");
    await expect(referrals).toHaveAttribute("aria-pressed", "false");
    await expect(report.locator(".sync-controls")).toBeHidden();
    const selectedStyle = (button) =>
        button.evaluate((element) => {
            const { backgroundColor, borderColor, fontWeight } = getComputedStyle(element);
            return [backgroundColor, borderColor, fontWeight];
        });
    const activeStyle = await selectedStyle(button("Overall Web"));
    await button("Google AI").click();
    await expect(report.locator("app-search-context-chart .kpi")).toHaveCount(3);
    await expect(button("Google AI")).toHaveAttribute("aria-pressed", "true");
    await expect.poll(() => selectedStyle(button("Google AI"))).toEqual(activeStyle);
    await expect.poll(() => selectedStyle(button("Overall Web"))).not.toEqual(activeStyle);
    await expect(group.getByRole("button", { name: "Queries" })).toHaveCount(0);
    await expect(group.getByRole("button", { name: "Search appearance" })).toHaveCount(0);
    await expect(report.locator("#explore-ai-filters")).toHaveCount(0);
    const pageLink = button("https://acme-analytics.io/docs");
    await expect(pageLink).toBeVisible();
    await expect(pageLink.getByText("/docs", { exact: true })).toBeVisible();
    await expect(pageLink.getByText("acme-analytics.io", { exact: true })).toBeVisible();
    const pages = report.getByRole("region", { name: "Pages", exact: true });
    await expect(pages.getByRole("columnheader")).toHaveCount(4);
    expect(await pages.evaluate((region) => region.scrollWidth <= region.clientWidth)).toBe(true);
    const previous = await button("Previous").boundingBox();
    const next = await button("Next").boundingBox();
    expect(previous.y).toBe(next.y);
    await pageLink.press("Tab");
    await page.keyboard.press("Shift+Tab");
    await expect(pageLink).toBeFocused();
    await expect(pageLink.getByText("https://acme-analytics.io/docs", { exact: true })).toBeVisible();
    const pageRequest = page.waitForRequest((req) => req.url().includes("/search-console/performance") && !!req.headers()["x-hitkeep-search-page"]);
    await pageLink.click();
    const req = await pageRequest;
    expect(new URL(req.url()).searchParams.has("page")).toBe(false);
    expect(Buffer.from(req.headers()["x-hitkeep-search-page"], "base64url").toString()).toBe("https://acme-analytics.io/docs");
    await expect(group.getByRole("button", { name: "Countries" })).toBeDisabled();
    await expect(report.locator("#explore-ai-filters")).toBeVisible();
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

test("opens all-source landing sessions only on request and keeps the selected page", async ({ page }) => {
    await useSeededSearchSite(page, "en");
    await page.setViewportSize({ width: 375, height: 812 });
    const reads = [];
    const isLanding = (response) => new URL(response.url()).pathname.endsWith("/search-console/landings");
    page.on("request", (request) => {
        if (isLanding(request)) reads.push(request);
    });
    await login(page, "/search-console?tab=explore");
    const report = page.locator("app-search-console-explore");
    const group = report.getByRole("group", { name: "Group by" });
    // Seeding and this read can straddle Pacific midnight. Both six-day
    // periods below are entirely inside either fourteen-day publication.
    const end = report.locator("#explore-to");
    const lastDay = new Date(await end.inputValue());
    lastDay.setUTCDate(lastDay.getUTCDate() - 1);
    const through = lastDay.toISOString().slice(0, 10);
    const selectedRange = page.waitForResponse((res) => {
        const url = new URL(res.url());
        return url.pathname.endsWith("/search-console/performance") && url.searchParams.get("to") === through;
    });
    await end.fill(through);
    await end.blur();
    expect((await selectedRange).status()).toBe(200);
    await group.getByRole("button", { name: "Pages", exact: true }).click();
    const target = "https://acme-analytics.io/pricing";
    await report.getByRole("button", { name: target, exact: true }).click();
    const trigger = report.getByRole("button", { name: "View tracked entries from all sources" });
    await expect(trigger).toBeVisible();
    expect(reads).toHaveLength(0);
    const result = page.waitForResponse(isLanding);
    await trigger.press("Enter");
    const response = await result;
    expect(response.status()).toBe(200);
    expect(reads).toHaveLength(1);
    expect([...new URL(response.url()).searchParams.keys()].sort()).toEqual(["from", "mapping_revision", "to"]);
    expect(Buffer.from(reads[0].headers()["x-hitkeep-search-page"], "base64url").toString()).toBe(target);
    expect(reads[0].headers()["x-hitkeep-search-query"]).toBeUndefined();
    const { current, previous, goal_id, data_source } = await response.json();
    expect(data_source).toBe("hitkeep");
    expect(goal_id).toBeNull();
    expect(current.sessions).toBeGreaterThan(0);
    expect(current.one_page_sessions).toBeLessThanOrEqual(current.sessions);
    expect(previous.sessions).toBeGreaterThan(0);
    const panel = page.locator("app-explore-landings");
    await expect(panel).toContainText("all traffic sources");
    await expect(panel.locator("section")).toHaveCount(2);
    const selected = page.waitForResponse(isLanding);
    await panel.getByRole("combobox").click();
    await page.getByRole("option", { name: "Newsletter Signup", exact: true }).click();
    const goal = await selected;
    expect(goal.status()).toBe(200);
    const withGoal = await goal.json();
    expect(withGoal.goal_id).toBe(new URL(goal.url()).searchParams.get("goal_id"));
    expect(withGoal.current.sessions).toBe(current.sessions);
    expect(withGoal.current.goal_sessions).toBeLessThanOrEqual(current.sessions);
    await expect(panel.locator("section").first().locator("dd")).toHaveCount(4);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await page.getByRole("button", { name: "Back to Explore" }).click();
    await expect(panel).toHaveCount(0);
    await expect(trigger).toBeFocused();
    expect(reads).toHaveLength(2);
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
    const explore = page.getByRole("tab", { name: "Erkunden", exact: true });
    const performance = page.getByRole("tab", { name: "Leistung", exact: true });
    await connection.focus();
    await page.keyboard.press("ArrowLeft");
    await expect(explore).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await expect(connection).toBeFocused();
    await page.keyboard.press("ArrowLeft");
    await expect(explore).toBeFocused();
    await page.keyboard.press("ArrowLeft");
    await expect(performance).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(performance).toHaveAttribute("aria-selected", "true");
    const report = page.getByTestId("search-console-drilldown");
    await expect(report).toHaveAttribute("aria-busy", "false");
    await expect(report.locator("app-kpi-card")).toHaveCount(4);
    await expect(report).toContainText("Durchschn. Position");
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});
