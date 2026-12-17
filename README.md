<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./frontend/dashboard/public/hitkeep-wordmark-white.png">
    <source media="(prefers-color-scheme: light)" srcset="./frontend/dashboard/public/hitkeep-wordmark-blue.png">
    <img src="./frontend/dashboard/public/hitkeep-wordmark-blue.png" alt="HitKeep logo" width="340">
  </picture>
</p>

<h1 align="center">Open-source, privacy-first &amp; AI-native web analytics in one binary.</h1>

<p align="center">
  <strong>HitKeep</strong> is a 100% MIT-licensed web analytics platform compiled into a single Go binary with embedded DuckDB and in-process NSQ.<br>
  Measure website traffic, funnels, ecommerce, Google Search Console, AI crawler fetches, and AI citations—without cookies, PostgreSQL, ClickHouse, Redis, or Kafka.
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> ·
  <a href="https://hitkeep.com/guides/introduction/">Documentation</a> ·
  <a href="https://hitkeep.com/pricing/">Managed Cloud (EU / US)</a> ·
  <a href="https://hitkeep.com/api/">REST API</a> ·
  <a href="https://hitkeep.com/guides/integrations/mcp/">MCP &amp; AI Assistants</a> ·
  <a href="https://hitkeep.com/vs/">Comparisons</a>
</p>

<p align="center">
  <a href="https://github.com/HitKeep/hitkeep/releases"><img alt="Latest release" src="https://img.shields.io/github/v/release/HitKeep/hitkeep?sort=semver"></a>
  <a href="https://github.com/HitKeep/hitkeep/actions/workflows/ci.yml"><img alt="Continuous integration status" src="https://img.shields.io/github/actions/workflow/status/HitKeep/hitkeep/ci.yml?branch=main&label=CI"></a>
  <a href="./LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/HitKeep/hitkeep"></a>
  <a href="https://hub.docker.com/r/pascalebeier/hitkeep"><img alt="Docker pulls" src="https://img.shields.io/docker/pulls/pascalebeier/hitkeep?logo=docker&label=docker%20pulls"></a>
  <a href="https://www.bestpractices.dev/projects/11990"><img alt="OpenSSF Best Practices" src="https://www.bestpractices.dev/projects/11990/badge"></a>
</p>

![HitKeep dashboard showing traffic KPIs, a 30-day comparison chart, and analytics navigation](./.github/assets/dashboard-overview.png)

---

## Why Teams Choose HitKeep

- **100% MIT open source—no enterprise paywall.** Custom tracking domains, OIDC team SSO, multi-team workspaces, role-based access, and full data portability live in the same public MIT repository.
- **Single binary, zero external infrastructure.** One Go executable embeds the Angular dashboard, DuckDB analytics engine, and in-process NSQ queue. Back up to S3 or export your full DuckDB file, XLSX, Parquet, CSV, or `.hitkeep.zip` site archives whenever you want.
- **AI-native visibility from crawl to citation.** Keep AI crawler fetches (edge/server logs), AI-referred human visits (ChatGPT, Perplexity, Claude, Gemini), on-site chatbot funnels, and verified AI source citations (via DataForSEO) clearly separated and filterable.
- **Governed AI assistants via read-only MCP & Ask AI.** Connect Claude, ChatGPT, or Codex over OAuth 2.1 Streamable HTTP MCP, pair with the official [`HitKeep/skills`](https://github.com/HitKeep/skills) pack, or ask cited aggregate questions directly inside the dashboard.
- **Privacy by default.** Cookieless browser tracking (`hk.js`), Do Not Track support, no cross-site visitor profiles, and no session replay. Self-host anywhere or choose managed [HitKeep Cloud](https://hitkeep.com/pricing/) in **Frankfurt (EU)** or **Virginia (US)**.

---

## Feature Overview

| Capability | Included in HitKeep (MIT) |
| :--- | :--- |
| **Traffic & Acquisition** | Real-time & historical pageviews, sessions, bounce rate, foreground dwell time, 11 acquisition channels, entry journeys, UTM & QR campaigns, custom comparisons, chart zoom, annotations |
| **Conversions & Revenue** | Automatic events (outbound links, downloads, forms, `tel:`/`mailto:`), custom events, goals, multi-step funnels with step timing & 9 breakdowns, ecommerce revenue & top products |
| **AI Visibility & Citations** | Unified AI Agents report, edge/server AI crawler fetch ingest & citation-yield correlation, on-site AI chatbot analytics, and on-demand **Google AI Overviews & ChatGPT citation checks via DataForSEO** |
| **Search & Technical SEO** | Direct **Google Search Console** OAuth sync (Performance + Web/AI Explore overlays), Core Web Vitals (LCP, INP, CLS, FCP, TTFB), and 4xx/5xx Broken Links |
| **AI Assistants & Automation** | Read-only OAuth 2.1 **MCP server**, dashboard **Ask AI** with cited aggregate evidence, [`HitKeep/skills`](https://github.com/HitKeep/skills), copyable coding-assistant setup prompts, REST API, and webhooks |
| **Migration & Portability** | Direct **Google Analytics 4 OAuth import** (plus offline CLI snapshot), **Plausible** & **Simple Analytics** imports, full **DuckDB** takeout, XLSX/CSV/TSV/JSON/NDJSON/Parquet exports, `.hitkeep.zip` site migrations |
| **Security & Governance** | Passkeys (WebAuthn), TOTP 2FA, recovery codes, social sign-in (Google, GitHub, Microsoft, Apple), team OIDC SSO, scoped API clients, audit logs, and custom tracking domains |

---

## Quick Start

### Option 1: Docker Compose (recommended for self-hosting)

```bash
mkdir hitkeep && cd hitkeep
curl -fsSLo compose.yml https://raw.githubusercontent.com/HitKeep/hitkeep/main/examples/compose.yml
curl -fsSLo .env https://raw.githubusercontent.com/HitKeep/hitkeep/main/examples/.env.example
```

Edit `.env` and replace `paste-the-generated-value-here` with a strong random secret (at least 32 characters), then start HitKeep:

```bash
docker compose up -d
```

Open [http://localhost:8080](http://localhost:8080) to create your first account. Keep `.env` private and retain the same secret across restarts. Before exposing publicly, review the [Docker Compose guide](https://hitkeep.com/guides/installation/docker-compose/), [backups](https://hitkeep.com/guides/data/backups-and-restore/), and [configuration reference](https://hitkeep.com/reference/configuration/).

### Option 2: Homebrew (Apple silicon macOS & x86_64 Linux)

```bash
brew install HitKeep/hitkeep/hitkeep
hitkeep --version
```

Follow the [Homebrew guide](https://hitkeep.com/guides/installation/homebrew/) to configure and run HitKeep as a service. On Linux ARM64, use Docker or a native binary from [GitHub Releases](https://github.com/HitKeep/hitkeep/releases) ([binary guide](https://hitkeep.com/guides/installation/binary/)).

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

### Managed Cloud (EU or US)

Skip server maintenance with [HitKeep Cloud](https://hitkeep.com/pricing/)—same MIT foundation, free tier included, with explicit region choice in **Frankfurt (EU)** or **Virginia (US)**.

---

## Track Your First Site in 30 Seconds

Create a site in the dashboard and add one lightweight script tag:

```html
<script async src="https://analytics.example.com/hk.js"></script>
```

Pageviews and automatic events (outbound clicks, file downloads, form submissions) start flowing immediately without analytics cookies.

- **Prefer packages or edge proxies?** Install `@hitkeep/tracker` via npm, deploy `@hitkeep/cloudflare-worker` for hybrid browser + AI crawler tracking, install the WordPress plugin, or send hits via the [server-side tracking API](https://hitkeep.com/guides/tracking/server-side-tracking/).
- **Prefer letting your coding agent do it?** Open **Connect your agent** in the dashboard to copy **Onboard your agent to HitKeep** (pointing to `/agent-setup/prompt.md`), or use **Copy coding assistant prompt** inside **Site settings → Tracking**, **Goals**, **Funnels**, **Ecommerce**, **Web Vitals**, **AI Agents**, **Chatbots**, **Custom Domains**, and **Webhooks**.

---

## AI Citations, Cited Prompts & AI Search Volume with DataForSEO

Check how often **Google AI Overviews** and **ChatGPT** cite your domain, see the exact **AI prompts** citing your pages, and enrich **Google Search Console queries** with monthly **AI search volume**—right inside HitKeep:

1. Connect your team’s own DataForSEO API credentials in **Integration → DataForSEO** ([setup guide](https://hitkeep.com/guides/integrations/dataforseo/)).
2. Browse supported countries, languages, and platforms for free.
3. Review the exact target and estimated cost (`~USD 0.101` for citation counts, `~USD 0.11` for top cited prompts, `~USD 0.02 + $0.0002/query` for GSC AI search volume) before confirming any paid lookup—HitKeep never runs a paid check automatically.
4. Read saved snapshots, cited prompts, and AI keyword volumes locally for up to **90 days** across **Analytics → AI Agents**, **Search Console → Explore**, **Integration → DataForSEO**, the REST API, MCP (`hitkeep_get_dataforseo_citations`), and **Ask AI** without triggering another DataForSEO charge.

> **Need a DataForSEO account?** <a href="https://hitkeep.com/go/dataforseo/" target="_blank" rel="sponsored nofollow noopener noreferrer" referrerpolicy="no-referrer">Create a DataForSEO account</a> (pay-as-you-go, no monthly subscription). *Disclosure: HitKeep may earn a commission if you sign up through this partner link and make a purchase.*

![HitKeep DataForSEO integration showing a verified team connection, United States market and Google AI Overviews / ChatGPT selector, transparent cost preview, and recent saved citation checks](./.github/assets/integration-dataforseo.png)

---

## Product Tour

<details>
<summary><strong>Explore screenshots: AI Visibility, Search Console, Ecommerce, Ask AI, and MCP Assistants</strong></summary>

### AI Visibility & Crawler Fetch Correlation

![HitKeep AI visibility report separating crawler fetches, AI referrals, and related activity](./.github/assets/analytics-ai-visibility.png)

### Google Search Console Performance & Explore

![HitKeep Search Console report showing clicks, impressions, click-through rate, position, and query trends](./.github/assets/analytics-search-console.png)

### Ecommerce Analytics

![HitKeep ecommerce analytics showing revenue KPIs, trends, top products, and revenue sources](./.github/assets/analytics-ecommerce.png)

### Ask AI with Cited Evidence

![HitKeep Ask AI answer with completed analytics tools, cited evidence, a table, and a safe dashboard action](./.github/assets/feature-ask-ai-answer.png)

### MCP Assistants & Skills Setup

![HitKeep Assistants setup showing the MCP endpoint, connection guides, official skills install command, and starter prompt](./.github/assets/mcp.png)

</details>

### Interactive Exploration Shortcuts

- **Chart overlays & styles:** Toggle metrics above any chart, add **Previous** period dashed lines, switch between **Area**, **Line**, and **Bars**, inspect exact values with keyboard arrows or **Values**, and attach **Notes** to mark launches or incidents.
- **Drag-to-zoom:** Drag across two or more intervals (or use `Shift` + Arrow keys and `Enter`) to zoom into a spike; click **Reset zoom** to restore the original window.
- **Command palette:** Press `Cmd+K` (macOS) or `Ctrl+K` (Windows/Linux) to jump between teams, sites, reports, date presets, theme toggles, and Ask AI.

---

## Frequently Asked Questions

<details>
<summary><strong>Is HitKeep really 100% open source, or are SSO and custom domains paywalled?</strong></summary>

HitKeep is 100% MIT-licensed. Custom tracking domains, team OIDC SSO, multi-team workspaces, DataForSEO AI citations, Google Search Console sync, direct GA4 OAuth imports, read-only MCP, and full DuckDB/XLSX/Parquet takeouts are all included in the open-source codebase.

</details>

<details>
<summary><strong>Does HitKeep require PostgreSQL, ClickHouse, Redis, or Kafka?</strong></summary>

No. HitKeep runs as a single Go binary with an embedded Angular dashboard, embedded DuckDB storage, and an in-process NSQ queue. You can back up directly to S3-compatible storage and deploy with one container or one systemd service.

</details>

<details>
<summary><strong>How does HitKeep separate AI crawler fetches, AI referrals, and AI citations?</strong></summary>

- **AI crawler fetches** come from edge/server logs (e.g., Cloudflare Worker or CloudFront forwarder) and track non-JS bot requests (`GPTBot`, `ClaudeBot`, `PerplexityBot`, etc.) separately from human visits.
- **AI referrals** track human visitors arriving from ChatGPT, Perplexity, Claude, and other AI surfaces.
- **AI citations** use your optional team DataForSEO credentials to measure how often Google AI Overviews or ChatGPT cite your domain as a source in a specific country and language.

</details>

<details>
<summary><strong>Can I migrate historical analytics from GA4, Plausible, or Simple Analytics?</strong></summary>

Yes. Open **Integration → Import & Export → Import** to import historical traffic and breakdowns directly from **Google Analytics 4** via read-only Google OAuth (`analytics.readonly`) or an offline CLI snapshot, or upload exports from **Plausible** (`.zip`/`.csv`) and **Simple Analytics** (`.csv`). Overlap protection automatically skips days where HitKeep already recorded live traffic.

</details>

<details>
<summary><strong>How does HitKeep’s MCP server keep analytics access safe for AI assistants?</strong></summary>

HitKeep’s MCP route is optional, read-only, aggregate-only, and authenticated via scoped OAuth 2.1 access tokens or API-client bearer tokens bound to consented sites and live user permissions. It never accepts dashboard cookies and never exposes write actions, raw hit exports, or token management.

</details>

---

## Operator Notes

### Authentication & Native Apps

Native apps sign in through the system browser. Native Android passkeys remain disabled until the operator configures the release app’s signing certificate and verified domain association. See the [security reference](https://hitkeep.com/reference/security/), [social sign-in setup](https://hitkeep.com/guides/security/social-sign-in/), and [native Android passkey setup](https://hitkeep.com/guides/security/two-factor-authentication/#native-android-passkeys-operator-setup).

### Bundled DuckDB Extensions

HitKeep bundles the DuckDB extensions required for S3 backups and XLSX exports directly in the binary—no runtime downloads required. On first use, bundled files extract into `HITKEEP_DATA_PATH/.duckdb/extensions`; ensure this directory is writable by HitKeep and not mounted `noexec`. The cache is disposable and rebuilds offline. Contributor instructions for DuckDB upgrades live in [duckdbextensions/README.md](duckdbextensions/README.md).

---

## Documentation, Contributing & Support

- **Operate:** [Installation](https://hitkeep.com/guides/installation/) · [Configuration](https://hitkeep.com/reference/configuration/) · [REST API](https://hitkeep.com/api/) · [Goals](https://hitkeep.com/guides/analytics/goals/) · [Funnels](https://hitkeep.com/guides/analytics/funnels/) · [DataForSEO Integration](https://hitkeep.com/guides/integrations/dataforseo/)
- **Evaluate:** [Comparison Library](https://hitkeep.com/vs/) · [Compliance Overview](https://hitkeep.com/compliance/overview/) · [Releases](https://github.com/HitKeep/hitkeep/releases) · [Changelog](./CHANGELOG.md)
- **Contribute:** [Contributing Guide](./CONTRIBUTING.md) · [Security Policy](./SECURITY.md) · [GitHub Issues](https://github.com/HitKeep/hitkeep/issues)
- **Support Open Source:** [Sponsor HitKeep on GitHub](https://github.com/sponsors/PascaleBeier) · [One-Time Contribution via PayPal](https://www.paypal.me/kreuztal) · <a href="https://hitkeep.com/go/dataforseo/" target="_blank" rel="sponsored nofollow noopener noreferrer" referrerpolicy="no-referrer">Sign up for DataForSEO via our partner link</a> *(affiliate link — HitKeep may earn a commission on purchases; [integration guide](https://hitkeep.com/guides/integrations/dataforseo/))*

<details>
<summary>Contributor quick path</summary>

Run `./hk setup`, then start seeded local development with `./hk dev --seed` (or `./hk dev --detach`). Discover live commands and configuration contracts via `./hk catalog commands --output json` and `./hk catalog configuration --output json`, capture docs screenshots with `./hk screenshot`, and validate PR readiness with `./hk qa pr`. See [CONTRIBUTING.md](./CONTRIBUTING.md) for full details.

</details>

## License

HitKeep is open-source software licensed under the [MIT License](./LICENSE).
