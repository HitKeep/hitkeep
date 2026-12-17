import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { AuthCard } from '@components/auth-card/auth-card';
import { Brand } from '@components/brand/brand';
import { SocialProviderIcon } from '@core/components/social-provider-icon/social-provider-icon';

@Component({
    selector: 'app-account-deleted',
    imports: [RouterLink, TranslocoPipe, ButtonModule, AuthCard, Brand, SocialProviderIcon],
    templateUrl: './account-deleted.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AccountDeleted {
    protected readonly manualApple = inject(ActivatedRoute).snapshot.queryParamMap.get('manual_revocation') === 'apple';
}
