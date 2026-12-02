import { convertToParamMap } from '@angular/router';

import { signupClickQuery } from './signup-click';

describe('signupClickQuery', () => {
    it('preserves a single URL-safe click identifier up to 200 characters', () => {
        const click = 'aB9-._~'.padEnd(200, 'x');
        expect(signupClickQuery(convertToParamMap({ sc_click: click }))).toEqual({ sc_click: click });
    });

    it('omits invalid, absent, and ambiguous attribution', () => {
        expect(signupClickQuery(convertToParamMap({}))).toEqual({});
        for (const value of ['', ['first', 'second'], 'a'.repeat(201), 'a b', 'a/b', 'a\n', 'á']) {
            expect(signupClickQuery(convertToParamMap({ sc_click: value }))).toEqual({});
        }
    });
});
