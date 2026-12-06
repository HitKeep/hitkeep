import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { SiteService } from '@features/sites/services/site.service';
import { TeamService } from '@services/team.service';

export const overviewDefaultGuard: CanActivateFn = () => {
    const router = inject(Router);
    const sites = inject(SiteService).sites();
    const teams = inject(TeamService);
    return router.parseUrl(sites.length > 1 || teams.hasMultipleTeams() ? '/overview' : '/dashboard');
};
