const { test, expect } = require("playwright/test");
const { login } = require("./support/auth");

const PRIMARY_SEEDED_SITE_DOMAIN = "acme-analytics.io";
const REFRESH_TIMEOUT_MS = 10_000;
const STREAM_TIMEOUT_MS = 15_000;

test.describe("realtime smoke", () => {
    test("refreshes goal stats live and reloads hits only for a selected goal cohort", async ({ page }) => {
        const realtimeStreams = collectRealtimeStreams(page);
        const analytics = collectAnalyticsRequests(page);

        await login(page, "/dashboard");
        const site = await getSeededSite(page);
        const expectRead = (kind, goalID = null) => expect.poll(() => analytics.statuses(site.id, kind, goalID), { timeout: REFRESH_TIMEOUT_MS, message: `Expected a successful ${kind} read for ${goalID ?? "all traffic"}` }).toContain(200);

        await selectSeededSite(page, site.domain);
        await expect(page.getByText("Latest Hits")).toBeVisible();

        // The server flushes the stream headers after subscription. A request alone can race the goal change.
        await expect.poll(() => realtimeStreams.some((path) => path.endsWith(`/api/sites/${site.id}/realtime`)), { timeout: STREAM_TIMEOUT_MS }).toBeTruthy();

        await Promise.all([expectRead("stats"), expectRead("hits")]);
        const suffix = Date.now();
        const goalName = `Realtime smoke ${suffix}`;
        const goal = page.getByRole("button", { name: goalName, exact: true });
        let selectedGoalID;

        try {
            analytics.reset();
            const createResponse = await page.request.post(`/api/sites/${site.id}/goals`, {
                headers: originHeaders(page),
                data: {
                    name: goalName,
                    type: "event",
                    value: `realtime_smoke_${suffix}`
                }
            });
            const createBody = await createResponse.text();
            expect(createResponse.status(), `create goal returned ${createResponse.status()}: ${createBody}`).toBe(201);

            // A definition change updates the goal list but cannot change unfiltered hits.
            await expectRead("stats");
            await expect(goal).toBeVisible();
            expect(analytics.statuses(site.id, "hits")).toEqual([]);

            // Settle the selection's own reads before deleting the temporary goal.
            await page.getByRole("button", { name: "Newsletter Signup", exact: true }).click();
            await expect(page).toHaveURL(/goal=[0-9a-f-]+/);
            selectedGoalID = new URL(page.url()).searchParams.get("goal");
            await Promise.all([expectRead("stats", selectedGoalID), expectRead("hits", selectedGoalID)]);
            await expect(goal).toBeVisible();
            expect(analytics.statuses(site.id, "hits", null)).toEqual([]);
        } finally {
            analytics.reset();
            await deleteGoalByName(page, site.id, goalName);
        }

        // The same live invalidation now affects the selected goal cohort.
        await Promise.all([expectRead("stats", selectedGoalID), expectRead("hits", selectedGoalID)]);
        await expect(goal).toHaveCount(0);
        await expect(page.getByText("Goal: Newsletter Signup", { exact: true })).toBeVisible();
    });
});

async function getSeededSite(page, domain = PRIMARY_SEEDED_SITE_DOMAIN) {
    const response = await page.request.get("/api/sites");
    const body = await response.text();
    expect(response.ok(), `get sites returned ${response.status()}: ${body}`).toBeTruthy();

    const site = JSON.parse(body).find((candidate) => candidate.domain === domain);
    expect(site, `expected seeded site ${domain}`).toBeTruthy();
    return site;
}

async function selectSeededSite(page, domain = PRIMARY_SEEDED_SITE_DOMAIN) {
    const combobox = page.locator('app-site-selector [role="combobox"]:visible').first();
    await expect(combobox).toBeVisible();

    const currentSite = ((await combobox.textContent()) || "").trim();
    if (currentSite.includes(domain)) {
        return;
    }

    await page.locator('[aria-label="Select a site to view stats"]:visible').first().click();

    const option = page.locator('[role="option"]:visible').filter({ hasText: domain }).first();
    await expect(option).toBeVisible();
    await option.click();

    await expect(combobox).toContainText(domain);
}

async function deleteGoalByName(page, siteID, name) {
    const goalsResponse = await page.request.get(`/api/sites/${siteID}/goals`);
    const goalsBody = await goalsResponse.text();
    expect(goalsResponse.ok(), `get goals returned ${goalsResponse.status()}: ${goalsBody}`).toBeTruthy();

    const goal = JSON.parse(goalsBody).find((candidate) => candidate.name === name);
    if (!goal) {
        return;
    }

    const deleteResponse = await page.request.delete(`/api/sites/${siteID}/goals/${goal.id}`, {
        headers: originHeaders(page)
    });
    expect([200, 404]).toContain(deleteResponse.status());
}

function collectRealtimeStreams(page) {
    const streams = [];
    page.on("response", (response) => {
        if (response.ok() && response.headers()["content-type"]?.startsWith("text/event-stream")) {
            streams.push(new URL(response.url()).pathname);
        }
    });
    return streams;
}

function collectAnalyticsRequests(page) {
    const requests = new Map();
    page.on("request", (request) => {
        const url = new URL(request.url());
        if (request.method() === "GET" && /\/(stats|hits)$/.test(url.pathname)) {
            requests.set(request, { url, status: null });
        }
    });
    page.on("response", (response) => {
        const entry = requests.get(response.request());
        if (entry) entry.status = response.status();
    });

    return {
        // A response to a request started before reset cannot satisfy the next phase.
        reset() {
            requests.clear();
        },
        statuses(siteID, kind, goalID) {
            return [...requests.values()].filter(({ url }) => url.pathname === `/api/sites/${siteID}/${kind}` && (goalID === undefined || url.searchParams.get("goal_id") === goalID)).map(({ status }) => status);
        }
    };
}

function originHeaders(page) {
    return { Origin: new URL(page.url()).origin };
}
