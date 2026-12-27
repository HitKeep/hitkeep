const { test, expect } = require("playwright/test");
const { login } = require("./support/auth");
const de = require("../public/i18n/de.json");

const labels = de.integration.dataforseo;
const teamName = "InternationaleUnternehmensanalysenUndProduktentwicklung";
const connection = /\/api\/user\/teams\/[^/]+\/integrations\/dataforseo(?:[/?]|$)/;
const siteHistory = /\/api\/sites\/[^/]+\/dataforseo\/citations(?:\?|$)/;
const revision = "00000000-0000-0000-0000-000000000001";

async function mockTeam(page, site) {
    await page.route("**/api/user/bootstrap", async (route) => {
        const response = await route.fetch();
        const data = await response.json();
        data.preferences.default_locale = "de";
        data.sites = site ? [site] : [];
        if (site) data.permissions.site_capabilities = { [site.id]: ["site.view", "site.manage_team"] };
        const team = data.teams.teams.find((item) => item.id === data.teams.active_team_id);
        Object.assign(team, { name: teamName, role: "admin" });
        Object.assign(data.permissions, { active_team_id: team.id, active_team_role: team.role, active_team_capabilities: ["team.manage_integrations"] });
        await route.fulfill({ response, json: data });
    });
}

for (const width of [320, 1280]) {
    test(`DataForSEO settings fit a ${width}px viewport without a site`, async ({ page }) => {
        await mockTeam(page);
        await page.setViewportSize({ width, height: 800 });
        await page.addInitScript((mode) => localStorage.setItem("hk_theme_mode", mode), width === 320 ? "dark" : "light");

        const methods = [];
        await page.route(connection, async (route) => {
            const request = route.request();
            methods.push(request.method());
            const teamId = new URL(request.url()).pathname.split("/teams/")[1].split("/")[0];
            if (request.method() === "POST" && request.url().endsWith("/markets")) {
                expect(request.postDataJSON()).toEqual({ revision });
                const markets = [
                    { location_code: 2276, location_name: "Germany", language_code: "de", platforms: ["google", "chat_gpt"] },
                    { location_code: 2276, location_name: "Germany", language_code: "en", platforms: ["google"] }
                ];
                return route.fulfill({ json: { team_id: teamId, revision, markets } });
            }
            if (request.method() !== "GET") return route.abort();
            await route.fulfill({ json: { team_id: teamId, available: true, connected: true, revision, last_checked_at: "2026-02-01T12:00:00Z" } });
        });

        await login(page, "/integration/dataforseo");
        const settings = page.locator("app-dataforseo-page");
        const action = (name) => settings.getByRole("button", { name, exact: true });
        await expect(settings).toContainText(teamName);
        await expect(settings).toContainText(labels.verified);
        await expect(settings.getByTestId("dataforseo-market-select")).toBeVisible();
        await expectFits(settings);
        expect(methods).toEqual(["GET", "POST"]);

        await action(labels.replace).click();
        const loginField = settings.getByLabel(labels.login, { exact: true });
        const password = settings.getByLabel(labels.password, { exact: true });
        await expect(loginField).toBeFocused();
        await expect(loginField).toHaveValue("");
        await expect(password).toHaveValue("");
        await action(labels.test).click();
        await expect(settings).toContainText(labels.errors.login);
        await expect(settings).toContainText(labels.errors.password);
        await expectFits(settings);
        await action(de.common.actions.cancel).click();
        await action(labels.disconnect).click();
        await expect(settings).toContainText(labels.confirm.replace("{{team}}", teamName));
        await expectFits(settings);
        await action(de.common.actions.cancel).click();
    });
}

test("DataForSEO 3-step onboarding shows optional signup and API Access on mobile", async ({ page }) => {
    await mockTeam(page);
    await page.setViewportSize({ width: 320, height: 800 });
    const requests = [];
    await page.route(connection, async (route) => {
        const request = route.request();
        const path = new URL(request.url()).pathname;
        requests.push(request.method());
        if (request.method() !== "GET" || !path.endsWith("/status")) return route.abort();
        const team_id = path.split("/teams/")[1].split("/")[0];
        await route.fulfill({ json: { team_id, revision, available: true, connected: false, last_checked_at: null } });
    });
    await login(page, "/integration/dataforseo");
    const settings = page.locator("app-dataforseo-page");
    await expect(settings).toContainText(labels.onboarding.step1Title);
    await expect(settings).toContainText(labels.onboarding.step2Title);
    const signup = settings.getByRole("link", { name: labels.signup });
    await expect(signup).toHaveAttribute("href", "https://hitkeep.com/go/dataforseo/");
    await expect(signup).toHaveAttribute("rel", /sponsored/);
    await expect(settings).toContainText(labels.commission);
    const access = settings.getByRole("link", { name: labels.apiAccess });
    await expect(access).toHaveAttribute("href", "https://app.dataforseo.com/api-access");
    await expect(settings.getByRole("button", { name: de.common.actions.cancel, exact: true })).toHaveCount(0);
    await expectFits(settings);
    expect(requests).toEqual(["GET"]);
});

test("DataForSEO selects market, confirms one paid lookup and shows saved history on mobile", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    const site = { id: "00000000-0000-0000-0000-000000000002", domain: "example.com", user_id: "owner", created_at: "2026-02-01T12:00:00Z" };
    await mockTeam(page, site);
    const requests = [];
    let snapshots = [];
    await page.route(siteHistory, async (route) => {
        await route.fulfill({ json: { snapshots, truncated: false } });
    });
    await page.route(connection, async (route) => {
        const request = route.request();
        const path = new URL(request.url()).pathname;
        const team_id = path.split("/teams/")[1].split("/")[0];
        const market = { location_code: 2276, language_code: "de" };
        if (request.method() === "GET" && path.endsWith("/status")) return route.fulfill({ json: { team_id, revision, available: true, connected: true, last_checked_at: site.created_at } });
        if (request.method() !== "POST") return route.abort();
        if (path.endsWith("/markets")) return route.fulfill({ json: { team_id, revision, markets: [{ ...market, location_name: "Germany", platforms: ["google", "chat_gpt"] }] } });
        if (!path.endsWith("/citations")) return route.abort();
        requests.push(request.postDataJSON());
        const target = { revision, site_id: site.id, domain: site.domain, ...market, platform: "chat_gpt" };
        expect(requests[0]).toEqual({ ...target, confirm_paid: true, request_id: expect.any(String) });
        snapshots = [{ captured_at: "2026-02-01T12:00:00Z", platform: "chat_gpt", ...market, no_data: false, mentions: 1234, ai_search_volume: 5678 }];
        await route.fulfill({ json: { team_id, ...target, no_data: false, mentions: 1234, ai_search_volume: 5678, cost_usd: 0.109 } });
    });

    await login(page, "/integration/dataforseo");
    const settings = page.locator("app-dataforseo-page");
    const action = (name) => settings.getByRole("button", { name, exact: true });
    await settings.getByTestId("dataforseo-market-select").click();
    await page.getByRole("option").first().click();
    await settings.getByRole("radio", { name: /ChatGPT/ }).check();
    await expect(settings.locator("#dataforseo-selection")).toContainText("ChatGPT");
    await action(labels.citations.review).click();
    await expect(settings).toContainText("0,101");
    await expectFits(settings);
    expect(requests).toHaveLength(0);
    await action(labels.citations.confirm).click();
    await expect(settings).toContainText(labels.citations.volume);
    await expect(settings).toContainText("0,109");
    await expect(settings.getByTestId("dataforseo-history-list")).toContainText("1.234");
    await expectFits(settings);
    expect(requests).toHaveLength(1);
});

for (const connected of [false, true]) {
    test(`DataForSEO waits for status and recovers to ${connected ? "unreadable credentials" : "a missing encryption key"}`, async ({ page }) => {
        await mockTeam(page);
        await page.setViewportSize({ width: 320, height: 800 });
        const release = Promise.withResolvers();
        const methods = [];
        await page.route(connection, async (route) => {
            const request = route.request();
            methods.push(request.method());
            if (request.method() !== "GET" || !request.url().endsWith("/status")) return route.abort();
            if (methods.length === 1) {
                await release.promise;
                return route.fulfill({ status: 503, json: { code: "service_unavailable" } });
            }
            const teamId = new URL(request.url()).pathname.split("/teams/")[1].split("/")[0];
            await route.fulfill({ json: { team_id: teamId, available: false, connected, revision, last_checked_at: connected ? "2026-02-01T12:00:00Z" : null } });
        });

        const settings = page.locator("app-dataforseo-page");
        try {
            await login(page, "/integration/dataforseo");
            await expect(settings.getByRole("status")).toContainText(de.common.loading);
            await expect(settings.locator("button, input")).toHaveCount(0);
        } finally {
            release.resolve();
        }
        await expect(settings).toContainText(labels.errors.unavailable);
        await expect(settings.locator("input")).toHaveCount(0);
        const retry = settings.getByRole("button", { name: de.common.actions.retry, exact: true });
        await Promise.all([page.waitForRequest("**/api/user/bootstrap"), retry.click()]);
        await expect(settings).toContainText(connected ? labels.unreadable : labels.errors.encryption);
        await expect(settings.locator("input")).toHaveCount(0);
        await expect(settings.getByRole("button")).toHaveCount(connected ? 1 : 0);
        if (connected) await expect(settings.getByRole("button", { name: labels.disconnect, exact: true })).toBeEnabled();
        await expectFits(settings);
        expect(methods).toEqual(["GET", "GET"]);
    });
}

async function expectFits(settings) {
    const clipped = () =>
        settings.locator("article, header, h2, p, button, input, label, fieldset, a, p-message, li, p-tag").evaluateAll((nodes) =>
            nodes
                .filter((node) => {
                    const box = node.getBoundingClientRect();
                    return box.left < -1 || box.right > innerWidth + 1 || node.scrollWidth > node.clientWidth + 1 || (node.matches("button, input:not([type=radio])") && box.height < 40);
                })
                .map((node) => ({ tag: node.tagName, width: node.clientWidth, content: node.scrollWidth, height: node.getBoundingClientRect().height }))
        );
    // Wait for the closing market panel and button transitions to settle.
    await expect.poll(clipped).toEqual([]);
}
