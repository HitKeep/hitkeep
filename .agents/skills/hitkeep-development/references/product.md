# Product and analytics features

Read this reference when shaping a product change or implementing an analytics capability across storage, API, dashboard, seed data, and documentation.

## Shape the change

Define before broad implementation:

1. The user problem and target user.
2. The primary workflow and decision the feature supports.
3. The minimum data required and its privacy impact.
4. Self-hosted and managed-cloud behavior.
5. Backend, API, dashboard, seed, docs, and migration impact.
6. Observable acceptance criteria and explicit non-goals.

For a localized fix, start at the failing behavior and stop when the existing workflow works. Consider MCP, exports, and end-to-end tests when a change affects their contracts or coverage.

## Implement an analytics feature

1. Start from the user question, not the chart type.
2. Prefer existing query and presentation models before changing schema.
3. Change only the layers required by the workflow. Keep affected contracts and permission checks consistent.
4. Reuse established KPI, series, metric-list, range, table, and filter primitives.
5. Provide loading, empty, error, and populated states; make filters reversible and comparison math unambiguous.
6. Extend seed data only if existing fixtures cannot demonstrate the behavior.
7. Update public docs for changed capabilities. Refresh screenshots when they would otherwise mislead readers.

Keep scope honest. Preserve the single-binary and privacy model, avoid vanity metrics, and prefer the smallest version that helps a user make a decision.

Use `$hitkeep-workspace` for the seeded/browser workflow and `$hitkeep-qa` for cross-stack validation.
