import type { ParamMap } from '@angular/router';

export function signupClickQuery(params: ParamMap): { sc_click?: string } {
    const values = params.getAll('sc_click');
    const click = values[0];
    return values.length === 1 && click && click.length <= 200 && !/[^a-zA-Z0-9._~-]/.test(click) ? { sc_click: click } : {};
}
