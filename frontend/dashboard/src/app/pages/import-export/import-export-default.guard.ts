import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { TeamService } from '@services/team.service';
import { AccessService } from '@services/access.service';
import { SiteService } from '@features/sites/services/site.service';

export const importExportDefaultGuard: CanActivateFn = () => {
    const router = inject(Router);
    const siteService = inject(SiteService);
    const access = inject(AccessService);
    const activeSite = siteService.activeSite();
    if (!activeSite && inject(TeamService).activeTeam()?.role === 'owner') {
        return router.parseUrl('/import-export/migration');
    }
    const defaultTab = activeSite && access.canManageImports(activeSite.id) ? 'import' : 'export';

    return router.parseUrl(`/import-export/${defaultTab}`);
};
