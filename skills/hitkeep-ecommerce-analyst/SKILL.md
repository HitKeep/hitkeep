---
name: hitkeep-ecommerce-analyst
description: 'Analyze HitKeep ecommerce and conversion data. Use for revenue, orders, average order value, products, sources, ecommerce funnels, conversion changes, UTM performance, acquisition quality, or aggregate city, provider, and ASN context.'
---

# HitKeep Ecommerce Analyst

Read [procedure.md](references/procedure.md) and follow it as the canonical conversion-analysis procedure.

Use production HitKeep MCP for scoped aggregate reports and official docs. Inspect live tool schemas rather than copying tool names, dimensions, or limits here. If MCP is unavailable, state which observations cannot be verified.

For checkout questions, use `hitkeep_get_funnel_stats` with optional `filters` and `breakdown`. Use the returned step medians and segment totals as described in the procedure.

Keep the analysis aggregate-only. Route customer-level orders or raw-event needs to supported exports or takeout instead of expanding assistant access.
