const { test, expect } = require("playwright/test");
const { E2E_SHARE_TOKEN, login } = require("./support/auth");
const { enableAskAIForBootstrap } = require("./support/ask-ai");

const PRIMARY_SEEDED_SITE_DOMAIN = "acme-analytics.io";
const SEEDED_EVENT_NAME = "newsletter_signup";
const SEEDED_EVENT_RANGE = "28d";
// Any second range works; the switch itself is what the smooth-reload test checks.
const ALTERNATE_RANGE = "7d";
const SEEDED_CITY_RE = /Mountain View|New York|Seattle|Berlin|Munich|London|Paris|Amsterdam/;
const SEEDED_PROVIDER_RE = /Google LLC|Verizon Business|Comcast Cable|Deutsche Telekom AG|Vodafone GmbH|BT|Orange|KPN/;
const SEEDED_ASN_RE = /AS15169|AS701|AS7922|AS3320|AS3209|AS2856|AS3215|AS1136/;
const SEEDED_AI_SOURCE_RE = /ChatGPT|Claude|Perplexity|Gemini|DeepSeek/;
// Seeded hits carry AI crawler user agents, and GPTBot is the heaviest-weighted
// one, so it is always present in the selected four weeks.
const SEEDED_AI_AGENT_RE = /GPTBot/;
// The seeded crawler mix only covers these three categories.
const SEEDED_AI_CATEGORY_RE = /Training crawlers|AI search crawlers|AI assistants/;
// Seeded every day by `seedDefaultRangeAIFetch`, and one of the heaviest
// weighted crawl targets, so it always shows up in the merged pages breakdown.
const SEEDED_AI_PATH = "/docs/getting-started";
// `aiAgents.provenance.hint` renders `tracked {{tracked}} · logs {{fetched}}` for
// rows the merge saw on both sides.
const SEEDED_AI_PROVENANCE_RE = /tracked [\d,.]+ · logs [\d,.]+/;
const AI_AGENTS_PAGE_CHIPS = '[data-testid="ai-agents-page-chips"]';
const AI_AGENTS_TRAFFIC_KPIS = '[data-testid="ai-agent-traffic-kpis"]';
const AI_VISIBILITY_FETCH_DEPTH_STRIPS = '[data-testid="ai-visibility-fetch-depth-strips"]';
const AI_VISIBILITY_CORRELATION_STRIP = '[data-testid="ai-visibility-stat-group-correlation"]';
const AI_VISIBILITY_CORRELATION_TABLES = '[data-testid="metric-card-group-correlation"]';

async function selectComboboxOption(page, name, optionName) {
    const select = page.getByRole("combobox", { name }).first();
    await expect(select).toBeVisible();
    await expect(select).toBeEnabled();

    const currentText = ((await select.textContent()) || "").trim();
    if (currentText.includes(optionName)) {
        return optionName;
    }

    await select.click();
    const search = page.getByRole("searchbox", { name, exact: true });
    await search.fill(optionName);
    await expect(page.getByRole("option", { name: optionName, exact: true })).toBeVisible();
    await search.press("ArrowDown");
    await search.press("Enter");
    await expect(select).toContainText(optionName);
    return optionName;
}

async function selectSeededSite(page, domain = PRIMARY_SEEDED_SITE_DOMAIN) {
    const combobox = page.locator('app-site-selector [role="combobox"]:visible').first();
    await expect(combobox).toBeVisible();

    const currentSite = ((await combobox.textContent()) || "").trim();
    if (currentSite.includes(domain)) {
        return;
    }

    if (
        await page
            .getByText(domain)
            .first()
            .isVisible()
            .catch(() => false)
    ) {
        return;
    }

    await page.locator('[aria-label="Select a site to view stats"]:visible').first().click();

    const option = page.locator('[role="option"]:visible').filter({ hasText: domain }).first();
    await expect(option).toBeVisible();
    await option.click();

    await expect(combobox).toContainText(domain);
}

async function selectSeededEvent(page) {
    await selectRange(page, SEEDED_EVENT_RANGE);
    return selectComboboxOption(page, "Event", SEEDED_EVENT_NAME);
}

async function selectRange(page, label) {
    const rangeButton = page.getByRole("button", { name: label, exact: true }).first();
    await expect(rangeButton).toBeVisible();

    if ((await rangeButton.getAttribute("aria-pressed")) === "true") {
        return;
    }

    await rangeButton.click();
    await expect(rangeButton).toHaveAttribute("aria-pressed", "true");
}

async function revealMetricCard(page, title) {
    const tab = page.getByRole("tab", { name: title, exact: true }).first();
    await expect(tab).toBeVisible();
    await tab.click();

    const panel = page.getByRole("tabpanel", { name: title, exact: true }).first();
    await expect(panel).toBeVisible();
    return panel;
}

async function expectSeededMetricValue(page, title, valuePattern) {
    const panel = await revealMetricCard(page, title);
    await expect(panel.getByText(valuePattern).first()).toBeVisible();
    return panel;
}

async function expectSeededAcquisitionTabs(page) {
    const acquisition = page.getByTestId("metric-card-group-acquisition");
    await expect(acquisition.getByRole("tab", { name: "Sources", exact: true })).toHaveAttribute("aria-selected", "true");
    await acquisition.getByRole("tab", { name: "Channels", exact: true }).click();
    const panel = acquisition.getByRole("tabpanel", { name: "Channels", exact: true });
    await expect(panel.getByRole("button").first()).toBeVisible();
    await expect(panel.getByText("Tracked sessions", { exact: true })).toHaveCount(0);
    await expect(panel.getByText(/earliest tracked hit/)).toHaveCount(0);
}

async function expectSeededGeoNetworkMetrics(page) {
    const location = page.getByTestId("metric-card-group-location");
    await expect(location.getByRole("tab")).toHaveCount(4);
    await expect(location.getByRole("tab", { name: "Providers", exact: true })).toHaveCount(1);
    await expect(location.getByRole("tab", { name: "ASNs", exact: true })).toHaveCount(1);
    await expectSeededMetricValue(page, "Cities", SEEDED_CITY_RE);
    await expectSeededMetricValue(page, "Providers", SEEDED_PROVIDER_RE);
    await expectSeededMetricValue(page, "ASNs", SEEDED_ASN_RE);
}

async function clickSeededMetricRow(page, title, valuePattern) {
    const panel = await expectSeededMetricValue(page, title, valuePattern);

    const row = panel.getByRole("button").filter({ hasText: valuePattern }).first();
    await expect(row).toBeVisible();
    // Path rows carry an "open in new tab" link, so the click has to land on the
    // label rather than anywhere inside the row.
    const label = row.locator(".metric-list__label").first();
    const target = (await label.count()) > 0 ? label : row;
    await target.click();
}

/**
 * Numeric value of one stat-strip entry. KPI cards render their number through
 * ng-number-flow's custom element, which stays empty under the dashboard's CSP,
 * so scalar assertions read the plain-text strips instead.
 */
async function readStatStripValue(page, containerSelector, label) {
    const entry = page.locator(containerSelector).locator(".stat-groups__tile").filter({ hasText: label }).first();
    await expect(entry).toBeVisible();
    const text = (await entry.innerText()) || "";
    return Number(text.replace(/^[^\d]*/, "").replace(/[^\d]/g, "") || "0");
}

async function expectMetricCardGroupPolish(page, expectedCardCount = 4) {
    await expect(page.locator(".metric-card-group")).toBeVisible();

    await expect
        .poll(async () => {
            const result = await collectMetricCardGroupState(page);
            return metricCardGroupHasPolish(result, expectedCardCount);
        })
        .toBe(true);

    const result = await collectMetricCardGroupState(page);

    expect(result.overflowX).toBeLessThanOrEqual(1);
    expect(result.cardCount).toBe(expectedCardCount);
    expect(new Set(result.cards.map((card) => card.height)).size).toBe(1);
    expect(Math.min(...result.cards.map((card) => card.width))).toBeGreaterThan(280);
    expect(result.cards.some((card) => card.tabCount > 0)).toBeTruthy();
    expect(result.cards.every((card) => card.scrollFrameCount === card.chainedScrollFrameCount)).toBeTruthy();
    expect(result.cards.some((card) => card.scrollableCount > 0 && card.visibleScrollbarCount > 0 && card.visibleFadeCount > 0)).toBeTruthy();
}

async function expectMetricCardScrollChaining(page) {
    const frame = page.locator(".metric-card-group__card .metric-list__scroll-shell--scrollable .metric-list__scroll-frame").first();
    const contentFrame = page.getByRole("main").locator(":scope > .overflow-y-auto");
    await expect(frame).toBeVisible();
    await expect(contentFrame).toBeVisible();

    await frame.scrollIntoViewIfNeeded();
    const maxContentScroll = await contentFrame.evaluate((element) => Math.max(0, element.scrollHeight - element.clientHeight));
    expect(maxContentScroll).toBeGreaterThan(0);

    // The dashboard owns scrolling inside its content frame; the browser window
    // intentionally stays fixed. Establish a small outer offset explicitly so the
    // upward chaining assertion is independent of viewport and font metrics.
    await contentFrame.evaluate(
        (element, target) => {
            element.scrollTop = target;
        },
        Math.min(32, maxContentScroll)
    );
    await expect.poll(() => contentFrame.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);

    await frame.evaluate((element) => {
        element.scrollTop = 0;
    });

    const bounds = await frame.boundingBox();
    expect(bounds).not.toBeNull();
    await frame.hover();

    const innerScrollDelta = await frame.evaluate((element) => Math.max(1, Math.min(40, Math.floor((element.scrollHeight - element.clientHeight) / 2))));
    const pageBeforeInnerScroll = await contentFrame.evaluate((element) => element.scrollTop);
    await frame.evaluate((element, delta) => {
        element.scrollTop = delta;
    }, innerScrollDelta);
    await expect.poll(() => frame.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);
    expect(await contentFrame.evaluate((element) => element.scrollTop)).toBe(pageBeforeInnerScroll);

    await frame.evaluate((element) => {
        element.scrollTop = 0;
    });
    const pageBeforeChainedScroll = await contentFrame.evaluate((element) => element.scrollTop);
    await frame.hover();
    await page.mouse.wheel(0, -160);
    await expect.poll(() => contentFrame.evaluate((element) => element.scrollTop)).toBeLessThan(pageBeforeChainedScroll);
}

async function collectMetricCardGroupState(page) {
    return page.evaluate(() => {
        const cards = [...document.querySelectorAll(".metric-card-group__card")].map((card) => {
            const rect = card.getBoundingClientRect();
            const scrollShells = [...card.querySelectorAll(".metric-list__scroll-shell")];
            const scrollFrames = [...card.querySelectorAll(".metric-list__scroll-frame")];
            const scrollableShells = scrollShells.filter((shell) => shell.classList.contains("metric-list__scroll-shell--scrollable"));
            return {
                title: card.querySelector(".metric-card-group__title")?.textContent?.trim() || "",
                height: Math.round(rect.height),
                width: Math.round(rect.width),
                tabCount: card.querySelectorAll('[role="tab"]').length,
                scrollFrameCount: scrollFrames.length,
                chainedScrollFrameCount: scrollFrames.filter((frame) => getComputedStyle(frame).overscrollBehaviorY === "auto").length,
                scrollableCount: scrollableShells.length,
                visibleScrollbarCount: scrollableShells.filter((shell) => {
                    const scrollbar = shell.querySelector(".metric-list__scrollbar");
                    return scrollbar && Number(getComputedStyle(scrollbar).opacity) > 0.9;
                }).length,
                visibleFadeCount: scrollableShells.filter((shell) => {
                    const fade = shell.querySelector(".metric-list__scroll-fade");
                    return fade && Number(getComputedStyle(fade).opacity) > 0.9;
                }).length
            };
        });

        return {
            cardCount: cards.length,
            cards,
            overflowX: document.documentElement.scrollWidth - document.documentElement.clientWidth
        };
    });
}

function metricCardGroupHasPolish(result, expectedCardCount) {
    return (
        result.overflowX <= 1 &&
        result.cardCount === expectedCardCount &&
        new Set(result.cards.map((card) => card.height)).size === 1 &&
        Math.min(...result.cards.map((card) => card.width)) > 280 &&
        result.cards.some((card) => card.tabCount > 0) &&
        result.cards.every((card) => card.scrollFrameCount === card.chainedScrollFrameCount) &&
        result.cards.some((card) => card.scrollableCount > 0 && card.visibleScrollbarCount > 0 && card.visibleFadeCount > 0)
    );
}

test("German mobile range controls fit and support quick, legacy and custom selections", async ({ page }) => {
    await login(page, "/dashboard");
    await selectSeededSite(page);
    await page.setViewportSize({ width: 390, height: 844 });
    await page.route("**/api/user/bootstrap", async (route) => {
        const response = await route.fetch();
        const bootstrap = await response.json();
        bootstrap.preferences.default_locale = "de";
        await route.fulfill({ response, json: bootstrap });
    });
    await page.goto("/dashboard?range=30d");

    const dropdown = page.getByRole("combobox", { name: "Zeiträume", exact: true });
    await expect(dropdown).toHaveText("Letzte 30 Tage");
    await dropdown.click();
    await page.getByPlaceholder("Zeiträume suchen").fill("28d");
    await page.getByRole("option", { name: "Letzte 28 Tage", exact: true }).click();
    await expect(page.getByRole("button", { name: "28d", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(dropdown).toHaveText("Zeiträume");
    const custom = page.getByRole("button", { name: "Benutzerdefinierten Zeitraum öffnen" });
    await expect(custom).toHaveText("Eigener Zeitraum");
    await page.evaluate(() => document.fonts.ready);
    expect(await dropdown.evaluate((label) => label.scrollWidth <= label.clientWidth)).toBe(true);
    // The setup checklist above the toolbar can arrive during this measurement.
    const centerDistance = await custom.evaluate((button) => {
        const group = button.closest(".range-toolbar__range-group");
        const list = group.querySelector('[role="combobox"]').getBoundingClientRect();
        const custom = button.getBoundingClientRect();
        return Math.abs(list.y + list.height / 2 - (custom.y + custom.height / 2));
    });
    expect(centerDistance).toBeLessThan(4);

    await dropdown.click();
    await page.getByRole("option", { name: "Benutzerdefiniert", exact: true }).click();
    await expect(page.locator("#range-custom-start")).toBeVisible();
    await page.getByRole("button", { name: "Abbrechen", exact: true }).click();
    await expect(page.getByRole("button", { name: "28d", exact: true })).toHaveAttribute("aria-pressed", "true");
});

test("chart zoom updates the report URL, resets the preset, and replays exact bounds", async ({ page }) => {
    await page.route("**/api/sites/*/annotations?**", (route) => {
        const siteId = new URL(route.request().url()).pathname.split("/").at(-2);
        return route.fulfill({ json: [{ id: "period-note", site_id: siteId, starts_at: "2000-01-01T00:00:00Z", ends_at: "2099-01-01T00:00:00Z", body: "Period note", created_at: "2026-01-01T00:00:00Z" }] });
    });
    await login(page, "/dashboard");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);
    await expect(page.locator('app-traffic-chart [aria-description*="Drag across at least two chart intervals"]')).toBeVisible();
    await expect(page.getByRole("button", { name: "Zoom range", exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Reset zoom" })).toHaveCount(0);
    const chart = page.locator("app-traffic-chart");
    const canvas = chart.locator("canvas").first();
    await chart.getByRole("button", { name: "Add note", exact: true }).click();
    await expect(page.getByRole("dialog", { name: "Add note" })).toBeVisible();
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    // The fixture's range marker spans the plot, so an ordinary click opens the existing note.
    await expect(chart.locator("app-annotation-strip")).toContainText("Period note");
    await canvas.click({ position: { x: 120, y: 70 } });
    await expect(page.getByRole("dialog", { name: "Edit note" })).toBeVisible();
    await expect(page.locator("#annotation-body")).toHaveValue("Period note");
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    // Raw mouse events bypass actionability while the closing dialog still intercepts the pointer.
    await canvas.hover({ position: { x: 120, y: 70 } });
    const box = await canvas.boundingBox();
    const originalURL = page.url();
    const start = { x: box.x + box.width * 0.78, y: box.y + box.height * 0.45 };
    const end = { x: box.x + box.width * 0.93, y: start.y };
    await page.mouse.move(start.x, start.y);
    await page.mouse.down();
    await page.mouse.move(end.x, end.y, { steps: 12 });
    const preview = chart.getByTestId("chart-zoom-preview");
    await expect(preview).toBeVisible();
    const label = await preview.innerText();
    await page.mouse.move(end.x - box.width * 0.08, end.y, { steps: 4 });
    await expect(preview).not.toHaveText(label);
    await expect(chart.locator(".hk-echarts-tooltip:visible")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await page.mouse.up();
    await expect(preview).toHaveCount(0);
    await expect(page).toHaveURL(originalURL);
    const response = page.waitForResponse((r) => {
        const u = new URL(r.url());
        return u.pathname.endsWith("/stats") && u.searchParams.has("from") && r.ok();
    });
    await page.mouse.move(start.x, start.y);
    await page.mouse.down();
    await page.mouse.move(end.x, end.y, { steps: 12 });
    await page.mouse.up();
    await expect(page.getByRole("button", { name: "Reset zoom", exact: true })).toBeVisible();
    const exact = new URL(page.url());
    const loaded = new URL((await response).url());
    for (const bound of ["from", "to"]) {
        expect(exact.searchParams.get(bound)).toMatch(/Z$/);
        expect(loaded.searchParams.get(bound)).toBe(exact.searchParams.get(bound));
    }
    expect(exact.searchParams.has("range")).toBe(false);
    await page.getByRole("button", { name: "Reset zoom" }).click();
    await expect(page).toHaveURL(/range=28d/);
    await page.goto(exact.href);
    await expect(canvas).toBeVisible();
    await expect(page.getByRole("button", { name: "Reset zoom" })).toHaveCount(0);
});

test("a copied one-hour zoom follows Ask AI and both conversion detail links", async ({ page }) => {
    await enableAskAIForBootstrap(page);
    await page.route("**/api/sites/*/ask-ai/events", (route) =>
        route.fulfill({
            status: 200,
            contentType: "text/event-stream",
            body: 'event: final\ndata: {"type":"final","status":"success","response":{"answer_markdown":"This hour only."}}\n\n'
        })
    );
    await login(page, "/dashboard");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);
    const original = page.url();
    const end = Date.now() - 3600000;
    const bounds = { from: new Date(end - 3600000).toISOString(), to: new Date(end).toISOString() };
    await page.goto("/dashboard?" + new URLSearchParams(bounds));
    await page.getByRole("button", { name: "Ask AI about this site" }).click();
    await expect(page.getByTestId("ask-ai-period")).toContainText("GMT");
    const prompt = page.getByRole("textbox", { name: "Ask AI prompt" });
    await prompt.fill("What changed in this hour?");
    const submitted = page.waitForRequest("**/api/sites/*/ask-ai/events");
    await prompt.press("Enter");
    expect((await submitted).postDataJSON()).toMatchObject(bounds);
    await expect(page.getByText("This hour only.")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(prompt).toBeHidden();

    const conversions = page.getByTestId("metric-card-group-conversions");
    for (const [kind, tab] of [
        ["goal", "Goals"],
        ["funnel", "Funnels"]
    ]) {
        await conversions.getByRole("tab", { name: tab }).click();
        const panel = conversions.getByRole("tabpanel", { name: tab });
        const link = panel.getByRole("link", { name: /Open details for/ }).first();
        await expect(link).toHaveAttribute("href", new RegExp(`[?&]${kind}=[^&]+`));
        const filter = panel.locator("button.metric-list__filter").first();
        await filter.focus();
        await page.keyboard.press("Tab");
        await expect(link).toBeFocused();
        const detail = new URL(await link.getAttribute("href"), page.url());
        const id = detail.searchParams.get(kind);
        expect(id).toBeTruthy();
        const opened = await page.context().newPage();
        const series = opened.waitForRequest((request) => {
            const url = new URL(request.url());
            return url.pathname.endsWith("/" + kind + "s/timeseries") && url.searchParams.get("from") === bounds.from;
        });
        await opened.goto(detail.href);
        const params = new URL((await series).url()).searchParams;
        expect(params.get("to")).toBe(bounds.to);
        expect(params.get(kind + "_id")).toBe(id);
        await opened.close();
    }
    await page.goBack();
    await expect(page).toHaveURL(original);
    await page.getByRole("button", { name: "Ask AI about this site" }).click();
    await expect(page.getByTestId("ask-ai-period")).toContainText("Available site history");
});

test("dashboard switches date ranges without tearing the KPIs and chart down", async ({ page }) => {
    await login(page, "/dashboard");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    // Visible content may still belong to the previous range while its replacement loads.
    const refresh = page.getByRole("button", { name: "Refresh", exact: true }).first();
    await expect(refresh).toBeEnabled();
    const chartCanvas = page.locator("[echarts] canvas").first();
    await expect(chartCanvas).toBeVisible();
    const kpiValue = page.locator("app-kpi-card app-animated-number").first();
    await expect(kpiValue).toBeAttached();

    // Tag the live nodes, switch range, and check the same nodes are still in
    // the document: a skeleton or a chart teardown would have replaced them,
    // which is exactly what stops the numbers and the graph from animating.
    await chartCanvas.evaluate((node) => (window.__hkChartCanvas = node));
    await kpiValue.evaluate((node) => (window.__hkKpiValue = node));

    await selectRange(page, ALTERNATE_RANGE);
    await expect(refresh).toBeEnabled();
    await expect(page.locator("app-kpi-card p-skeleton")).toHaveCount(0);
    await expect(chartCanvas).toBeVisible();

    const survived = await page.evaluate(() => ({
        chart: window.__hkChartCanvas?.isConnected === true,
        kpi: window.__hkKpiValue?.isConnected === true
    }));
    expect(survived).toEqual({ chart: true, kpi: true });
});

test("dashboard renders seeded data and product controls", async ({ page }) => {
    await login(page, "/dashboard");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);
    await expect(page).toHaveURL(/\/dashboard(?:\?.*)?$/);
    await expect(page.getByText("Latest Hits")).toBeVisible();
    await expectSeededAcquisitionTabs(page);
    await expect(page.getByText("Cities")).toBeVisible();
    await expect(page.getByText("Providers")).toBeVisible();
    await expect(page.getByText("ASNs")).toBeVisible();
    await expectSeededGeoNetworkMetrics(page);
    const teamSwitcher = page.locator('[data-testid="team-switcher-trigger"]:visible').first();
    await expect(teamSwitcher).toBeVisible();
    await expect(teamSwitcher).toContainText("Acme Analytics");

    await page.getByRole("button", { name: /site settings/i }).click();
    await expect(page).toHaveURL(/\/sites\/[^/]+\/settings\/general$/);
    await expect(page.getByRole("tab", { name: /general/i })).toHaveAttribute("aria-selected", "true");

    await page.getByRole("tab", { name: /share/i }).click();
    await expect(page).toHaveURL(/\/sites\/[^/]+\/settings\/share$/);
    await expect(page.getByRole("button", { name: /generate/i })).toBeVisible();

    await page.getByRole("tab", { name: /tracking/i }).click();
    await expect(page).toHaveURL(/\/sites\/[^/]+\/settings\/tracking$/);
    await expect(page.getByTestId("tracking-snippet")).toContainText("hk.js");

    const installMethods = page.getByTestId("tracking-install-method");
    await installMethods.getByText("WordPress", { exact: true }).click();
    await expect(page.getByTestId("tracking-wordpress-directory-link")).toHaveAttribute("href", "https://wordpress.org/plugins/hitkeep/");
    await installMethods.getByText("Server-side", { exact: true }).click();
    await expect(page.getByTestId("tracking-server-snippet")).toContainText("/api/ingest/server/pageview");
    await installMethods.getByText("npm", { exact: true }).click();
    await expect(page.getByTestId("tracking-npm-install")).toContainText("npm install @hitkeep/tracker");
    await installMethods.getByText("Script tag", { exact: true }).click();

    await page.getByRole("button", { name: /advanced options/i }).click();
    await expect(page.getByText("Automatic event tracking")).toBeVisible();
    await expect(page.getByText("Track outbound clicks")).toBeVisible();
    await expect(page.getByText("Track file downloads")).toBeVisible();
    await expect(page.getByText("Track form submissions")).toBeVisible();

    await page.reload();
    await expect(page).toHaveURL(/\/sites\/[^/]+\/settings\/tracking$/);
    await expect(page.getByTestId("tracking-snippet")).toContainText("hk.js");

    await page.getByRole("tab", { name: /access/i }).click();
    await expect(page).toHaveURL(/\/sites\/[^/]+\/settings\/access$/);
    await expect(page.getByRole("heading", { name: "Transfer site" })).toBeVisible();
});

test("team invitation route opens and closes the invite dialog", async ({ page }) => {
    await login(page, "/admin/team/members/invite");

    await expect(page).toHaveURL(/\/admin\/team\/members\/invite$/);
    await expect(page.getByRole("dialog").getByText("Invite team member")).toBeVisible();
    await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
    await expect(page).toHaveURL(/\/admin\/team\/members$/);
});

test("invalid site settings URLs fall back to overview with a notice", async ({ page }) => {
    await login(page, "/sites/not-accessible/settings/general");

    await expect(page).toHaveURL(/\/overview$/);
    await expect(page.getByText("This site is unavailable or you no longer have access.")).toBeVisible();
});

test("dashboard filters by seeded geography and network metrics", async ({ page }) => {
    await login(page, "/dashboard");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await clickSeededMetricRow(page, "Cities", SEEDED_CITY_RE);
    await expect(page.getByText(/City is (Mountain View|New York|Seattle|Berlin|Munich|London|Paris|Amsterdam)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "Providers", SEEDED_PROVIDER_RE);
    await expect(page.getByText(/Provider is (Google LLC|Verizon Business|Comcast Cable|Deutsche Telekom AG|Vodafone GmbH|BT|Orange|KPN)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "ASNs", SEEDED_ASN_RE);
    await expect(page.getByText(/ASN is (AS15169|AS701|AS7922|AS3320|AS3209|AS2856|AS3215|AS1136)/)).toBeVisible();
});

test("ecommerce page surfaces seeded orders and products", async ({ page }) => {
    await login(page, "/ecommerce");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await expect(page.locator('[role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();
    await expect(page.getByText("Revenue over time")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Revenue breakdown" })).toBeVisible();
    await expect(page.getByText("Top products")).toBeVisible();
    await expect(page.getByRole("tab", { name: "Revenue sources" })).toBeVisible();
    await expect(page.getByText("Cities")).toBeVisible();
    await expect(page.getByText("Providers")).toBeVisible();
    await expect(page.getByText("ASNs")).toBeVisible();
    await expectSeededGeoNetworkMetrics(page);
    await expect(page.getByText("Pro Plan")).toBeVisible();
});

test("ecommerce page filters by seeded geography and network metrics", async ({ page }) => {
    await login(page, "/ecommerce");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await clickSeededMetricRow(page, "Cities", SEEDED_CITY_RE);
    await expect(page.getByText(/City is (Mountain View|New York|Seattle|Berlin|Munich|London|Paris|Amsterdam)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "Providers", SEEDED_PROVIDER_RE);
    await expect(page.getByText(/Provider is (Google LLC|Verizon Business|Comcast Cable|Deutsche Telekom AG|Vodafone GmbH|BT|Orange|KPN)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "ASNs", SEEDED_ASN_RE);
    await expect(page.getByText(/ASN is (AS15169|AS701|AS7922|AS3320|AS3209|AS2856|AS3215|AS1136)/)).toBeVisible();
});

test("events page surfaces seeded audience geography and network data", async ({ page }) => {
    await login(page, "/events");
    await selectSeededSite(page);

    const selectedEvent = await selectSeededEvent(page);
    expect(selectedEvent).toBe(SEEDED_EVENT_NAME);
    await expect(page.getByRole("heading", { name: "Event activity" })).toBeVisible();
    await expect(page.locator('[role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();
    await expect(page.getByTestId("event-total-label")).toHaveText("Total events");
    await expect(page.getByText("Cities")).toBeVisible();
    await expect(page.getByText("Providers")).toBeVisible();
    await expect(page.getByText("ASNs")).toBeVisible();
    await expectSeededGeoNetworkMetrics(page);
});

test("events page filters by seeded audience geography and network metrics", async ({ page }) => {
    await login(page, "/events");
    await selectSeededSite(page);

    const selectedEvent = await selectSeededEvent(page);
    expect(selectedEvent).toBe(SEEDED_EVENT_NAME);

    await clickSeededMetricRow(page, "Cities", SEEDED_CITY_RE);
    await expect(page.getByText(/City is (Mountain View|New York|Seattle|Berlin|Munich|London|Paris|Amsterdam)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "Providers", SEEDED_PROVIDER_RE);
    await expect(page.getByText(/Provider is (Google LLC|Verizon Business|Comcast Cable|Deutsche Telekom AG|Vodafone GmbH|BT|Orange|KPN)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "ASNs", SEEDED_ASN_RE);
    await expect(page.getByText(/ASN is (AS15169|AS701|AS7922|AS3320|AS3209|AS2856|AS3215|AS1136)/)).toBeVisible();
});

test("secondary analytics metric cards keep equal-height tabbed surfaces and chained scrolling", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await login(page, "/events");
    await selectSeededSite(page);
    const selectedEvent = await selectSeededEvent(page);
    expect(selectedEvent).toBe(SEEDED_EVENT_NAME);
    await expectMetricCardGroupPolish(page);
    await expectMetricCardScrollChaining(page);

    const filters = page.locator(".hk-report-filter-bar");
    await expect(filters).toHaveCSS("position", "sticky");
    const content = page.getByRole("main").locator(":scope > .overflow-y-auto");
    await content.evaluate((element) => (element.scrollTop = element.scrollHeight));
    await expect
        .poll(async () => {
            const frame = await content.boundingBox();
            const bar = await filters.boundingBox();
            return frame && bar && Math.abs(frame.y - bar.y);
        })
        .toBeLessThanOrEqual(1);

    await page.setViewportSize({ width: 390, height: 900 });
    await login(page, "/ai-chatbots");
    await selectRange(page, SEEDED_EVENT_RANGE);
    await expect(page.locator(".hk-report-filter-bar")).toHaveCSS("position", "static");
    await expectMetricCardGroupPolish(page);
});

test("goals page presents a focused selectable conversion workspace", async ({ page }) => {
    await login(page, "/goals");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await expect(page.getByRole("heading", { name: "Goals" }).first()).toBeVisible();
    await expect(page.getByText("Conversions", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("Converting sessions", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("Conversion rate", { exact: true }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: "Goal definitions" })).toBeVisible();

    await page.getByRole("row").filter({ hasText: "Newsletter Signup" }).click();
    await expect(page).toHaveURL(/goal=[0-9a-f-]+/);
    await expect(page.getByRole("heading", { name: "Newsletter Signup" })).toBeVisible();
    await expect(page.locator('[role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();
    const matchingTraffic = page.locator("app-traffic-records-card");
    await expect(matchingTraffic.getByRole("heading", { name: "Matching traffic" })).toBeVisible();
    await expect(matchingTraffic.getByText("Page views from sessions that completed this goal.")).toBeVisible();
    await expect(matchingTraffic.getByRole("button", { name: /Export CSV/i })).toBeVisible();
});

test("funnels page presents inline step performance for one subject", async ({ page }) => {
    await login(page, "/funnels");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await expect(page.getByText("Entries", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("Completions", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("Completion rate", { exact: true }).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: "Funnel definitions" })).toBeVisible();

    await page.getByRole("row").filter({ hasText: "Acquisition Funnel" }).click();
    await expect(page).toHaveURL(/funnel=[0-9a-f-]+/);
    await expect(page.getByRole("heading", { name: "Acquisition Funnel" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Step performance" })).toBeVisible();
    await expect(page.getByText("event: trial_started", { exact: true })).toBeVisible();
    await expect(page.locator('[role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();
    const matchingTraffic = page.locator("app-traffic-records-card");
    await expect(matchingTraffic.getByRole("heading", { name: "Matching traffic" })).toBeVisible();
    await expect(matchingTraffic.getByText("Page views from sessions that entered this funnel.")).toBeVisible();
    await expect(matchingTraffic.getByRole("button", { name: /Export CSV/i })).toBeVisible();
});

test("ai agents page shows the fetch depth section with correlation insights", async ({ page }) => {
    await login(page, "/ai-agents");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    // The fetch depth section lives inside the single AI agents page, and its
    // scalars split into three themed strips once fetch records exist.
    await expect(page.locator(AI_VISIBILITY_FETCH_DEPTH_STRIPS)).toBeVisible();
    await expect(page.getByRole("heading", { name: "Crawler fetch depth" })).toBeVisible();
    await expect(page.locator(AI_VISIBILITY_FETCH_DEPTH_STRIPS).getByRole("heading")).toHaveText(["Fetch volume", "Fetches and AI referrals", "Delivery health"]);
    await expect.poll(async () => readStatStripValue(page, AI_VISIBILITY_CORRELATION_STRIP, "Matched paths")).toBeGreaterThan(0);
    await expect(page.locator(AI_VISIBILITY_CORRELATION_STRIP).getByText("Matched visits", { exact: true })).toBeVisible();
    // The main report keeps the correlated pages visible. More breakdowns are opt-in.
    const traffic = page.getByRole("group", { name: "AI agent traffic over time" });
    const tracked = traffic.getByRole("button", { name: "Tracked agent hits" });
    await expect(tracked).toHaveAttribute("aria-pressed", "true");
    await tracked.press("Enter");
    await expect(tracked).toHaveAttribute("aria-pressed", "false");
    await expect(traffic.getByRole("button", { name: "AI referral sessions" })).toHaveAttribute("aria-pressed", "true");
    await expect(traffic.getByRole("button", { name: "Server log requests" })).toHaveAttribute("aria-pressed", "true");
    const details = page.locator("app-ai-agents-page .breakdown-toggle");
    await expect(details).toHaveAttribute("aria-expanded", "false");
    await details.press("Space");
    await expect(details).toHaveAttribute("aria-expanded", "true");
    await expect(page.locator("app-metric-card-group")).toHaveCount(2);
    await details.press("Enter");
    await expect(details).toHaveAttribute("aria-expanded", "false");
    await expect(page.locator(AI_VISIBILITY_CORRELATION_TABLES)).toBeVisible();
    await expect(page.locator("app-metric-card-group")).toHaveCount(1);
    await expect(page.getByRole("heading", { name: "Correlation breakdowns" })).toBeVisible();
    await expect(page.locator(AI_VISIBILITY_CORRELATION_TABLES).getByRole("tab", { name: "AI referral visits by path", exact: true })).toHaveAttribute("aria-selected", "true");
    await expect(page.getByTestId("ai-visibility-fetch-depth")).toContainText("same path occurs at fetch time or up to 30 days later");
    await expect(page.getByRole("tab", { name: "Opportunity pages" })).toBeVisible();
    await expect(page.getByRole("tab", { name: "Failure hotspots" })).toBeVisible();
    await expect(page.getByText("GPTBot").first()).toBeVisible();
    // There is no tab bar any more: one page, stacked sections.
    await expect(page.locator('[data-testid="ai-agents-nav-tabs"]')).toHaveCount(0);
    // The seeded site forwards fetch logs, so the page never pitches the setup.
    await expect(page.locator('[data-testid="ai-agents-enrich-callout"]')).toHaveCount(0);
});

test("ai agents page reports merged activity with per-row provenance", async ({ page }) => {
    await login(page, "/ai-agents");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    // Pages crawled counts distinct paths across both feeds, so it can never be
    // zero for this site, and the merged KPI card is the only place it appears.
    await expect(page.locator(AI_AGENTS_TRAFFIC_KPIS).getByText("Pages crawled", { exact: true })).toBeVisible();
    // The fetch-depth strip states fetch-only scalars, headed by the fetch volume.
    await expect.poll(async () => readStatStripValue(page, AI_VISIBILITY_FETCH_DEPTH_STRIPS, "Total fetches")).toBeGreaterThan(0);
    await expect(page.locator(AI_VISIBILITY_FETCH_DEPTH_STRIPS).getByText("Unique paths")).toHaveCount(0);

    // GPTBot arrives through both feeds, so its row states where the count came from.
    const agentsPanel = await expectSeededMetricValue(page, "AI agents", SEEDED_AI_AGENT_RE);
    const badge = agentsPanel.getByRole("button", { name: SEEDED_AI_AGENT_RE }).locator(".metric-list__provenance");
    await expect(badge).toBeVisible();
    await expect(badge).toHaveText(/^\+[\d,.]+ logs$/);
    await expect(badge).toHaveAttribute("title", SEEDED_AI_PROVENANCE_RE);
});

test("ai agents page filters by a crawled page from the merged breakdown", async ({ page }) => {
    await login(page, "/ai-agents");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await clickSeededMetricRow(page, "Pages crawled", SEEDED_AI_PATH);

    const chips = page.locator(AI_AGENTS_PAGE_CHIPS);
    await expect(chips.getByText(`Page path is ${SEEDED_AI_PATH}`, { exact: true })).toBeVisible();
    // The page filter narrows both feeds, so the whole report re-renders under it.
    await expect(page.locator(AI_AGENTS_TRAFFIC_KPIS)).toBeVisible();
    await expect(page.locator('[data-testid="ai-agents-hero-chart"]')).toBeVisible();
    await expect(page.locator(AI_VISIBILITY_FETCH_DEPTH_STRIPS)).toBeVisible();

    await chips.getByRole("button", { name: "Remove filter" }).click();
    await expect(chips.getByRole("button", { name: "Remove filter" })).toHaveCount(0);
});

test("legacy ai routes redirect to the single ai agents page", async ({ page }) => {
    await login(page, "/ai-visibility");
    await expect(page).toHaveURL(/\/ai-agents$/);

    await page.goto("/ai-agents/crawlers", { waitUntil: "domcontentloaded" });
    await expect(page).toHaveURL(/\/ai-agents$/);

    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await expect(page.getByRole("heading", { name: "Crawler fetch depth" })).toBeVisible();
});

test("ai agents page shows seeded agent traffic and filters by agent", async ({ page }) => {
    await login(page, "/ai-agents");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);
    await expect(page.locator('[role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();

    await expect(page.locator('[data-testid="ai-agent-traffic-kpis"]')).toBeVisible();
    await expect(page.locator('[data-testid="ai-agents-hero-chart"]')).toBeVisible();
    await expect(page.getByText("AI referral visits", { exact: true }).first()).toBeVisible();
    await expectSeededMetricValue(page, "AI sources", SEEDED_AI_SOURCE_RE);

    await clickSeededMetricRow(page, "AI agents", SEEDED_AI_AGENT_RE);

    const chips = page.locator(AI_AGENTS_PAGE_CHIPS);
    // The agent dimension exists on both feeds, so the chip carries no qualifier.
    await expect(chips.getByText("AI agent is GPTBot", { exact: true })).toBeVisible();
    // The agent filter reaches the fetch-only side too, so the fetch depth card
    // and its correlation tiles stay on screen with the filter applied.
    await expect(page.locator(AI_VISIBILITY_FETCH_DEPTH_STRIPS)).toBeVisible();
    await expect(page.locator(AI_VISIBILITY_CORRELATION_STRIP).getByText("Matched paths", { exact: true })).toBeVisible();

    await chips.getByRole("button", { name: "Remove filter" }).first().click();
    await expect(chips.getByText("AI agent is GPTBot", { exact: true })).toHaveCount(0);
    await expect(chips.getByRole("button", { name: "Remove filter" })).toHaveCount(0);
});

test("ai agents page displays concise category and source chips", async ({ page }) => {
    await login(page, "/ai-agents");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    // Categories scope the whole merged report: no qualifier on the chip.
    await clickSeededMetricRow(page, "AI agent categories", SEEDED_AI_CATEGORY_RE);

    const chips = page.locator(AI_AGENTS_PAGE_CHIPS);
    await expect(chips.getByText(/^AI category is (Training crawlers|AI search crawlers|AI assistants)$/)).toBeVisible();

    // A crawler-category filter selects hits that carry no referrer at all, so
    // it has to come off before the referral dimension has rows to click.
    await chips.getByRole("button", { name: "Remove filter" }).click();
    await expect(chips.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    // Referrers only exist on the tracked side, so that one chip says so.
    await clickSeededMetricRow(page, "AI sources", SEEDED_AI_SOURCE_RE);
    await expect(chips.getByText(/^AI source is (ChatGPT|Claude|Perplexity|Gemini|DeepSeek)$/)).toBeVisible();

    await chips.getByRole("button", { name: "Remove filter" }).click();
    await expect(chips.getByRole("button", { name: "Remove filter" })).toHaveCount(0);
});

test("ai chatbot page surfaces seeded audience geography and network data", async ({ page }) => {
    await login(page, "/ai-chatbots");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);
    await expect(page.locator('[role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();

    await expect(page.getByRole("heading", { name: "Conversation activity" })).toBeVisible();
    await expect(page.getByText("Conversations", { exact: true }).first()).toBeVisible();
    await expect(page.getByRole("tab", { name: "Cities", exact: true })).toBeVisible();
    await expect(page.getByRole("tab", { name: "Providers", exact: true })).toBeVisible();
    await expect(page.getByRole("tab", { name: "ASNs", exact: true })).toBeVisible();
    await expectSeededGeoNetworkMetrics(page);
});

test("ai chatbot page filters by seeded audience geography and network metrics", async ({ page }) => {
    await login(page, "/ai-chatbots");
    await selectSeededSite(page);
    await selectRange(page, SEEDED_EVENT_RANGE);

    await clickSeededMetricRow(page, "Cities", SEEDED_CITY_RE);
    await expect(page.getByText(/City is (Mountain View|New York|Seattle|Berlin|Munich|London|Paris|Amsterdam)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "Providers", SEEDED_PROVIDER_RE);
    await expect(page.getByText(/Provider is (Google LLC|Verizon Business|Comcast Cable|Deutsche Telekom AG|Vodafone GmbH|BT|Orange|KPN)/)).toBeVisible();
    await page.getByRole("button", { name: "Remove filter" }).click();
    await expect(page.getByRole("button", { name: "Remove filter" })).toHaveCount(0);

    await clickSeededMetricRow(page, "ASNs", SEEDED_ASN_RE);
    await expect(page.getByText(/ASN is (AS15169|AS701|AS7922|AS3320|AS3209|AS2856|AS3215|AS1136)/)).toBeVisible();
});

test("team admin page shows seeded members and administration tabs", async ({ page }) => {
    await login(page, "/admin/team");
    await expect(page.getByRole("heading", { name: "Acme Analytics" })).toBeVisible();

    await page.getByRole("tab", { name: /^Members$/i }).click();
    await expect(page).toHaveURL(/\/admin\/team\/members$/);
    const membersPanel = page.locator("app-team-members");
    await expect(membersPanel.getByText("bob@devtools.co")).toBeVisible();
    await expect(membersPanel.getByText("diana@saaslaunch.com")).toBeVisible();

    await page.getByRole("tab", { name: /^API Clients$/i }).click();
    await expect(page.getByRole("heading", { name: "Team API clients" })).toBeVisible();

    await page.getByRole("tab", { name: /^Custom Domains$/i }).click();
    await expect(page.getByRole("heading", { name: "Custom domains", level: 2, exact: true })).toBeVisible();
    const trackingDomain = `track-${Date.now()}.acme-analytics.io`;
    const customDomainsUrl = page.url();
    await page.locator("app-team-tracking-domains header").getByRole("button", { name: "Add domain" }).click();
    const addDomainDialog = page.getByRole("dialog", { name: "Add domain" });
    await addDomainDialog.getByPlaceholder("analytics.example.com").fill(trackingDomain);
    await expect(addDomainDialog.getByRole("button", { name: "Add domain" })).toBeEnabled();
    await addDomainDialog.getByRole("button", { name: "Add domain" }).click();
    // A successful create opens the DNS setup dialog with the records to copy.
    const setupDialog = page.getByRole("dialog", { name: "DNS setup" });
    await expect(setupDialog.getByText(`_hitkeep-tracking.${trackingDomain}`)).toBeVisible();
    await setupDialog.getByRole("button", { name: "Cancel" }).click();
    await expect(page).toHaveURL(customDomainsUrl);
    await expect(page.getByText(/Tracking domain added\./)).toBeVisible();
    await expect(page.locator("app-team-tracking-domains tbody").getByText(trackingDomain, { exact: true })).toBeVisible();

    await page.getByRole("tab", { name: /^Branding$/i }).click();
    await expect(page.getByText("Team name", { exact: true })).toBeVisible();
    await expect(page.getByText("Team logo", { exact: true })).toBeVisible();

    await page.getByRole("tab", { name: /^Danger Zone$/i }).click();
    await expect(page.getByRole("heading", { name: "Leave team" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Archive team" })).toBeVisible();
    await page.getByRole("button", { name: "Leave team" }).click();
    const leaveDialog = page.getByRole("alertdialog", { name: "Leave team" });
    await expect(leaveDialog).toBeVisible();
    await expect(leaveDialog.getByRole("button", { name: "Leave team" })).toBeDisabled();
    await leaveDialog.getByLabel("Type Acme Analytics to confirm").fill("Acme Analytics");
    await expect(leaveDialog.getByRole("button", { name: "Leave team" })).toBeEnabled();
    await leaveDialog.getByRole("button", { name: "Cancel" }).click();

    await page.getByRole("tab", { name: /^Activity$/i }).click();
    await expect(page.getByRole("search", { name: "Audit filters" })).toBeVisible();
});

test("public share links render seeded analytics without login", async ({ page }) => {
    await page.goto(`/share/${E2E_SHARE_TOKEN}/dashboard`, { waitUntil: "domcontentloaded" });
    await selectRange(page, SEEDED_EVENT_RANGE);
    await expect(page.locator("app-segment-picker")).toHaveCount(0);

    await expect(page).toHaveURL(new RegExp(`/share/${E2E_SHARE_TOKEN}/dashboard`));
    await expect(page.getByText("Latest Hits")).toBeVisible();
    await expect(page.locator('[role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();
    await expectSeededAcquisitionTabs(page);
    await expect(page.getByText("Cities")).toBeVisible();
    await expect(page.getByText("Providers")).toBeVisible();
    await expect(page.getByText("ASNs")).toBeVisible();
    await expectSeededGeoNetworkMetrics(page);
    await expect(page.getByRole("button", { name: /share dashboard/i })).toHaveCount(0);
});

test("UTM keeps Analytics as the default alongside Generator and QR codes", async ({ page }) => {
    await login(page, "/utm");
    await expect(page.getByRole("tab", { name: "Analytics", exact: true })).toHaveAttribute("aria-selected", "true");
    await expect(page.locator("app-utm-analytics app-report-range-toolbar")).toBeVisible();
    await page.getByRole("tab", { name: /Generator|Builder/ }).click();
    await expect(page).toHaveURL(/\/utm\/builder$/);
    await page.getByRole("tab", { name: "QR codes", exact: true }).click();
    await expect(page).toHaveURL(/\/utm\/qr-codes$/);
    await expect(page.locator("app-utm-analytics")).toHaveCount(0);
    await page.goBack();
    await expect(page).toHaveURL(/\/utm\/builder$/);
    await page.goBack();
    await expect(page).toHaveURL(/\/utm$/);
    await page.reload();
    await expect(page.getByRole("tab", { name: "Analytics", exact: true })).toHaveAttribute("aria-selected", "true");

    // Today can have a single interval just after midnight. Keep the default navigation checks above.
    await selectRange(page, SEEDED_EVENT_RANGE);
    await expect(page.locator('app-utm-analytics [role="application"][aria-description*="Drag across at least two chart intervals"]')).toBeVisible();
});

for (const mobile of [false, true]) {
    test.describe(mobile ? "German mobile comparison" : "English desktop comparison", () => {
        if (mobile) test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

        test("opens a KPI dialog and inspects both traffic periods", async ({ page }) => {
            if (mobile) {
                await page.route("**/api/user/bootstrap", async (route) => {
                    const response = await route.fetch();
                    const payload = await response.json();
                    await route.fulfill({ response, json: { ...payload, preferences: { ...payload.preferences, default_locale: "de-DE" } } });
                });
            }

            await login(page, "/dashboard");
            await selectSeededSite(page);
            const comparison = page.locator('app-kpi-card button[aria-haspopup="dialog"]').first();
            await expect(comparison).toHaveAccessibleName(mobile ? /Seitenaufrufe vergleichen/ : /Compare Pageviews/);
            if (mobile) await comparison.tap();
            else {
                await comparison.focus();
                await comparison.press("Enter");
            }
            const dialog = page.getByRole("dialog", { name: mobile ? "Seitenaufrufe" : "Pageviews" });
            await expect(dialog).toBeVisible();
            await expect(dialog.getByText(mobile ? "Absolute Änderung" : "Absolute change")).toBeVisible();
            await dialog.getByText(mobile ? "Genaue Zeiten" : "Exact times").click();
            await expect(dialog.getByText(mobile ? /am Vortag, jeweils nach Ortszeit/ : /same local times on the previous day/)).toBeVisible();
            await page.keyboard.press("Escape");
            await expect(dialog).toBeHidden();
            await expect(comparison).toBeFocused();

            const chart = page.locator("app-traffic-chart");
            const canvas = chart.locator("canvas").first();
            await expect(canvas).toBeVisible();
            const tooltip = chart.locator(".hk-chart-point-tooltip");
            if (mobile) await canvas.tap({ position: { x: 100, y: 140 } });
            else await canvas.hover({ position: { x: 140, y: 140 } });
            await expect(tooltip).toBeVisible();
            await expect(page.getByRole("dialog")).toHaveCount(0);
            await expect(tooltip.locator("strong")).toHaveText([mobile ? /Aktueller Zeitraum/ : /Current period/, mobile ? /Vorheriger Zeitraum/ : /Previous period/]);

            if (!mobile) {
                await tooltip.hover();
                await expect.poll(() => tooltip.evaluate((element) => element.matches(":hover"))).toBe(true);
                await page.keyboard.press("Escape");
                await expect(tooltip).toBeHidden();
                await canvas.hover({ position: { x: 215, y: 140 } });
                await expect(tooltip).toBeVisible();
            }
            const pageviews = chart.getByRole("button", { name: mobile ? "Seitenaufrufe" : "Pageviews", exact: true });
            await pageviews.focus();
            await pageviews.press("Space");
            await expect(pageviews).toHaveAttribute("aria-pressed", "false");

            await expect(chart.getByRole("button", { name: mobile ? "Diagramm prüfen" : "Inspect chart" })).toHaveCount(0);
            const inspect = chart.getByRole("application");
            const lastToggle = chart.locator("app-chart-legend button").last();
            await lastToggle.press("Tab");
            await expect(inspect).toBeFocused();
            await inspect.press("ArrowRight");
            await expect(chart.getByRole("status")).toContainText(mobile ? "Vorheriger Zeitraum" : "Previous period");
            await inspect.press("Escape");
            await expect(tooltip).toBeHidden();
            await expect(inspect).toBeFocused();
            await inspect.press("Shift+Tab");
            await expect(lastToggle).toBeFocused();
            await lastToggle.press("Tab");
            await inspect.press("End");
            await expect(inspect).toBeFocused();
            await inspect.press("Escape");
            await inspect.press("Tab");
            const style = chart.getByRole("radiogroup");
            await expect(style.getByRole("radio", { checked: true })).toBeFocused();
            const original = await style.getByRole("radio", { checked: true }).inputValue();
            await page.keyboard.press("ArrowRight");
            await expect(style.getByRole("radio", { checked: true })).not.toHaveValue(original);
            const values = chart.getByRole("button", { name: mobile ? "Werte" : "Values", exact: true });
            await values.click();
            await expect(values).toHaveAttribute("aria-expanded", "true");
            await expect(chart.locator("dl")).not.toHaveCount(0);
            await values.click();
            await expect(values).toHaveAttribute("aria-expanded", "false");
        });
    });
}

test("segment search stays within the viewport in both color modes", async ({ page }) => {
    const items = Array.from({ length: 5 }, (_, i) => ({ id: String(i), name: "Search traffic " + i, filters: [{ type: "city", value: "Berlin" }], revision: 1 }));
    await page.route("**/api/sites/*/segments", (route) => route.fulfill({ json: items }));
    await login(page, "/dashboard");
    await selectSeededSite(page);
    const picker = page.locator("app-segment-picker > button");
    for (const width of [1440, 375]) {
        await page.setViewportSize({ width, height: 800 });
        for (const dark of [false, true]) {
            await page.evaluate((enabled) => document.documentElement.classList.toggle("p-dark", enabled), dark);
            await picker.click();
            const menu = page.getByRole("dialog", { name: "Segments" });
            const search = menu.getByRole("searchbox");
            await expect(search).toBeFocused();
            await search.fill("traffic 3");
            await expect(menu.getByRole("button", { name: items[3].name, exact: true })).toBeVisible();
            const box = await menu.boundingBox();
            expect(box.x).toBeGreaterThanOrEqual(0);
            expect(box.y).toBeGreaterThanOrEqual(0);
            expect(box.x + box.width).toBeLessThanOrEqual(width);
            expect(box.y + box.height).toBeLessThanOrEqual(800);
            await search.press("Escape");
            await expect(menu).toBeHidden();
            await expect(picker).toBeFocused();
        }
    }
});

test("saved segments apply an inline snapshot that survives definition deletion", async ({ page }) => {
    const name = "City pages " + Date.now();
    await login(page, "/dashboard");
    await selectSeededSite(page);
    const url = new URL(page.url());
    url.searchParams.append("filter", "path[contains]:/city/");
    url.searchParams.append("filter", "path[not_contains]:/preview/");
    await page.goto(url.toString());
    const toolbar = page.locator("app-report-filter-toolbar");
    const picker = toolbar.locator("app-segment-picker button").first();
    await expect(toolbar.getByRole("button", { name: "Clear all" })).toBeVisible();
    await toolbar.scrollIntoViewIfNeeded();
    await picker.click();
    await page.getByRole("button", { name: "Save current filters as segment…" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Segment name").fill(name);
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(picker).toHaveText(name);
    await toolbar.getByRole("button", { name: "Clear all" }).click();
    await expect(picker).toContainText("Modified");
    await picker.click();
    await page.getByRole("dialog").getByRole("button", { name, exact: true }).click();
    await expect.poll(() => new URL(page.url()).searchParams.getAll("filter")).toEqual(["path[contains]:/city/", "path[not_contains]:/preview/"]);
    const bookmark = page.url();
    await expect(toolbar.getByRole("button", { name: "Clear all" })).toBeVisible();
    await toolbar.getByRole("button", { name: /Edit.*contains.*city/ }).click();
    await page.getByRole("combobox", { name: "Value", exact: true }).fill("/cities/");
    await page.getByRole("combobox", { name: "Value", exact: true }).press("Enter");
    await expect(picker).toContainText("Modified");
    await picker.click();
    const menu = page.getByRole("dialog", { name: "Segments", exact: true });
    await expect(menu.getByRole("button", { name: "Save as new segment…" })).toBeVisible();
    await menu.getByRole("button", { name: `Update “${name}”` }).click();
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(picker).toHaveText(name);
    await picker.click();
    await menu.getByRole("button", { name: "Delete " + name, exact: true }).click();
    const deleted = page.waitForResponse((response) => response.request().method() === "DELETE" && response.url().includes("/segments/"));
    await page.getByRole("alertdialog").getByRole("button", { name: "Delete", exact: true }).click();
    expect((await deleted).status()).toBe(204);
    await expect(picker).toHaveText("Segments");
    await page.goto(bookmark);
    await expect(page.locator("app-filter-chip-row").first()).toContainText("/city/");
    await expect(page.locator("app-filter-chip-row").first()).toContainText("/preview/");
});

test("publishes the site-specific agent instructions before login", async ({ request }) => {
    const response = await request.get("/agent-setup/prompt.md?site=acme-analytics.io");
    expect(response.ok()).toBe(true);
    expect(response.headers()["content-type"]).toBe("text/markdown; charset=utf-8");
    expect(await response.text()).toContain("`acme-analytics.io`");
});
