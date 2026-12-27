import { SITE_CAPABILITIES } from '@core/access/capabilities';
import type { Site } from '@models/analytics.types';
import type { AccessService } from '@services/access.service';

export type SiteSettingsSection = 'general' | 'tracking' | 'filtering' | 'alerts' | 'retention' | 'access' | 'share' | 'danger-zone';

// The retention endpoint also checks the owning user, unlike domain renames.
export function canManageSiteRetention(site: Site | null, userID: string | undefined, access: AccessService): boolean {
    return !!site?.user_id && site.user_id === userID && access.canSite(site.id, SITE_CAPABILITIES.manageData);
}
