<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./frontend/dashboard/public/hitkeep-wordmark-white.png">
    <source media="(prefers-color-scheme: light)" srcset="./frontend/dashboard/public/hitkeep-wordmark-blue.png">
    <img src="./frontend/dashboard/public/hitkeep-wordmark-blue.png" alt="HitKeep logo" width="340">
  </picture>
</p>

<h1 align="center">HitKeep</h1>

<p align="center">
  Privacy-first web analytics in one Go binary. Measure visits, conversions, revenue and AI referrals with a cookieless tracker. HitKeep embeds the dashboard, DuckDB and its queue.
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

![HitKeep dashboard showing pageviews, visitors and session metrics over 28 days](./.github/assets/dashboard-overview.png)

[Find visits by source and landing page](https://hitkeep.com/videos/website-traffic/) in an 18-second demo with sample data.

## What you can measure

| Question | Where to look |
| --- | --- |
| Which channels bring customers? | Compare landing pages, campaigns and referrers with [goals](https://hitkeep.com/guides/analytics/goals/), [funnels](https://hitkeep.com/guides/analytics/funnels/) and ecommerce revenue. |
| Why did visits change? | Check traffic alerts, page speed, broken links and [Search Console](https://hitkeep.com/guides/integrations/google-search-console/) clicks and impressions. |
| How do AI tools find my site? | Compare [crawler requests from edge logs](https://hitkeep.com/guides/tracking/ai-fetch-ingest/) with visits from AI referrers. Add [citation checks](#ai-search-with-dataforseo) to see where answers mention your pages. |
| Can I query my data from an assistant? | Ask AI in the dashboard or connect an assistant to the optional [read-only MCP server](https://hitkeep.com/guides/integrations/mcp/) for aggregate reports. |

## Quick start

Self-host with the [MIT-licensed](./LICENSE) application or use [HitKeep Cloud](https://hitkeep.com/pricing/) in the EU or US. Self-hosted features include team workspaces, custom tracking domains, passkeys and OIDC single sign-on.

### Docker Compose

```bash
mkdir hitkeep && cd hitkeep
curl -fsSLo compose.yml https://raw.githubusercontent.com/HitKeep/hitkeep/main/examples/compose.yml
curl -fsSLo .env https://raw.githubusercontent.com/HitKeep/hitkeep/main/examples/.env.example
```

Generate a secret with `openssl rand -hex 32`. Replace `paste-the-generated-value-here` in `.env` with that value, set `HITKEEP_PUBLIC_URL` to the URL you will open and start HitKeep.

```bash
docker compose up -d
```

Open [http://localhost:8080](http://localhost:8080) to create your first account. Keep `.env` private and retain the same secret across restarts. Before exposing publicly, review the [Docker Compose guide](https://hitkeep.com/guides/installation/docker-compose/), [backups](https://hitkeep.com/guides/data/backups-and-restore/), and [configuration reference](https://hitkeep.com/reference/configuration/).

### Homebrew on Apple silicon Macs and Linux (x86_64 or ARM64)

```bash
brew install HitKeep/hitkeep/hitkeep
hitkeep --version
```

Follow the [Homebrew guide](https://hitkeep.com/guides/installation/homebrew/) to configure and run HitKeep as a service. Linux users can also download a native binary from [GitHub Releases](https://github.com/HitKeep/hitkeep/releases) ([binary guide](https://hitkeep.com/guides/installation/binary/)).

### Nix and NixOS

On x86_64 or ARM64 Linux with flakes enabled, run `nix run github:HitKeep/hitkeep -- --version` to check the self-hosted build. Run `nix build github:HitKeep/hitkeep` to build `./result/bin/hitkeep`.

For NixOS, add `inputs.hitkeep.url = "github:HitKeep/hitkeep";` to your flake. Include the following module in your system’s `modules` list.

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

Set `services.hitkeep.port` to change the port. The example assumes a local HTTPS reverse proxy that sets `X-Forwarded-For`. Omit `trustedProxies` to trust no forwarding headers. See the [NixOS installation guide](https://hitkeep.com/guides/installation/#nix-and-nixos).

### Reverse proxies and upgrades

HitKeep trusts no forwarding headers by default. Set `HITKEEP_TRUSTED_PROXIES` to the comma-separated CIDRs of your proxies, for example `127.0.0.1/32` for a local IPv4 proxy. Bare IPs are ignored. Without this setting, visitors behind a proxy share its rate limits and may share sessions. IP exclusions, location and audit records also use the proxy address.

At the edge, overwrite `X-Forwarded-For` with the verified client address or append the connecting peer. HitKeep reads it from right to left, skipping trusted proxies until it reaches an untrusted address. A missing or malformed boundary or a chain of trusted addresses falls back to the direct peer. Vendor IP and country headers are ignored. Country comes from local IP metadata. In a cluster, trust the ingress on each follower and the follower CIDRs on the leader.

Preserve `Host` and strip or overwrite `X-Forwarded-Host` and `X-Forwarded-Proto`. For explicitly trusted peers, one valid forwarded host takes precedence for custom tracking and MCP. Multiple or invalid values are rejected. The standard `Forwarded` header is ignored. Set `HITKEEP_PUBLIC_URL` to the public URL for passkeys.

**Upgrading with YAML?** Replace `trusted-proxies: "*"` with specific CIDRs or `trusted-proxies: ""`. An empty environment variable leaves the YAML value in place. The flag `--trusted-proxies=""` clears it. A wildcard (`*` or a family’s `/0`) logs a warning and lets any peer in that family supply a client IP. The rightmost address covered by a wildcard ends the walk. Wildcard peers cannot override the host or scheme.

## Connect a site

Add your site in HitKeep. Copy the script from **Site settings → Tracking** and replace the example host below with your HitKeep host.

```html
<script async src="https://analytics.example.com/hk.js"></script>
```

Visit the site and check the dashboard. You can also use the [npm tracker](https://hitkeep.com/guides/tracking/npm-package/), [Cloudflare Worker](https://github.com/HitKeep/hitkeep-cloudflare-worker) or [server-side API](https://hitkeep.com/guides/tracking/server-side-tracking/). **Connect your agent** provides setup instructions for a coding assistant.

[Import historical analytics](https://hitkeep.com/guides/migration/) from Plausible, Simple Analytics or Google Analytics 4. Direct GA4 imports use read-only Google access and skip days with native traffic. An offline GA4 views file stays in its own history report.

## AI search with Search Console and DataForSEO

[Search Console](https://hitkeep.com/guides/integrations/google-search-console/) shows how often your pages appear in Google AI Overviews and AI Mode. In **Explore**, switch to **Google AI** to see clicks and impressions already included in **Overall Web**. Both reports sync daily after the first Web import. These imports use Google’s read-only API and do not require DataForSEO.

1. Connect your team’s API credentials under **Integration → DataForSEO**. Choose a country, language and platform.
2. Review the domain and estimated cost, then confirm a paid citation or prompt check for Google AI Overviews or ChatGPT.
3. In **Search Console → Explore**, review the selected queries before requesting AI search volume estimates. These estimates apply to a market. Search Console clicks describe your own site.

DataForSEO bills your account for confirmed checks. You can read saved results in HitKeep, through the REST API or with an assistant without another DataForSEO charge. See [setup, pricing and retention](https://hitkeep.com/guides/integrations/dataforseo/).

<a href="https://hitkeep.com/go/dataforseo/" rel="sponsored nofollow noopener noreferrer" referrerpolicy="no-referrer">Create a DataForSEO account</a>. HitKeep may earn a commission on purchases through this link.

![DataForSEO market, platform and cost preview in HitKeep](./.github/assets/integration-dataforseo.png)

## Product tour

<details>
<summary>View example reports and assistant workflows</summary>

### AI visibility

![AI crawler fetches and visits from AI referrals](./.github/assets/analytics-ai-visibility.png)

![AI Agents traffic and crawler activity](./.github/assets/analytics-ai-agents-traffic.png)

### Google Search Console

![Search Console performance with clicks, impressions, click-through rate and position](./.github/assets/analytics-search-console.png)

### Ecommerce

![Revenue, products and traffic sources](./.github/assets/analytics-ecommerce.png)

### Ask AI and MCP

![An Ask AI answer with links to supporting reports](./.github/assets/feature-ask-ai-answer.png)

![HitKeep MCP setup for an analytics assistant](./.github/assets/mcp.png)

</details>

## Operator notes

Before upgrading to 2.22, [back up your data](https://hitkeep.com/guides/data/backups-and-restore/) and review these changes.

- **Webhook receivers** ([#260](https://github.com/HitKeep/hitkeep/issues/260)) now receive [event-specific snapshots](https://hitkeep.com/guides/integrations/webhooks/). Handle both versions during rollout. Retries keep their original body and API version.
- **Team SSO** ([#226](https://github.com/HitKeep/hitkeep/issues/226)) can be required after you [verify the provider and domain](https://hitkeep.com/guides/security/single-sign-on/). Members have seven days to switch.
- **Search Console** ([#261](https://github.com/HitKeep/hitkeep/issues/261)) has a [dedicated workspace](https://hitkeep.com/guides/integrations/google-search-console/). Use **Performance** for site trends, **Explore** for landing pages and **Connection** for property mapping and sync status.

Native apps sign in through the system browser. Native Android passkeys remain disabled until the operator configures the release app’s signing certificate and verified domain association. See the [security reference](https://hitkeep.com/reference/security/), [social sign-in setup](https://hitkeep.com/guides/security/social-sign-in/), and [native Android passkey setup](https://hitkeep.com/guides/security/two-factor-authentication/#native-android-passkeys-operator-setup).

HitKeep bundles the DuckDB extensions for S3 backups and XLSX exports. On first use, HitKeep extracts them into `HITKEEP_DATA_PATH/.duckdb/extensions`. Allow writes and execution there. The cache rebuilds offline. For upgrades, see [duckdbextensions/README.md](duckdbextensions/README.md).

## Contributing

Contributions written with AI agents are welcome. Review your changes and share what you tested. See [CONTRIBUTING.md](./CONTRIBUTING.md), [open issues](https://github.com/HitKeep/hitkeep/issues) and the [security policy](./SECURITY.md).

Run `./hk setup`, then `./hk dev --seed` to start the local Compose stack. Use `./hk dev --detach` to run it in the background. Capture screenshots with `./hk screenshot` and run `./hk qa pr` for CI parity.

Use `./hk catalog commands --output json` and `./hk catalog configuration --output json` to discover commands and configuration. [HitKeep/skills](https://github.com/HitKeep/skills) contains the analytics workflows available to assistants.

## Support and license

HitKeep is distributed under the [MIT License](./LICENSE). See [releases](https://github.com/HitKeep/hitkeep/releases) and the [changelog](./CHANGELOG.md). You can support development through [GitHub Sponsors](https://github.com/sponsors/PascaleBeier) or [PayPal](https://www.paypal.me/kreuztal).
