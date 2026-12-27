const { test, expect } = require("playwright/test");
const { login, E2E_SHARE_TOKEN } = require("./support/auth");
const { enableAskAIForBootstrap } = require("./support/ask-ai");

test("system status keeps the refresh controls in view on a narrow phone", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 840 });
    await login(page, "/admin/status");
    const actions = page.locator("app-system-status-card").getByRole("button", { name: "Refresh status" });
    await expect(actions.first()).toBeVisible();
    const bounds = await actions.evaluateAll((buttons) => buttons.map((button) => button.getBoundingClientRect().right));
    expect(Math.max(...bounds)).toBeLessThanOrEqual(320);
});

async function screenshot(page, info, name) {
    const path = info.outputPath(`${name}.png`);
    await expect(page.locator("main p-skeleton")).toHaveCount(0);
    await page.screenshot({ path, animations: "disabled" });
    await info.attach(name, { path, contentType: "image/png" });
}

async function overrideBootstrap(page, update) {
    await page.route("**/api/user/bootstrap", async (route) => {
        const response = await route.fetch();
        const data = await response.json();
        update(data);
        const headers = response.headers();
        delete headers["content-length"];
        await route.fulfill({ status: response.status(), headers, body: JSON.stringify(data) });
    });
}

const siteControl = (page) => page.locator('app-site-selector [role="combobox"]');
const sidebar = (page) => page.locator("app-layout-sidebar > aside");
const sidebarWidth = async (page) => (await sidebar(page).boundingBox())?.width ?? 0;

async function selectSeededSite(page) {
    await siteControl(page).click();
    await page.getByRole("option", { name: /acme-analytics\.io/ }).click();
    await expect(siteControl(page)).toContainText("acme-analytics.io");
}

async function expectNoHorizontalOverflow(page) {
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
}

test("Assistants uses the shared route heading and keeps connection controls reachable", async ({ page }) => {
    await overrideBootstrap(page, (data) => {
        data.assistants = { enabled: true, endpoint: "https://analytics.example.com/mcp" };
    });
    await login(page, "/integration/assistants");
    await expect(page.locator("main h1")).toHaveText("Assistants");
    await expect(page.locator("main input[readonly]")).toHaveValue("https://analytics.example.com/mcp");
    await expect(page.locator('main a[href="/settings/connected-applications"]')).toBeVisible();
    await expect(page.locator('main a[href="/integration/oauth-clients"]')).toBeVisible();
});

test("Focus preserves the active page while resizing, collapsing and restoring navigation", async ({ page }, info) => {
    await page.setViewportSize({ width: 1440, height: 960 });
    await page.addInitScript(() => localStorage.setItem("hk_theme", "light"));
    await enableAskAIForBootstrap(page);
    await login(page, "/dashboard");
    await selectSeededSite(page);
    await expect(siteControl(page)).toBeVisible();
    await expect(page.getByRole("button", { name: "Ask AI about this site" })).toBeEnabled();
    await expect(sidebar(page).getByRole("button", { name: "Ask AI about this site" })).toBeVisible();
    await expect(page.locator("app-layout-page-bar .ask-ai-trigger")).toHaveCount(0);
    await expect(page.locator("main h1")).toHaveText("Dashboard");
    await expect(page.locator("main canvas").first()).toBeVisible();
    await page.getByRole("button", { name: "7d", exact: true }).first().click();
    await expect(page.getByRole("button", { name: "7d", exact: true }).first()).toHaveAttribute("aria-pressed", "true");
    const route = page.url();
    await page.locator("main router-outlet").evaluate((el) => el.setAttribute("data-focus-proof", "mounted"));
    const initial = await sidebarWidth(page);
    expect(initial).toBeGreaterThanOrEqual(220);
    expect(initial).toBeLessThanOrEqual(320);
    const handle = page.getByRole("separator", { name: "Resize sidebar" });
    const box = await handle.boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + 50, box.y + box.height / 2, { steps: 8 });
    await page.mouse.up();
    await expect.poll(() => sidebarWidth(page)).toBeGreaterThan(initial + 35);
    const pointerWidth = await sidebarWidth(page);
    await handle.press("ArrowRight");
    await expect.poll(() => sidebarWidth(page)).toBeGreaterThan(pointerWidth + 1);
    const width = await sidebarWidth(page);
    expect(width).toBeLessThanOrEqual(320);
    await page.getByRole("button", { name: "Collapse sidebar", exact: true }).click();
    await expect(sidebar(page)).not.toBeVisible();
    await expect(siteControl(page)).toBeVisible();
    await expect(page.locator("app-team-switcher")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Ask AI about this site" })).not.toBeVisible();
    await expect(page.locator("main router-outlet")).toHaveAttribute("data-focus-proof", "mounted");
    expect(page.url()).toBe(route);
    await expect(page.getByRole("button", { name: "7d", exact: true }).first()).toHaveAttribute("aria-pressed", "true");
    await screenshot(page, info, "focus-desktop-collapsed");
    await page.getByRole("button", { name: "Expand sidebar", exact: true }).click();
    await expect.poll(() => sidebarWidth(page)).toBeCloseTo(width, 0);
    await expect(sidebar(page).getByRole("button", { name: "Ask AI about this site" })).toBeVisible();
    await sidebar(page).getByRole("button", { name: "Integration", exact: true }).click();
    await sidebar(page).getByRole("button", { name: "Account", exact: true }).click();
    await expect(sidebar(page).getByRole("button", { name: "Integration", exact: true })).toHaveAttribute("aria-expanded", "true");
    await expect(sidebar(page).getByRole("button", { name: "Account", exact: true })).toHaveAttribute("aria-expanded", "true");
    await sidebar(page).getByRole("button", { name: "Ask AI about this site" }).scrollIntoViewIfNeeded();
    await screenshot(page, info, "focus-desktop-light");
    await page.getByRole("button", { name: "Open user menu" }).click();
    await page.getByRole("menuitem", { name: "Switch to dark mode" }).click();
    await expect(page.locator("html")).toHaveClass(/p-dark/);
    await screenshot(page, info, "focus-desktop-dark");
    await page.getByRole("button", { name: "Ask AI about this site" }).click();
    await expect(page.getByRole("heading", { name: "Ask AI", exact: true })).toBeVisible();
    await screenshot(page, info, "focus-ask-ai");
    await page.keyboard.press("Escape");
    await expect(page.locator(".ask-ai-drawer")).not.toBeVisible();
    await expect(page.locator(".p-drawer-mask")).toHaveCount(0);
    await page.reload();
    await expect.poll(() => sidebarWidth(page)).toBeCloseTo(width, 0);
    await expect(page.locator("app-team-switcher")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Search navigation", exact: true }).locator("kbd").last()).toBeVisible();
    await page.keyboard.press("ControlOrMeta+k");
    const search = page.getByRole("combobox", { name: "Search navigation", exact: true });
    await search.fill("UTM");
    await expect(page.getByRole("option", { name: "UTM", exact: true })).toBeVisible();
    await screenshot(page, info, "focus-navigation-search");
    await search.press("Enter");
    await expect(page).toHaveURL(/\/utm$/);
    await expect(page.getByRole("tab", { name: "Analytics", exact: true })).toHaveAttribute("aria-selected", "true");
});

test("command palette opens a site across teams, changes the report window and hands off to Ask AI", async ({ page }) => {
    await enableAskAIForBootstrap(page);
    await login(page, "/overview");
    const { teams, active_team_id } = await (await page.request.get("/api/user/teams")).json();
    const other = teams.find((team) => team.name === "Northwind Studio");
    expect(other).toBeTruthy();
    const switchTeam = async (id) => expect((await page.request.put("/api/user/teams/active", { data: { team_id: id } })).ok()).toBe(true);
    try {
        await switchTeam(other.id);
        await page.reload();
        const choose = async (query, label) => {
            await page.getByRole("button", { name: "Search navigation", exact: true }).click();
            const input = page.getByRole("combobox", { name: "Search navigation", exact: true });
            await input.fill(query);
            await expect(page.getByRole("option", { name: label, exact: true })).toBeVisible();
            await input.press("Enter");
        };
        await choose("acme-analytics.io", "acme-analytics.io");
        await expect(siteControl(page)).toContainText("acme-analytics.io");
        await choose("Events", "Events");
        await expect(page).toHaveURL(/\/events$/);
        await choose("7d", /7 days/i);
        await expect(page).toHaveURL(/range=7d/);
        await choose("Ask AI", "Ask AI");
        await expect(page.getByRole("heading", { name: "Ask AI", exact: true })).toBeVisible();
        await expect(page.locator("#navigation-search-input")).toHaveCount(0);
    } finally {
        await switchTeam(active_team_id);
    }
});

test.describe("Mobile site selection", () => {
    test.use({ isMobile: true, hasTouch: true });

    test("tablet hides the shortcut and leaves the chart available for touch scrolling", async ({ page }) => {
        await page.setViewportSize({ width: 1024, height: 768 });
        await login(page, "/dashboard");
        const trigger = page.getByRole("button", { name: "Search navigation", exact: true });
        await expect(trigger).toBeVisible();
        await expect(trigger.locator("kbd").first()).toBeHidden();
        const chart = page.locator("app-traffic-chart canvas").first();
        await chart.scrollIntoViewIfNeeded();
        const box = await chart.boundingBox();
        const x = box.x + box.width / 2;
        const y = box.y + box.height * 0.75;
        const cdp = await page.context().newCDPSession(page);
        await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] });
        for (let step = 1; step <= 8; step++) {
            await cdp.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x, y: y - step * 12 }] });
        }
        await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
        await cdp.detach();
        await expect.poll(() => chart.evaluate((canvas) => canvas.getBoundingClientRect().top)).toBeLessThan(box.y - 10);
        await expect(page.getByRole("button", { name: "Reset zoom" })).toHaveCount(0);
    });

    for (const viewport of [
        { width: 390, height: 844 },
        { width: 568, height: 240 }
    ]) {
        test(`scrolls to and selects the last site at ${viewport.width}x${viewport.height}`, async ({ page }) => {
            await page.setViewportSize(viewport);
            await login(page, "/dashboard");
            await selectSeededSite(page);
            await siteControl(page).tap();

            const options = page.getByRole("listbox").getByRole("option");
            const last = options.last();
            const domain = (await last.innerText()).trim();
            const list = page.locator(".p-select-list-container:visible");
            const box = await list.boundingBox();
            expect(box).not.toBeNull();
            // Opening the list to browse should leave the soft keyboard closed.
            const popup = page.locator(".p-select-overlay:visible");
            await expect(popup).toBeInViewport({ ratio: 0.99 });
            await expect(popup.getByRole("searchbox")).not.toBeFocused();
            const x = box.x + box.width / 2;
            const bottom = Math.min(box.y + box.height, viewport.height) - 12;
            const top = Math.max(box.y, 0) + 12;
            expect(bottom - top).toBeGreaterThan(24);
            const cdp = await page.context().newCDPSession(page);
            await expect(async () => {
                await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y: bottom }] });
                for (let step = 1; step <= 8; step++) {
                    await cdp.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x, y: bottom - ((bottom - top) * step) / 8 }] });
                }
                await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
                await expect(last).toBeInViewport({ ratio: 0.99, timeout: 500 });
            }).toPass({ timeout: 10000 });
            await cdp.detach();
            expect(await list.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);

            // A locator tap would scroll the option into view and mask a clipped popup.
            const target = await last.boundingBox();
            await page.touchscreen.tap(target.x + target.width / 2, target.y + target.height / 2);
            await expect(siteControl(page)).toContainText(domain);
            await expect(page.getByRole("listbox")).toHaveCount(0);

            await siteControl(page).tap();
            const search = popup.getByRole("searchbox");
            await search.tap();
            await search.fill(domain);
            await expect(options).toHaveCount(1);
            await expect(options.first()).toContainText(domain);
        });
    }
});

test("Focus keeps context and Ask AI usable at mobile widths, breakpoints and 200% zoom", async ({ page }, info) => {
    await enableAskAIForBootstrap(page);
    await page.setViewportSize({ width: 360, height: 800 });
    await login(page, "/dashboard");
    await selectSeededSite(page);
    for (const width of [320, 360, 768, 769]) {
        await page.setViewportSize({ width, height: 800 });
        await expect(siteControl(page)).toBeVisible();
        await expect(page.locator("app-team-switcher")).toHaveCount(1);
        await expectNoHorizontalOverflow(page);
        if (width <= 768) {
            await expect(sidebar(page)).not.toBeVisible();
            await page.getByRole("button", { name: "Open navigation", exact: true }).click();
            const askAI = page.locator(".focus-navigation-drawer").getByRole("button", { name: "Ask AI about this site" });
            await expect(askAI).toBeInViewport({ ratio: 1 });
            await expect(askAI).toBeFocused();
            await page.keyboard.press("Escape");
            await expect(page.locator(".focus-navigation-drawer")).not.toBeVisible();
        } else {
            await expect(sidebar(page)).toBeVisible();
            await expect(sidebar(page).getByRole("button", { name: "Ask AI about this site" })).toBeVisible();
        }
    }
    await page.setViewportSize({ width: 360, height: 800 });
    const trigger = page.getByRole("button", { name: "Open navigation", exact: true });
    await trigger.click();
    const drawer = page.locator(".focus-navigation-drawer");
    await expect(drawer).toBeVisible();
    await expect(drawer).toHaveAttribute("role", "dialog");
    await expect.poll(() => drawer.evaluate((el) => el.contains(document.activeElement))).toBe(true);
    for (let i = 0; i < 18; i++) {
        await page.keyboard.press("Tab");
        await expect.poll(() => drawer.evaluate((el) => el.contains(document.activeElement))).toBe(true);
    }
    await page.keyboard.press("Escape");
    await expect(drawer).not.toBeVisible();
    await expect(page.locator(".p-drawer-mask")).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await trigger.click();
    await page.setViewportSize({ width: 769, height: 800 });
    await expect(drawer).not.toBeVisible();
    await expect(page.locator(".p-drawer-mask")).toHaveCount(0);
    await page.setViewportSize({ width: 360, height: 800 });
    await trigger.click();
    await drawer.getByRole("link", { name: "Events", exact: true }).click();
    await expect(page).toHaveURL(/\/events(?:\?.*)?$/);
    await expect(drawer).not.toBeVisible();
    await expect(page.locator("main h1")).toHaveText("Events");
    await screenshot(page, info, "focus-mobile");
    await page.setViewportSize({ width: 1280, height: 960 });
    await page.evaluate(() => (document.documentElement.style.zoom = "2"));
    await expectNoHorizontalOverflow(page);
    await expect(siteControl(page)).toBeVisible();
    const zoomNavigation = page.getByRole("button", { name: "Open navigation", exact: true });
    await expect(zoomNavigation).toBeVisible();
    await zoomNavigation.click();
    await expect(page.getByRole("button", { name: "Ask AI about this site" })).toBeVisible();
    await screenshot(page, info, "focus-zoom-200");
});

test("Focus preserves read-only shared navigation and hides privileged context actions", async ({ page }) => {
    const directoryRequests = [];
    page.on("request", (request) => {
        if (new URL(request.url()).pathname === "/api/sites/by-team") directoryRequests.push(request.url());
    });
    await page.goto(`/share/${E2E_SHARE_TOKEN}/dashboard`);
    await expect(page.locator("main h1")).toHaveText("Dashboard");
    await expect(page.locator("app-team-switcher")).toHaveCount(0);
    await expect(page.locator("app-site-selector")).toHaveCount(0);
    await expect(page.locator(".ask-ai-trigger")).toHaveCount(0);
    await page.getByRole("button", { name: "Search navigation", exact: true }).click();
    const search = page.getByRole("combobox", { name: "Search navigation", exact: true });
    await search.fill("System settings");
    await expect(page.getByText("No results found", { exact: true })).toBeVisible();
    await search.fill("UTM");
    await search.press("Enter");
    await expect(page).toHaveURL(new RegExp(`/share/${E2E_SHARE_TOKEN}/utm$`));
    await expect(page.getByRole("tab", { name: /Generator|Builder/ })).toHaveCount(0);
    expect(directoryRequests).toEqual([]);
});

test("Focus keeps long German team and site names beside a visible Ask AI action", async ({ page }, info) => {
    const de = require("../public/i18n/de.json");
    const teamName = "Internationale Unternehmensanalysen und Produktentwicklung";
    const domain = "produktentwicklung.internationale-unternehmensanalysen.example.test";
    await overrideBootstrap(page, (data) => {
        data.preferences.default_locale = "de";
        data.teams.teams.forEach((team) => (team.name = teamName));
        data.sites.forEach((site) => (site.domain = domain));
        data.status.ask_ai = { enabled: true, available: false, status: "not_configured", budget_exhausted: false };
    });
    await page.setViewportSize({ width: 320, height: 800 });
    await login(page, "/overview");
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.locator('app-team-switcher [role="combobox"]')).toContainText(teamName);
    await expect(siteControl(page)).toContainText(domain);
    for (const selector of ["app-team-switcher .p-select-label .truncate", "app-site-selector .site-select-option__domain"]) {
        await expect.poll(() => page.locator(selector).evaluate((el) => el.getBoundingClientRect().width)).toBeGreaterThan(64);
    }
    await page.getByRole("button", { name: de.nav.openNavigation, exact: true }).click();
    const askAI = page.locator(".focus-navigation-drawer .ask-ai-trigger");
    await expect(askAI).toHaveText(de.askAi.title);
    await expect(askAI).toBeEnabled();
    await expect(askAI).toBeInViewport({ ratio: 1 });
    await expectNoHorizontalOverflow(page);
    await screenshot(page, info, "focus-mobile-german-long-context");
});

test("German onboarding preserves keyboard focus through a failed preference save and retry", async ({ page }) => {
    const de = require("../public/i18n/de.json");
    const labels = de.dashboard.onboarding.intents;
    await overrideBootstrap(page, (data) => (data.preferences.default_locale = "de"));
    const release = Promise.withResolvers();
    const writes = [];
    let intent = "referrals";
    await page.route("**/api/user/onboarding", (route) =>
        route.fulfill({
            json: {
                intent,
                dismissed: false,
                complete: false,
                steps: [
                    { key: "create_site", complete: true },
                    { key: "verify_tracking", complete: false }
                ]
            }
        })
    );
    await page.route("**/api/user/preferences", async (route) => {
        const request = route.request();
        if (request.method() === "GET") return route.continue();
        if (request.method() !== "PUT" || !request.postDataJSON()?.onboarding_intent) return route.abort();
        writes.push(request.postDataJSON());
        if (writes.length === 1) {
            await release.promise;
            return route.fulfill({ status: 400, json: {} });
        }
        intent = writes.at(-1).onboarding_intent;
        return route.fulfill({ json: {} });
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await login(page, "/dashboard");
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    const checklist = page.locator('section[aria-labelledby="dashboard-onboarding-title"]');
    await checklist.locator("button[aria-controls=dashboard-onboarding-checklist]").press("Enter");
    const choice = checklist.getByRole("button", { name: labels.portfolio, exact: true });
    try {
        await choice.press("Enter");
        await expect.poll(() => writes.length).toBe(1);
        await expect(choice).toBeDisabled();
        await expect(choice).toBeFocused();
        await page.keyboard.press("Enter");
    } finally {
        release.resolve();
    }
    const error = checklist.locator('p-message[role="alert"]');
    await expect(error).toContainText(labels.failed);
    await expect(choice).toBeFocused();
    await expect(choice).toHaveAttribute("aria-pressed", "false");
    await error.getByRole("button", { name: de.common.actions.retry, exact: true }).press("Enter");
    await expect(error).toHaveCount(0);
    await expect(choice).toHaveAttribute("aria-pressed", "true");
    await expect(choice).toBeFocused();
    expect(writes).toEqual([{ onboarding_intent: "portfolio" }, { onboarding_intent: "portfolio" }]);
});

test("Focus offers contextual Add site when the team has no sites", async ({ page }) => {
    await overrideBootstrap(page, (data) => {
        data.sites = [];
    });
    await login(page, "/overview");
    await siteControl(page).click();
    await page.getByRole("button", { name: "Add site", exact: true }).last().click();
    const dialog = page.getByRole("dialog", { name: "Add site", exact: true });
    await expect(dialog).toBeVisible();
    await dialog.locator("#domain").fill("example.test");
    const pill = dialog.getByRole("button", { name: "Onboard your agent to HitKeep" });
    await expect(pill.locator("svg")).toHaveCount(3);
    await pill.click();
    await expect(pill).toContainText("Copied");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog", { name: "Add site", exact: true })).not.toBeVisible();
});

test("Focus tolerates corrupt or unavailable navigation preferences", async ({ page }) => {
    await page.addInitScript(() => {
        localStorage.setItem("hk_sidebar_layout", "{invalid");
        localStorage.setItem("hk_sidebar_sections", "[]");
        const read = Storage.prototype.getItem;
        const write = Storage.prototype.setItem;
        Storage.prototype.getItem = function (key) {
            if (key === "hk_sidebar_layout" || key === "hk_sidebar_sections") throw new DOMException("Blocked", "SecurityError");
            return read.call(this, key);
        };
        Storage.prototype.setItem = function (key, value) {
            if (key === "hk_sidebar_layout" || key === "hk_sidebar_sections") throw new DOMException("Blocked", "SecurityError");
            return write.call(this, key, value);
        };
    });
    await login(page, "/dashboard");
    await expect(sidebar(page)).toBeVisible();
    await page.getByRole("button", { name: "Collapse sidebar", exact: true }).click();
    await page.getByRole("button", { name: "Expand sidebar", exact: true }).click();
    await expect.poll(() => sidebarWidth(page)).toBeGreaterThanOrEqual(220);
    await expect.poll(() => sidebarWidth(page)).toBeLessThanOrEqual(320);
});
