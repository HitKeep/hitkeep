const path = require("node:path");
const { test, expect } = require("playwright/test");

const TRACKER_FIXTURE_DIR = path.resolve(__dirname, "../../../tests/fixtures/tracker");
const TRACKER_SCRIPT_PATH = path.resolve(__dirname, "../dist/dashboard/browser/hk.js");

test.beforeEach(async ({ context }) => {
    // The local fixture simulates a visitor. core.spec.ts verifies WebDriver traffic is ignored.
    await context.addInitScript(() => {
        if (location.hostname === "lvh.me") Object.defineProperty(navigator, "webdriver", { value: false });
    });

    await context.route("**/ingest", async (route) => {
        await route.fulfill({ status: 204, body: "" });
    });

    await context.route("**/ingest/event", async (route) => {
        await route.fulfill({ status: 204, body: "" });
    });

    await context.route("**/hk.js", async (route) => {
        await route.fulfill({
            path: TRACKER_SCRIPT_PATH,
            contentType: "application/javascript"
        });
    });

    await context.route("**/hk-vitals.js", async (route) => {
        await route.fulfill({ status: 200, body: "", contentType: "application/javascript" });
    });

    await context.route("**/tracker-fixtures/**", async (route) => {
        const url = new URL(route.request().url());
        const relativePath = decodeURIComponent(url.pathname).replace(/^\/tracker-fixtures\/?/, "");
        const fixturePath = path.resolve(TRACKER_FIXTURE_DIR, relativePath);
        if (!fixturePath.startsWith(`${TRACKER_FIXTURE_DIR}${path.sep}`)) {
            await route.fulfill({ status: 403, body: "Forbidden" });
            return;
        }

        await route.fulfill({
            path: fixturePath,
            contentType: trackerFixtureContentType(fixturePath)
        });
    });
});

function trackerFixtureUrl(baseURL, search = "") {
    const base = new URL(baseURL);
    const params = new URLSearchParams(search);
    if (!params.has("disableBeacon")) {
        params.set("disableBeacon", "1");
    }
    const query = params.toString() ? `?${params.toString()}` : "";
    return `${base.protocol}//lvh.me:${base.port}/tracker-fixtures/auto-events.html${query}`;
}

async function gotoTrackerFixture(page, baseURL, search = "") {
    await page.goto(trackerFixtureUrl(baseURL, search));
    await expect.poll(() => page.evaluate(() => Boolean(window.hk?._bootstrapped))).toBe(true);
}

function trackerFixtureContentType(filePath) {
    switch (path.extname(filePath)) {
        case ".csv":
            return "text/csv";
        case ".html":
            return "text/html";
        default:
            return "application/octet-stream";
    }
}

function collectEventPayloads(page) {
    const payloads = [];

    page.on("request", (request) => {
        if (!request.url().includes("/ingest/event")) {
            return;
        }

        const body = request.postData();
        if (!body) {
            return;
        }

        payloads.push(JSON.parse(body));
    });

    return payloads;
}

function collectTrackerRequests(page) {
    const requests = [];

    page.on("request", (request) => {
        if (request.method() !== "POST" || !request.url().includes("/ingest")) {
            return;
        }
        requests.push({
            url: request.url(),
            payload: JSON.parse(request.postData() || "{}")
        });
    });

    return requests;
}

async function waitForEventRequest(page) {
    const request = await page.waitForRequest((candidate) => candidate.url().includes("/ingest/event") && candidate.method() === "POST");
    return JSON.parse(request.postData() || "{}");
}

test("tracks outbound clicks and still navigates", async ({ page, baseURL }) => {
    await gotoTrackerFixture(page, baseURL);

    const requestPromise = waitForEventRequest(page);
    await Promise.all([page.waitForURL(/external\.lvh\.me.*external-target\.html/), page.locator("#outbound-link").click()]);

    const payload = await requestPromise;
    expect(payload.n).toBe("outbound_click");
    expect(payload.p).toEqual({
        target_host: "external.lvh.me",
        target_path: "/tracker-fixtures/external-target.html",
        target_protocol: "http"
    });
});

test("defers pageviews, events, and web vitals until prerender activation", async ({ page, baseURL }) => {
    await page.addInitScript(() => {
        let prerendering = true;
        Object.defineProperty(document, "prerendering", {
            configurable: true,
            get: () => prerendering
        });
        window.activatePrerenderFixture = () => {
            prerendering = false;
            document.dispatchEvent(new Event("prerenderingchange"));
        };
    });
    const requests = collectTrackerRequests(page);

    await gotoTrackerFixture(page, baseURL, "enableVitals=1&disableBeacon=1&utm_source=speculative");
    await page.evaluate(() => {
        window.hk.event("prerendered_event", { step: 1 });
        window.hk._webVitals.emit({
            n: "LCP",
            v: 1200,
            p: "/before-activation",
            sid: window.hk._webVitals.sessionId,
            pid: window.hk._webVitals.pageId(),
            tsrc: window.hk._webVitals.trackerSource,
            tv: window.hk._webVitals.trackerVersion
        });
        window.history.replaceState({}, "", "/tracker-fixtures/activated.html?utm_source=activated");
    });

    await page.waitForTimeout(200);
    expect(requests).toHaveLength(0);

    await page.evaluate(() => window.activatePrerenderFixture());
    await expect.poll(() => requests.length).toBe(3);

    expect(requests.map((request) => new URL(request.url).pathname)).toEqual(["/ingest", "/ingest/event", "/ingest/web-vitals"]);
    expect(requests[0].payload.path).toBe("/tracker-fixtures/activated.html");
    expect(requests[0].payload.u_src).toBe("activated");
    expect(requests[1].payload.n).toBe("prerendered_event");
    expect(requests[1].payload.path).toBe("/tracker-fixtures/activated.html");
    expect(requests[2].payload.p).toBe("/tracker-fixtures/activated.html");
    expect(requests[2].payload.pid).toBe(requests[0].payload.page_id);
});

test("keeps current and referring queries out of same-origin tracker requests", async ({ page, baseURL }) => {
    const target = new URL("paid.html?gclid=&gclid=private-click-id&utm_medium=cpc", trackerFixtureUrl(baseURL));
    const source = new URL("external-target.html?private-referring-query=1", target);
    await page.route(target.href, (route) =>
        route.fulfill({
            contentType: "text/html",
            headers: { "referrer-policy": "unsafe-url" },
            body: `<script async src="/hk.js" referrerpolicy="no-referrer" data-enable-paid-signals="true" data-enable-declarative-events="true" data-enable-web-vitals="true"></script>
                <button type="button" data-hk-event="named_click">Named click</button>`
        })
    );
    await page.goto(source.href);
    const requests = collectTrackerRequests(page);
    const waitForPath = (path) => page.waitForRequest((request) => new URL(request.url()).pathname === path);

    const landing = waitForPath("/ingest");
    const vitalsBundle = waitForPath("/hk-vitals.js");
    await page.evaluate((url) => {
        window.location.href = url;
    }, target.href);
    const landingRequest = await landing;

    const named = waitForPath("/ingest/event");
    await page.getByRole("button", { name: "Named click" }).click();
    const namedRequest = await named;

    const vital = waitForPath("/ingest/web-vitals");
    await page.evaluate(() => {
        const context = window.hk._webVitals;
        context.emit({ n: "LCP", v: 100, p: context.getPath(), sid: context.sessionId, pid: context.pageId(), tsrc: context.trackerSource, tv: context.trackerVersion });
    });
    const vitalRequest = await vital;

    for (const request of [landingRequest, namedRequest, vitalRequest, await vitalsBundle]) {
        expect(await request.headerValue("referer")).toBeNull();
        expect(request.postData() ?? "").not.toMatch(/private-click-id|private-referring-query|gclid/);
    }
    expect(requests).toHaveLength(3);
    expect(requests[0].payload).toMatchObject({ pc: true, u_med: "cpc", referrer: `${source.origin}${source.pathname}` });
    expect(requests[1].payload).toMatchObject({ n: "named_click", p: {}, r: `${source.origin}${source.pathname}` });
    expect(requests[1].payload).not.toHaveProperty("pc");
    expect(requests[2].payload).not.toHaveProperty("pc");
});

test("tracks middle-click outbound links without hijacking the current tab", async ({ page, baseURL, context }) => {
    await gotoTrackerFixture(page, baseURL);

    const requestPromise = waitForEventRequest(page);
    const newPagePromise = context.waitForEvent("page");

    await page.locator("#outbound-link").click({ button: "middle" });

    const [payload, newPage] = await Promise.all([requestPromise, newPagePromise]);
    await newPage.waitForURL(/external\.lvh\.me.*external-target\.html/);

    expect(payload.n).toBe("outbound_click");
    await expect(page).toHaveURL(/tracker-fixtures\/auto-events\.html/);

    await newPage.close();
});

test("tracks local downloads once and only downloads once", async ({ page, baseURL }) => {
    await gotoTrackerFixture(page, baseURL);

    let downloadCount = 0;
    page.on("download", () => {
        downloadCount += 1;
    });

    const requestPromise = waitForEventRequest(page);
    const downloadPromise = page.waitForEvent("download");

    await page.locator("#local-download-link").click();

    const [payload] = await Promise.all([requestPromise, downloadPromise]);
    await page.waitForTimeout(400);

    expect(downloadCount).toBe(1);
    expect(payload.n).toBe("file_download");
    expect(payload.p).toEqual({
        file_host: "lvh.me",
        file_path: "/tracker-fixtures/downloads/demo-report.csv",
        file_ext: "csv"
    });
});

test("prefers outbound_click over file_download for outbound downloads", async ({ page, baseURL }) => {
    const payloads = collectEventPayloads(page);

    await gotoTrackerFixture(page, baseURL);

    const requestPromise = waitForEventRequest(page);
    await page.locator("#outbound-download-link").click();

    const payload = await requestPromise;
    await page.waitForTimeout(400);

    expect(payload.n).toBe("outbound_click");
    expect(payloads).toHaveLength(1);
});

test("tracks form_submit for click-based submissions", async ({ page, baseURL }) => {
    await gotoTrackerFixture(page, baseURL);

    const requestPromise = waitForEventRequest(page);
    await Promise.all([page.waitForURL(/form-complete\.html\?source=click/), page.locator("#click-submit-button").click()]);

    const payload = await requestPromise;
    expect(payload.n).toBe("form_submit");
    expect(payload.p).toEqual({
        action_host: "lvh.me",
        action_path: "/tracker-fixtures/form-complete.html",
        method: "post",
        same_origin: true,
        form_id: "click-submit-form"
    });
});

test("tracks form_submit for enter-key submissions", async ({ page, baseURL }) => {
    await gotoTrackerFixture(page, baseURL);

    const requestPromise = waitForEventRequest(page);
    await page.locator("#enter-submit-input").fill("analytics");
    await page.locator("#enter-submit-input").press("Enter");

    const payload = await requestPromise;
    expect(payload.n).toBe("form_submit");
    expect(payload.p).toEqual({
        action_host: "lvh.me",
        action_path: "/tracker-fixtures/form-complete.html",
        method: "get",
        same_origin: true,
        form_id: "enter-submit-form"
    });
});

test("does not track outbound link clicks inside forms", async ({ page, baseURL, context }) => {
    const payloads = collectEventPayloads(page);

    await gotoTrackerFixture(page, baseURL);

    const newPagePromise = context.waitForEvent("page");
    await page.locator("#inside-form-link").click();

    const newPage = await newPagePromise;
    await newPage.waitForURL(/external\.lvh\.me.*external-target\.html/);
    await page.waitForTimeout(400);

    expect(payloads).toHaveLength(0);
    await newPage.close();
});

test("disabling outbound auto-tracking only suppresses outbound_click", async ({ page, baseURL, context }) => {
    const payloads = collectEventPayloads(page);

    await gotoTrackerFixture(page, baseURL, "disableOutbound=1&disableBeacon=1");

    const downloadPromise = page.waitForEvent("download");
    await page.locator("#local-download-link").click();
    await downloadPromise;
    await page.waitForTimeout(300);

    const newPagePromise = context.waitForEvent("page");
    await page.locator("#outbound-link").click({ button: "middle" });
    const newPage = await newPagePromise;
    await newPage.waitForURL(/external\.lvh\.me.*external-target\.html/);
    await page.waitForTimeout(400);

    expect(payloads.map((payload) => payload.n)).toEqual(["file_download"]);
    await newPage.close();
});

test("disabling download auto-tracking only suppresses file_download", async ({ page, baseURL }) => {
    const payloads = collectEventPayloads(page);

    await gotoTrackerFixture(page, baseURL, "disableDownload=1&disableBeacon=1");

    const requestPromise = waitForEventRequest(page);
    await Promise.all([page.waitForURL(/form-complete\.html\?source=click/), page.locator("#click-submit-button").click()]);
    await requestPromise;
    await page.waitForTimeout(300);

    expect(payloads.map((payload) => payload.n)).toEqual(["form_submit"]);
});

test("disabling form auto-tracking only suppresses form_submit", async ({ page, baseURL, context }) => {
    const payloads = collectEventPayloads(page);

    await gotoTrackerFixture(page, baseURL, "disableForm=1&disableBeacon=1");

    const newPagePromise = context.waitForEvent("page");
    await page.locator("#outbound-link").click({ button: "middle" });
    const newPage = await newPagePromise;
    await newPage.waitForURL(/external\.lvh\.me.*external-target\.html/);
    await page.waitForTimeout(300);
    await newPage.close();

    await gotoTrackerFixture(page, baseURL, "disableForm=1&disableBeacon=1");
    await Promise.all([page.waitForURL(/form-complete\.html\?source=click/), page.locator("#click-submit-button").click()]);
    await page.waitForTimeout(400);

    expect(payloads.map((payload) => payload.n)).toEqual(["outbound_click"]);
});

test("marks the first missing page and records only contact intent", async ({ page, baseURL }) => {
    const requests = collectTrackerRequests(page);
    const missingURL = new URL("/missing-page", trackerFixtureUrl(baseURL));
    await page.route(missingURL.href, (route) =>
        route.fulfill({
            status: 404,
            contentType: "text/html",
            body: `<!doctype html><html><head>
        <script async src="/hk.js" data-disable-beacon="true" data-disable-outbound-tracking="true" data-disable-download-tracking="true"
            data-enable-tel-clicks="true" data-enable-mailto-clicks="true"></script></head><body>
        <a id="telephone" href="TeL:+12025550123;ext=42"><span>Private contact</span></a>
        <a id="mail" href="MaiLto:private@example.test?cc=private&amp;subject=private&amp;body=private"><span>Private contact</span></a>
        </body></html>`
        })
    );
    await page.goto(missingURL.href);
    await expect.poll(() => requests.some((request) => request.payload.sc === 404)).toBe(true);
    await page.evaluate(() => {
        for (const type of ["click", "auxclick"]) document.addEventListener(type, (event) => event.preventDefault());
        history.pushState({}, "", "/valid");
    });
    await expect.poll(() => requests.some((request) => request.payload.path === "/valid" && request.payload.sc === undefined)).toBe(true);
    for (const [selector, type, name] of [
        ["#telephone span", "click", "tel_click"],
        ["#mail span", "auxclick", "mailto_click"]
    ]) {
        const response = waitForEventRequest(page);
        await page.locator(selector).dispatchEvent(type, { button: type === "click" ? 0 : 1 });
        const event = await response;
        expect(event.n).toBe(name);
        expect(event.p).toEqual({});
        expect(JSON.stringify(event)).not.toMatch(/private|12025550123|subject=|ext=42/i);
    }
});
