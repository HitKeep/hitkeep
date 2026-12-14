import { dialogCancelButton, dialogDangerButton, dialogPrimaryButton, dialogWarnButton } from './dialog-actions';

describe('dialog action helpers', () => {
    it('keeps dialog actions from submitting a surrounding form', () => {
        for (const action of [dialogCancelButton, dialogPrimaryButton, dialogWarnButton, dialogDangerButton]) {
            expect(action('Continue').type).toBe('button');
        }
    });

    it('distinguishes warnings from destructive actions', () => {
        expect(dialogWarnButton('Disable 2FA').severity).toBe('warn');
        expect(dialogDangerButton('Delete').severity).toBe('danger');
    });
});
