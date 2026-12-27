const { test, expect } = require("playwright/test");
const { login } = require("./support/auth");

// The shared <app-table> behaviors, exercised once on the admin users table.
test.describe("shared table", () => {
    test.beforeEach(async ({ page }) => {
        await login(page, "/admin/system");
        await page.evaluate(() =>
            Object.keys(localStorage)
                .filter((key) => key.startsWith("hitkeep.table."))
                .forEach((key) => localStorage.removeItem(key))
        );
        await page.reload({ waitUntil: "domcontentloaded" });
        await expect(usersTable(page).locator("tr.app-table__row").first()).toBeVisible();
    });

    test("filters by search, shows a chip, and clears it", async ({ page }) => {
        const table = usersTable(page);
        const email = (await table.locator("tr.app-table__row td").first().innerText()).trim();
        const term = email.split("@")[0];

        await table.getByTestId("table-search").fill(term);
        await expect(table.locator("app-filter-chip-row")).toContainText(`Search: ${term}`);
        await expect(table.locator("tr.app-table__row").first()).toContainText(term);

        await table.getByRole("button", { name: "Remove filter" }).click();
        await expect(table.locator("app-filter-chip-row")).toHaveCount(0);
        await expect(table.getByTestId("table-search")).toHaveValue("");
    });

    test("groups rows and keeps the grouping after reload", async ({ page }) => {
        const table = usersTable(page);
        await table.getByTestId("table-group-by").click();
        await page.getByRole("option", { name: "Role" }).click();
        await expect(table.locator("tr.app-table__group").first()).toBeVisible();

        await page.reload({ waitUntil: "domcontentloaded" });
        await expect(usersTable(page).locator("tr.app-table__group").first()).toBeVisible();
    });

    test("persists resized column widths across reloads", async ({ page }) => {
        const header = usersTable(page).locator("thead th").first();
        const before = (await header.boundingBox()).width;
        const resizer = header.locator(".p-datatable-column-resizer");
        const box = await resizer.boundingBox();
        await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
        await page.mouse.down();
        await page.mouse.move(box.x + 80, box.y + box.height / 2, { steps: 5 });
        await page.mouse.up();
        const resized = (await header.boundingBox()).width;
        expect(resized).toBeGreaterThan(before + 20);

        await page.reload({ waitUntil: "domcontentloaded" });
        const restored = usersTable(page).locator("thead th").first();
        await expect(usersTable(page).locator("tr.app-table__row").first()).toBeVisible();
        expect(Math.abs((await restored.boundingBox()).width - resized)).toBeLessThan(4);
    });

    test("exports the current view as CSV", async ({ page }) => {
        const download = page.waitForEvent("download");
        await usersTable(page).getByTestId("table-export").click();
        expect((await download).suggestedFilename()).toBe("users.csv");
    });

    test("keeps the actions column in view on a phone", async ({ page }) => {
        await page.setViewportSize({ width: 390, height: 844 });
        const actions = usersTable(page).locator("td.app-table__actions").first();
        await expect(actions).toBeVisible();
        await expect
            .poll(async () => {
                const box = await actions.boundingBox();
                return box ? box.x + box.width : Infinity;
            })
            .toBeLessThanOrEqual(390);
        await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    });
});

test("German team tables keep keyboard focus after confirmed removals on a phone and at 200% zoom", async ({ page }) => {
    const de = require("../public/i18n/de.json");
    const labels = de.teams.management;
    const member = (id, day, email) => ({ id, user_id: id, email, role: "member", added_at: `2026-01-0${day}T12:00:00Z` });
    const first = member("fixture-a", 3, "anna@gruppe.test");
    const middle = member("fixture-b", 2, "bert@gruppe.test");
    const last = member("fixture-c", 1, "clara@gruppe.test");
    const other = member("fixture-d", 4, "dana@andere.test");
    const members = [last, other, first, middle];
    const removals = [];
    const dialog = page.getByRole("alertdialog");

    await page.route("**/api/user/bootstrap", async (route) => {
        const response = await route.fetch();
        const bootstrap = await response.json();
        bootstrap.preferences.default_locale = "de";
        await route.fulfill({ response, json: bootstrap });
    });
    // Exercise the real popup and confirmation without changing the shared seed.
    await page.route("**/api/user/teams/**", async (route) => {
        const request = route.request();
        const path = new URL(request.url()).pathname;
        if (request.method() === "GET") {
            if (path.endsWith("/members")) return route.fulfill({ json: members });
            if (path.endsWith("/invites")) return route.fulfill({ json: [] });
            return route.continue();
        }
        const index = members.findIndex((row) => path.endsWith(`/members/${row.user_id}`));
        if (request.method() !== "DELETE" || index < 0) return route.abort();
        const [removed] = members.splice(index, 1);
        removals.push(removed.user_id);
        // Exercise both a response after dialog teardown and an immediate response.
        if (removed === middle) await dialog.waitFor({ state: "detached" });
        return route.fulfill({ json: { status: "ok" } });
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await login(page, "/admin/team/members");
    await expect(page.locator("html")).toHaveAttribute("lang", "de");

    const region = (name) => page.getByRole("region", { name, exact: true });
    const searchFor = (name) => region(name).getByRole("searchbox", { name: de.table.searchLabel.replace("{{table}}", name), exact: true });
    const table = region(labels.title);
    const search = searchFor(labels.title);
    const invites = searchFor(labels.pendingTitle);
    const trigger = (row) => table.getByRole("button", { name: de.table.rowActions.replace("{{table}}", labels.title).replace("{{row}}", row.email), exact: true });
    const rows = table.locator("tr[data-row-key]");
    const tabTo = async (target) => {
        await expect(target).toBeVisible();
        for (let step = 0; step < 30 && !(await target.evaluate((el) => el === document.activeElement)); step++) {
            await page.keyboard.press("Tab");
        }
        await expect(target).toBeFocused();
    };
    await expect(rows).toHaveCount(4);
    await expect(invites).toBeVisible();
    await expect(dialog).toHaveCount(0);
    const refresh = page.locator("app-team-members").getByRole("button", { name: de.common.actions.refresh, exact: true });
    await expect(refresh).toBeEnabled();
    await refresh.focus();
    await tabTo(search);
    await page.keyboard.type("gruppe.test");
    await expect(rows).toHaveCount(3);
    await expect(rows).toContainText([first.email, middle.email, last.email]);
    await tabTo(trigger(middle));

    const remove = async (row, destination) => {
        await expect(trigger(row)).toBeFocused();
        await expect(trigger(row)).toBeInViewport();
        await page.keyboard.press("Enter");
        const menu = page.getByRole("menu").filter({ has: page.getByRole("menuitem", { name: labels.removeAction }) });
        await expect(menu).toBeFocused();
        await page.keyboard.press("End");
        await page.keyboard.press("Enter");
        await expect(dialog).toHaveAccessibleName(labels.removeAction);
        await expect(dialog).toContainText(labels.confirmRemove.replace("{{email}}", row.email));
        await expect.poll(() => dialog.evaluate((el) => el.contains(document.activeElement))).toBe(true);
        await tabTo(dialog.getByRole("button", { name: labels.removeAction }));
        await page.keyboard.press("Enter");
        await expect(dialog).toHaveCount(0);
        await expect(trigger(row)).toHaveCount(0);
        await expect(destination).toBeFocused();
        await expect(search).toHaveValue("gruppe.test");
        await expect(trigger(other)).toHaveCount(0);
    };
    await remove(middle, trigger(last));
    await expect(rows).toHaveCount(2);
    await page.setViewportSize({ width: 1280, height: 960 });
    await page.evaluate(() => (document.documentElement.style.zoom = "2"));
    await trigger(last).scrollIntoViewIfNeeded();
    await remove(last, trigger(first));
    await remove(first, search);
    await expect(rows).toHaveCount(0);
    expect(removals).toEqual([middle.user_id, last.user_id, first.user_id]);
    await tabTo(invites);
});

function usersTable(page) {
    return page.getByTestId("admin-users-table");
}
