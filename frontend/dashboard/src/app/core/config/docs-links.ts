import { getBaseLanguage } from '@core/i18n/locale-utils';
import { DASHBOARD_LANG_LOCALES, DEFAULT_DASHBOARD_LANGUAGE } from '@core/i18n/supported-locales';

const DOCS_BASE = 'https://hitkeep.com';

/**
 * Public documentation URLs for the tracker install surfaces. Most other pages still
 * declare their own guide URL inline; move them here as they are touched.
 *
 * Note there is no `/guides/tracking/installation/` page: `/guides/installation/` is the
 * self-hosting guide and must not be linked as a tracker install guide.
 */
export const DOCS_LINKS = {
    importGa4: `${DOCS_BASE}/guides/data/import-ga4/`,
    importPlausible: `${DOCS_BASE}/guides/data/import-plausible/`,
    importSimpleAnalytics: `${DOCS_BASE}/guides/data/import-simple-analytics/`,
    trackerArchitecture: `${DOCS_BASE}/guides/tracking/tracker-architecture/`,
    npmPackage: `${DOCS_BASE}/guides/tracking/npm-package/`,
    serverSideTracking: `${DOCS_BASE}/guides/tracking/server-side-tracking/`,
    cloudflareWorker: `${DOCS_BASE}/guides/integrations/cloudflare-worker/`,
    wordpress: `${DOCS_BASE}/guides/integrations/wordpress/`,
    apiClients: `${DOCS_BASE}/guides/security/api-clients/`,
    mcp: `${DOCS_BASE}/guides/integrations/mcp/`,
    agentSkills: `${DOCS_BASE}/guides/integrations/hitkeep-agent-skills/`,
    aiModelConfiguration: `${DOCS_BASE}/guides/admin/ai-model-configuration/`
} as const;

export function localizedDocsUrl(guide: keyof typeof DOCS_LINKS, language: string): string {
    const url = DOCS_LINKS[guide];
    const lang = getBaseLanguage(language);
    if (lang === DEFAULT_DASHBOARD_LANGUAGE || !Object.hasOwn(DASHBOARD_LANG_LOCALES, lang)) return url;
    return url.replace(DOCS_BASE, `${DOCS_BASE}/${lang}`);
}

/** Public WordPress plugin directory listing for the first-party HitKeep plugin. */
export const WORDPRESS_PLUGIN_URL = 'https://wordpress.org/plugins/hitkeep/';

/** Public npm registry page for the browser SDK. */
export const NPM_PACKAGE_URL = 'https://www.npmjs.com/package/@hitkeep/tracker';

/** Package name of the browser SDK, as installed from npm. */
export const NPM_PACKAGE_NAME = '@hitkeep/tracker';

/** Canonical repository for official HitKeep analytics agent skills and plugins. */
export const AGENT_SKILLS_REPO_URL = 'https://github.com/HitKeep/skills';
