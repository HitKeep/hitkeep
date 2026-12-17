<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./frontend/dashboard/public/hitkeep-wordmark-white.png">
    <source media="(prefers-color-scheme: light)" srcset="./frontend/dashboard/public/hitkeep-wordmark-blue.png">
    <img src="./frontend/dashboard/public/hitkeep-wordmark-blue.png" alt="HitKeep" width="352">
  </picture>
</p>

<h1 align="center">AI native, sovereign, privacy-first web analytics in one binary.</h1>

<p align="center">
  100% open source under MIT, HitKeep unifies traffic, conversions, Search Console, and AI visibility with custom tracking domains, SSO, open exports, and no separate database, queue, or cache.
</p>

<p align="center">
  <a href="https://hitkeep.com/guides/installation/">Self-host</a> ·
  <a href="https://hitkeep.com/guides/introduction/">Documentation</a> ·
  <a href="https://hitkeep.com/cloud">Cloud</a> ·
  <a href="https://hitkeep.com">Website</a>
</p>

<p align="center">
  <a href="https://github.com/HitKeep/hitkeep/releases"><img alt="Latest release" src="https://img.shields.io/github/v/release/HitKeep/hitkeep?sort=semver"></a>
  <a href="https://github.com/HitKeep/hitkeep/actions/workflows/ci.yml"><img alt="Continuous integration status" src="https://github.com/HitKeep/hitkeep/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="./LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/HitKeep/hitkeep"></a>
  <a href="https://hub.docker.com/r/pascalebeier/hitkeep"><img alt="Docker pulls" src="https://img.shields.io/docker/pulls/pascalebeier/hitkeep?logo=docker&label=docker%20pulls"></a>
  <a href="https://www.bestpractices.dev/projects/11990"><img alt="OpenSSF Best Practices badge" src="https://www.bestpractices.dev/projects/11990/badge"></a>
</p>

![HitKeep dashboard showing traffic metrics, a 30-day comparison chart, and analytics navigation](./.github/assets/dashboard-overview.png)

To connect an analytics assistant, open **Connect your agent** in the dashboard and copy **Onboard your agent to HitKeep**. The prompt opens your instance’s public `/agent-setup/prompt.md` guide. Tracking settings include the selected site in the link.

## Why HitKeep

- **100% open source.** The complete product is MIT-licensed. Custom tracking domains and team SSO live in the same public codebase—not in a separate proprietary edition.
- **Full data sovereignty.** Self-host one Go binary with embedded DuckDB and NSQ, or export your data in open formats. Complete takeout, APIs, webhooks, share links, and permissions keep the data useful outside HitKeep.
- **AI-native analytics.** HitKeep treats AI as a first-class traffic channel: crawler fetches, AI-referred visits, and chatbot outcomes remain distinct. Ask AI uses cited aggregate evidence, read-only MCP gives approved assistants governed analytics access, and built-in coding-assistant prompts help configure tracking, events, goals, funnels, webhooks, and custom domains.
- **Privacy by default.** The browser tracker sets no analytics cookies, respects Do Not Track, and collects focused website analytics without building a cross-site identity.
- **Reporting that reaches the outcome.** Follow acquisition through pages, automatic and custom events, goals, funnels, ecommerce revenue, UTM and QR campaigns, Search Console, and Web Vitals.

Self-host the complete open-source product, or use [HitKeep Cloud](https://hitkeep.com/cloud) in a managed EU or US region when you do not want to operate it yourself.

HitKeep is web-focused. It favors aggregate traffic and conversion evidence over visitor profiles, session replay, mobile SDKs, or built-in experimentation. The result is a smaller collection boundary and operating surface without stopping at a basic pageview counter.

## Quick Start

On Apple silicon macOS or x86_64 Linux, install HitKeep with Homebrew:

```bash
brew install HitKeep/hitkeep/hitkeep
hitkeep --version
```

Follow the [Homebrew installation guide](https://hitkeep.com/guides/installation/homebrew/) to configure and start HitKeep. On Linux ARM64, use [Nix](#nix-and-nixos), the ARM64 binary or Docker.

For a production-oriented self-hosted setup, download the Docker Compose file and environment template:

```bash
mkdir hitkeep && cd hitkeep
curl -fsSLo compose.yml https://raw.githubusercontent.com/HitKeep/hitkeep/main/examples/compose.yml
curl -fsSLo .env https://raw.githubusercontent.com/HitKeep/hitkeep/main/examples/.env.example
```

Open `.env` and replace `paste-the-generated-value-here` with a long random value from your password manager. Then start HitKeep:

```bash
docker compose up -d
```

Open [http://localhost:8080](http://localhost:8080) and create the first account. Keep `.env` private and retain the same secret across restarts.

Before exposing an instance publicly, follow the [Docker Compose guide](https://hitkeep.com/guides/installation/docker-compose/) for HTTPS and trusted proxies, then review [backups](https://hitkeep.com/guides/data/backups-and-restore/) and the [configuration reference](https://hitkeep.com/reference/configuration/). For a native Linux service, download an AMD64 or ARM64 binary from [GitHub Releases](https://github.com/HitKeep/hitkeep/releases) and follow the [binary installation guide](https://hitkeep.com/guides/installation/binary/).

### Nix and NixOS

On x86_64 or ARM64 Linux with flakes enabled, run `nix run github:HitKeep/hitkeep -- --version` to check the self-hosted build. Run `nix build github:HitKeep/hitkeep` to build `./result/bin/hitkeep`.

For NixOS, add `inputs.hitkeep.url = "github:HitKeep/hitkeep";` to your flake and include this module in your system's `modules` list:

```nix
{
  imports = [ inputs.hitkeep.nixosModules.default ];
  services.hitkeep = {
    enable = true;
    publicUrl = "https://analytics.example.org";
    trustedProxies = [ "127.0.0.1/32" ];
    jwtSecretFile = "/run/secrets/hitkeep-jwt";
  };
}
```

Provide a persistent key generated with `openssl rand -hex 32` through your secret manager. Keep it outside the Nix store. The service listens on `127.0.0.1:8080` and stores data in `/var/lib/hitkeep`. It unpacks the [bundled DuckDB extensions](duckdbextensions/README.md) into a private tmpfs on each start, so the data filesystem can stay mounted `noexec`.

Set `services.hitkeep.port` to change the port. The example assumes a local HTTPS reverse proxy that sets the client IP header. Omit `trustedProxies` to trust no forwarding headers. See the [NixOS installation guide](https://hitkeep.com/guides/installation/#nix-and-nixos).

## Authentication

Native apps sign in through the system browser. Native Android passkeys are disabled until the operator configures the release app's signing certificate and verified domain association.

See the [security reference](https://hitkeep.com/reference/security/), [social sign-in setup](https://hitkeep.com/guides/security/social-sign-in/), and [native Android passkey setup](https://hitkeep.com/guides/security/two-factor-authentication/#native-android-passkeys-operator-setup).

## Track Your First Site

Create a site in the dashboard, then add the tracker to your pages:

```html
<script async src="https://analytics.example.com/hk.js"></script>
```

Pageviews and supported automatic interaction events—outbound clicks, file downloads, and form submissions—start flowing immediately. Prefer letting your coding agent wire up the snippet, `@hitkeep/tracker` npm package, WordPress plugin, or server-side ingest? Use **Copy coding assistant prompt** in **Site settings → Tracking** (and across Web Vitals, Ecommerce, AI Agents, Chatbots, Events, Goals, Funnels, Custom Domains, and Webhooks), or connect your assistant directly from the dashboard setup checklist when MCP is enabled. Use the [custom events guide](https://hitkeep.com/guides/tracking/custom-events/) for product-specific actions such as signups, purchases, or qualified leads.

## Explore HitKeep

Select metrics above the chart. Checkmarks let you overlay several metrics. Round controls switch between measures with different units. Use **Previous** beside a metric to add its earlier values as a dashed line.

Switch between **Area**, **Line** and **Bars** below the plot. On time charts, hover, tap or use the arrow keys to inspect a point. Open **Values** to drag through the dates and step through exact readings. Choose **Add note** where available to mark a change.

To zoom into a report, drag across at least two intervals or hold Shift and use the arrow keys, then press Enter. Escape cancels a selection. **Reset zoom** restores the original dates. On touch screens, use the date picker. Search Console Explore keeps its own Pacific dates. Dashboard links preserve the selected window, and scheduled links with calendar dates open at local day boundaries.

Press **Cmd+K** (macOS) or **Ctrl+K** to find a site across your teams, open a page or settings, apply a report date preset, switch theme, or open Ask AI when available. On public shares, the palette offers shared report pages, applicable date presets, and the theme switch.

**AI citations.** To check whether ChatGPT or Google AI Overviews cite your site, [connect your team’s own DataForSEO credentials](https://hitkeep.com/guides/integrations/dataforseo/). Each paid check requires confirmation. Site viewers can read up to 100 recent checks from the last 90 days through the API, MCP and Ask AI. Reading saved results does not trigger a DataForSEO charge. A check can incur a charge even when the provider returns no matching source.

[Create a DataForSEO account](https://hitkeep.com/go/dataforseo/). HitKeep may earn a commission if you sign up here and make a purchase.

<details>
<summary>See AI visibility, ecommerce, Search Console, Ask AI, and Assistants</summary>

### AI visibility

![HitKeep AI visibility report separating crawler fetches, AI referrals, and related activity](./.github/assets/analytics-ai-visibility.png)

### Ecommerce

![HitKeep ecommerce analytics showing revenue KPIs, trends, top products, and revenue sources](./.github/assets/analytics-ecommerce.png)

### Search Console

![HitKeep Search Console report showing clicks, impressions, click-through rate, position, and query trends](./.github/assets/analytics-search-console.png)

### Ask AI

![HitKeep Ask AI answer with completed analytics tools, cited evidence, a table, and a safe dashboard action](./.github/assets/feature-ask-ai-answer.png)

### Assistants

![HitKeep Assistants setup showing the MCP endpoint, connection guides, official skills install command, and starter prompt](./.github/assets/mcp.png)

</details>

## Documentation, Community, and Support

Find answers in the documentation, report reproducible bugs through GitHub Issues, and disclose vulnerabilities privately through the security policy.

<details>
<summary>Contributor quick path</summary>

Run `./hk setup`, then start seeded development with `./hk dev --seed` or use `./hk dev --detach`. Capture product proof with `./hk screenshot`; inspect `./hk catalog commands --output json` and `./hk catalog configuration --output json` instead of copying mutable workflow facts. Validate with `./hk qa pr`. The Compose stack and complete workflow live in [CONTRIBUTING.md](./CONTRIBUTING.md).

</details>

- **Operate:** [Installation](https://hitkeep.com/guides/installation/) · [Configuration](https://hitkeep.com/reference/configuration/) · [REST API](https://hitkeep.com/api/) · [Goals](https://hitkeep.com/guides/analytics/goals/) · [Funnels](https://hitkeep.com/guides/analytics/funnels/)
- **Evaluate:** [Comparison library](https://hitkeep.com/vs/) · [Compliance](https://hitkeep.com/compliance/overview/) · [Releases](https://github.com/HitKeep/hitkeep/releases) · [Changelog](./CHANGELOG.md)
- **Contribute:** [Contributor guide](./CONTRIBUTING.md) · [Security policy](./SECURITY.md) · [Issues](https://github.com/HitKeep/hitkeep/issues)
- **Support open source:** [Fund HitKeep on GitHub Sponsors](https://github.com/sponsors/PascaleBeier) or [make a one-time contribution](https://www.paypal.me/kreuztal).

## License

HitKeep is distributed under the [MIT License](./LICENSE).

### DuckDB extensions

HitKeep includes the DuckDB extensions required for S3 backups and XLSX exports.
It does not download extensions at startup. On first use, bundled files are
extracted into `HITKEEP_DATA_PATH/.duckdb/extensions`; this directory must be
writable by the process running HitKeep and reside on a mount without `noexec`.
The cache is disposable and can be
recreated without network access. No `HOME` override or separate extension
installation is needed for binary, Homebrew, or container deployments.

Contributor instructions for DuckDB upgrades are in
[the extension bundle documentation](duckdbextensions/README.md).
