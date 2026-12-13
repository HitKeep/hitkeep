const { test, expect } = require("playwright/test");
const { login } = require("./support/auth");
const de = require("../public/i18n/de.json");

const labels = de.integration.dataforseo;
const teamName = "InternationaleUnternehmensanalysenUndProduktentwicklung";

for (const width of [320, 1280]) {
    test(`DataForSEO settings fit a ${width}px viewport without a site`, async ({ page }) => {
        await page.setViewportSize({ width, height: 800 });
        await page.addInitScript((mode) => localStorage.setItem("hk_theme_mode", mode), width === 320 ? "dark" : "light");
        await page.route("**/api/user/bootstrap", async (route) => {
            const response = await route.fetch();
            const data = await response.json();
            data.preferences.default_locale = "de";
            data.sites = [];
            const team = data.teams.teams.find((item) => item.id === data.teams.active_team_id);
            Object.assign(team, { name: teamName, role: "admin" });
            Object.assign(data.permissions, { active_team_id: team.id, active_team_role: team.role, active_team_capabilities: ["team.manage_integrations"] });
            await route.fulfill({ response, json: data });
        });

        // Exercise presentation and keyboard validation only. No request reaches a provider.
        const methods = [];
        await page.route(/\/api\/user\/teams\/[^/]+\/integrations\/dataforseo(?:[/?]|$)/, async (route) => {
            const request = route.request();
            methods.push(request.method());
            if (request.method() !== "GET") return route.abort();
            const teamId = new URL(request.url()).pathname.split("/teams/")[1].split("/")[0];
            await route.fulfill({ json: { team_id: teamId, available: true, connected: true, revision: "00000000-0000-0000-0000-000000000001", last_checked_at: "2026-02-01T12:00:00Z" } });
        });

        await login(page, "/integration/dataforseo");
        const settings = page.locator("app-dataforseo-page");
        const action = (name) => settings.getByRole("button", { name, exact: true });
        await expect(settings).toContainText(teamName);
        await expect(settings).toContainText(labels.verified);
        await expectFits(settings);
        await action(labels.replace).click();
        await expect(settings.getByLabel(labels.login, { exact: true })).toHaveValue("");
        await expect(settings.getByLabel(labels.password, { exact: true })).toHaveValue("");
        await action(labels.test).press("Enter");
        await expect(settings).toContainText(labels.errors.login);
        await expect(settings).toContainText(labels.errors.password);
        await expectFits(settings);
        await action(de.common.actions.cancel).click();
        await action(labels.disconnect).click();
        await expect(settings).toContainText(labels.confirm.replace("{{team}}", teamName));
        await expectFits(settings);
        expect(methods).toEqual(["GET"]);
    });
}

async function expectFits(settings) {
    const clipped = await settings.locator("article, header, h2, p, button, input, label, fieldset, a, p-message").evaluateAll((nodes) =>
        nodes
            .filter((node) => {
                const box = node.getBoundingClientRect();
                return box.left < -1 || box.right > innerWidth + 1 || node.scrollWidth > node.clientWidth + 1 || (node.matches("button, input") && box.height < 40);
            })
            .map((node) => node.tagName)
    );
    expect(clipped).toEqual([]);
}
