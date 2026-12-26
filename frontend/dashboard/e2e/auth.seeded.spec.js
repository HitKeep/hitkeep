const { test, expect } = require("playwright/test");
const { E2E_EMAIL, E2E_PASSWORD, expectAuthPage, login } = require("./support/auth");
const { inviteLinkFromMessage, startSmtpCapture } = require("./support/smtp");

test("protected routes redirect to login and return after authentication", async ({ page }) => {
    await page.goto("/events", { waitUntil: "domcontentloaded" });
    await expect(page).toHaveURL(/\/login\?returnUrl=%2Fevents/);
    await expectAuthPage(page, "Sign in");

    await page.locator('input[type="email"], input[name="email"]').first().fill(E2E_EMAIL);
    await page.locator('input[type="password"]').first().fill(E2E_PASSWORD);
    await page.locator('button[type="submit"]').first().click();

    await expect(page).toHaveURL(/\/events(?:\?.*)?$/);
    // The new local day can have no events yet, even though sign-in succeeded.
    const range = page.getByRole("button", { name: "28d", exact: true });
    await range.click();
    await expect(range).toHaveAttribute("aria-pressed", "true");
    const choices = page.getByRole("region", { name: "Event shortcuts" });
    const shortcut = choices.getByRole("button").first();
    await expect(shortcut).toBeVisible();
    const eventName = (await shortcut.innerText()).trim();
    await shortcut.press("Enter");
    await expect(page.locator("#event-name-select")).toBeFocused();
    await expect(page.locator("#event-name-select")).toContainText(eventName);
    await expect(page.getByRole("heading", { name: "Event activity" })).toBeVisible();
});

test("login shows an error for invalid credentials", async ({ page }) => {
    await page.goto("/login", { waitUntil: "domcontentloaded" });
    await page.locator('input[type="email"], input[name="email"]').first().fill(E2E_EMAIL);
    await page.locator('input[type="password"]').first().fill("definitely-wrong-password");
    await page.locator('button[type="submit"]').first().click();

    await expect(page).toHaveURL(/\/login/);
    await expect(page.getByRole("alert")).toContainText("Invalid email or password.");
});

test("signed-in users can sign out from the user menu", async ({ page }) => {
    await login(page, "/dashboard");
    await expect(page).toHaveURL(/\/dashboard(?:\?.*)?$/);

    await page.getByRole("button", { name: "Open user menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();

    await expect(page).toHaveURL(/\/login(?:\?.*)?$/);
    await expectAuthPage(page, "Sign in");
});

test("forgot password keeps the response generic for unknown accounts", async ({ page }) => {
    await page.goto("/forgot-password", { waitUntil: "domcontentloaded" });
    await expectAuthPage(page, "Reset password");

    await page.locator('input[type="email"]').first().fill("nobody@example.invalid");
    await page.locator('button[type="submit"]').first().click();

    await expect(page.getByRole("status")).toContainText("Check your inbox");
    await expect(page.getByText("If an account exists for nobody@example.invalid, we have sent a reset link.")).toBeVisible();
});

test("invite links open the invitation acceptance page for unauthenticated recipients", async ({ page }) => {
    await page.goto("/accept-invite?token=test-token", { waitUntil: "domcontentloaded" });

    await expect(page).toHaveURL(/\/accept-invite\?token=test-token/);
    await expectAuthPage(page, "Accept invitation");
});

// Each WebAuthn test must own its account. A new passkey enables MFA and
// would otherwise affect every other test that uses the seeded administrator.
async function acceptNewMemberInvite(page) {
    const smtp = await startSmtpCapture();
    try {
        await login(page, "/dashboard");
        const team = await teamByName(page, "Northwind Studio");
        const email = `placeholder-invite-${Date.now()}@example.test`;

        await inviteTeamMember(page, team.id, email, "member");
        const message = await smtp.waitForMessage((emailMessage) => emailMessage.includes(email));
        const link = inviteLinkFromMessage(message);
        expect(new URL(link).pathname).toBe("/accept-invite");

        await logoutViaApi(page);
        await page.goto(link, { waitUntil: "domcontentloaded" });
        await expectAuthPage(page, "Accept invitation");

        await page.locator('input[type="password"]').first().fill("newDemoPwd!1");
        await page.locator('button[type="submit"]').first().click();

        await expect(page).toHaveURL(/\/dashboard(?:\?.*)?$/);
        await expect(page.getByRole("button", { name: /Open user menu/ })).toBeVisible();
    } finally {
        await smtp.close();
    }
}

test("placeholder invite links set a password and sign the invitee in", async ({ page }) => {
    await acceptNewMemberInvite(page);
});

test("a verified passkey signs in directly and remembers only the opted-in session", async ({ page, context }) => {
    await acceptNewMemberInvite(page);
    const client = await context.newCDPSession(page);
    await client.send("WebAuthn.enable");
    await client.send("WebAuthn.addVirtualAuthenticator", {
        options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true }
    });
    await page.getByRole("button", { name: "Open user menu" }).click();
    await page.getByRole("menuitem", { name: "Settings" }).click();
    await expect(page).toHaveURL(/\/settings$/);
    await page.getByRole("tab", { name: "Security" }).click();
    await page.locator("#passkey-name").fill("Test authenticator");
    await page.getByRole("button", { name: /Add passkey/ }).click();
    await expect(page.getByText("Test authenticator", { exact: true })).toBeVisible();
    await logoutViaApi(page);

    await page.goto("/login?returnUrl=%2Fsettings");
    const remember = page.locator("#rememberMe");
    await expect(remember).not.toBeChecked();
    await remember.focus();
    await page.keyboard.press("Space");
    await expect(remember).toBeChecked();
    await page.getByRole("button", { name: "Sign in with passkey" }).click();
    await expect(page).toHaveURL(/\/settings$/);
    const session = await page.request.get("/api/auth/session");
    expect((await session.json()).remembered).toBe(true);

    // Simulate expiry of the short access cookie in this disposable context.
    await context.clearCookies({ name: "hk_token" });
    await page.reload();
    await expect(page.getByRole("tab", { name: "Security" })).toBeVisible();
    await page.getByRole("button", { name: "Open user menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await expectAuthPage(page, "Sign in");
    expect((await context.cookies()).some(({ name }) => name === "hk_remember_me")).toBe(false);
    await expect(remember).not.toBeChecked();
    await page.getByRole("button", { name: "Sign in with passkey" }).click();
    await expect(page.getByRole("button", { name: "Open user menu" })).toBeVisible();
    const shortSession = await page.request.get("/api/auth/session");
    expect((await shortSession.json()).remembered).toBeFalsy();
    await client.detach();
});

test("a keyboard account switch preserves an existing user's invitation through login", async ({ page }) => {
    const smtp = await startSmtpCapture();
    try {
        await login(page, "/dashboard");
        const team = await teamByName(page, "Northwind Studio");
        const email = "bob@devtools.co";

        await inviteTeamMember(page, team.id, email, "member");
        const message = await smtp.waitForMessage((emailMessage) => emailMessage.includes(email));
        const link = inviteLinkFromMessage(message);
        const url = new URL(link);
        expect(url.pathname).toBe("/login");
        const invitation = url.searchParams.get("returnUrl");
        expect(invitation?.startsWith("/accept-invite?token=")).toBe(true);

        await page.goto(invitation, { waitUntil: "domcontentloaded" });
        await expect(page.getByRole("button", { name: "Sign out to switch accounts" })).toBeFocused();
        await expect(page.locator("main")).not.toContainText(email);
        expect((await page.request.get("/api/auth/session")).ok()).toBe(true);
        await page.keyboard.press("Enter");
        await expect(page.getByRole("button", { name: "Sign in", exact: true })).toBeFocused();
        await page.keyboard.press("Enter");
        await expectAuthPage(page, "Sign in");

        await page.locator('input[type="email"], input[name="email"]').first().fill(email);
        await page.locator('input[type="password"]').first().fill("demoPwd!1");
        await page.locator('button[type="submit"]').first().click();

        await expect(page).toHaveURL(/\/dashboard(?:\?.*)?$/);
        await expect(page.getByRole("button", { name: /Open user menu/ })).toBeVisible();
    } finally {
        await smtp.close();
    }
});

test("invalid mfa email links bounce back to login with a clear error", async ({ page }) => {
    const response = await page.request.get("/api/auth/mfa/email-link/verify?token=not-a-valid-token", {
        maxRedirects: 0
    });
    expect(response.status()).toBe(303);
    expect(response.headers().location).toContain("/login?error=mfa_link_invalid");

    await page.goto("/login?error=mfa_link_invalid", {
        waitUntil: "domcontentloaded"
    });

    await expectAuthPage(page, "Sign in");
    await expect(page.getByRole("alert")).toContainText("This sign-in link is invalid or has expired.");
});

async function teamByName(page, name) {
    const response = await page.request.get("/api/user/teams");
    expect(response.ok()).toBeTruthy();
    const body = await response.json();
    const team = body.teams.find((candidate) => candidate.name === name);
    expect(team, `expected seeded team ${name}`).toBeTruthy();
    return team;
}

async function inviteTeamMember(page, teamId, email, role) {
    const response = await page.request.post(`/api/user/teams/${teamId}/members`, {
        headers: sameOriginHeaders(page),
        data: { email, role }
    });
    const responseBody = await response.text();
    expect(response.ok(), `team invitation failed with ${response.status()}`).toBeTruthy();
    const body = JSON.parse(responseBody);
    expect(body.is_invite).toBe(true);
    return body.invite;
}

async function logoutViaApi(page) {
    await page.request.post("/api/logout", {
        headers: sameOriginHeaders(page)
    });
}

function sameOriginHeaders(page) {
    const origin = new URL(page.url()).origin;
    return {
        Origin: origin,
        Referer: page.url()
    };
}
