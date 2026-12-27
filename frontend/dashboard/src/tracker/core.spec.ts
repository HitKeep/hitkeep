import { vi } from 'vitest';

import {
    bootstrapTracker,
    classifyFormSubmit,
    classifyLinkEvent,
    createTracker,
    hasExplicitTrackingTag,
    isTrackerBlocked,
    isTrackingOptedOut,
    readTrackerOptions,
    resolveTrackerUrl,
    resolveWebVitalsBundleUrl,
    sanitizeTrackedUrl,
    setTrackingOptOut
} from './core';
import type { HitKeepWindow, TrackerRuntimeConfig } from './core';
import { TRACKER_VERSION } from './version';

import { trackerHarness } from '../../testing/tracker';

type TrackerTestWindow = Window &
    typeof globalThis & {
        hk?: {
            event?: (name: string) => void;
            _webVitals?: {
                emit: (payload: Record<string, unknown>) => void;
            };
        };
    };

function okResponse(): Response {
    return new Response('', { status: 202 });
}

function flushPromises(): Promise<void> {
    return Promise.resolve().then(() => undefined);
}

function fetchMockOk() {
    return vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        void input;
        void init;
        return Promise.resolve(okResponse());
    });
}

function dispatchInteraction(harness: ReturnType<typeof trackerHarness>, target: Element, event: Event): boolean {
    const root = target.closest('form') ?? target;
    for (const listener of harness.documentListeners[event.type] ?? []) {
        root.addEventListener(event.type, listener, { capture: true, once: true });
    }
    let trackerPreventedDefault = false;
    target.addEventListener(
        event.type,
        (event) => {
            trackerPreventedDefault = event.defaultPrevented;
            event.preventDefault();
        },
        { once: true }
    );
    target.dispatchEvent(event);
    return trackerPreventedDefault;
}

function recordedEvents(harness: ReturnType<typeof trackerHarness>) {
    return Promise.all(harness.sendBeacon.mock.calls.filter(([url]) => String(url).endsWith('/ingest/event')).map(async ([, body]) => JSON.parse(await (body as Blob).text()) as { n: string; p: Record<string, unknown>; path: string }));
}

function visibility(harness: ReturnType<typeof trackerHarness>, state: string, at: number) {
    harness.setTime(at);
    harness.setVisibilityState(state);
    for (const listener of harness.documentListeners['visibilitychange'] ?? []) {
        listener(new Event('visibilitychange'));
    }
}

function pageLifecycle(harness: ReturnType<typeof trackerHarness>, type: 'pagehide' | 'pageshow', persisted: boolean, at: number) {
    harness.setTime(at);
    for (const listener of harness.windowListeners[type] ?? []) {
        listener(new PageTransitionEvent(type, { persisted }));
    }
}

function visibleSamples(harness: ReturnType<typeof trackerHarness>) {
    return harness.sendBeacon.mock.calls.filter(([url]) => String(url).endsWith('/ingest/visible-time')).map(([, body]) => JSON.parse(body as string));
}

describe('tracker core', () => {
    afterEach(() => {
        vi.unstubAllGlobals();
    });

    it('classifies outbound links with privacy-safe properties', () => {
        const link = document.createElement('a');
        link.href = 'https://external.example.com/docs/pricing?plan=pro#cta';

        const trackedEvent = classifyLinkEvent(link, new URL('https://app.example.com/pricing'));

        expect(trackedEvent).toEqual({
            name: 'outbound_click',
            properties: {
                target_host: 'external.example.com',
                target_path: '/docs/pricing',
                target_protocol: 'https'
            }
        });
    });

    it('classifies same-origin downloads and strips query strings', () => {
        const link = document.createElement('a');
        link.href = 'https://app.example.com/files/report.csv?token=abc#download';

        const trackedEvent = classifyLinkEvent(link, new URL('https://app.example.com/dashboard'));

        expect(trackedEvent).toEqual({
            name: 'file_download',
            properties: {
                file_host: 'app.example.com',
                file_path: '/files/report.csv',
                file_ext: 'csv'
            }
        });
    });

    it('prefers outbound tracking over download tracking for external files', () => {
        const link = document.createElement('a');
        link.href = 'https://cdn.example.net/files/report.pdf?token=abc';
        link.setAttribute('download', '');

        const trackedEvent = classifyLinkEvent(link, new URL('https://app.example.com/dashboard'));

        expect(trackedEvent?.name).toBe('outbound_click');
    });

    it('does not auto-track links inside forms', () => {
        const form = document.createElement('form');
        const link = document.createElement('a');
        link.href = 'https://external.example.com/docs';
        form.append(link);

        const trackedEvent = classifyLinkEvent(link, new URL('https://app.example.com/contact'));

        expect(trackedEvent).toBeNull();
    });

    it('extracts privacy-safe form submit properties', () => {
        const form = document.createElement('form');
        form.id = 'newsletter-form';
        form.method = 'POST';
        form.action = 'https://forms.example.com/submit?source=landing#done';

        const trackedEvent = classifyFormSubmit(form, new URL('https://app.example.com/blog/post'));

        expect(trackedEvent).toEqual({
            name: 'form_submit',
            properties: {
                action_host: 'forms.example.com',
                action_path: '/submit',
                method: 'post',
                same_origin: false,
                form_id: 'newsletter-form'
            }
        });
    });

    it('defaults form actions to the current page when action is missing', () => {
        const form = document.createElement('form');

        const trackedEvent = classifyFormSubmit(form, new URL('https://app.example.com/signup?step=2#account'));

        expect(trackedEvent).toEqual({
            name: 'form_submit',
            properties: {
                action_host: 'app.example.com',
                action_path: '/signup',
                method: 'get',
                same_origin: true
            }
        });
    });

    it('skips auto-tracking when an explicit tracking tag is present', () => {
        const wrapper = document.createElement('div');
        wrapper.setAttribute('data-hk-event', 'purchase_started');

        const link = document.createElement('a');
        link.href = 'https://external.example.com/docs';
        wrapper.append(link);

        const trackedEvent = classifyLinkEvent(link, new URL('https://app.example.com/docs'));

        expect(hasExplicitTrackingTag(link)).toBe(true);
        expect(trackedEvent).toBeNull();
    });

    it('leaves legacy markers available for manual tracking by default', async () => {
        const harness = trackerHarness();
        bootstrapTracker(harness.win);

        const link = document.createElement('a');
        link.href = 'https://external.example.com/';
        link.setAttribute('data-hk-event', 'clicked');
        dispatchInteraction(harness, link, new MouseEvent('click', { cancelable: true }));

        const form = document.createElement('form');
        form.setAttribute('data-hitkeep-event', 'submitted');
        dispatchInteraction(harness, form, new SubmitEvent('submit'));

        (harness.win as HitKeepWindow).hk?.event?.('clicked', { manual: true });
        expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: 'clicked', p: { manual: true } })]);
    });

    it('tracks the nearest marked click in dynamic content and leaves default navigation intact', async () => {
        const harness = trackerHarness();
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        bootstrapTracker(harness.win);

        const link = document.createElement('a');
        link.href = 'https://external.example.com/private?token=secret';
        link.setAttribute('data-hitkeep-event', 'link_click');
        const child = document.createElement('span');
        child.textContent = 'Private text';
        child.setAttribute('data-hk-event', 'Pricing-CTA_2');
        link.append(child);
        for (const event of [
            new MouseEvent('click', { bubbles: true, cancelable: true }),
            new MouseEvent('click', { bubbles: true, cancelable: true, ctrlKey: true }),
            new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }),
            new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 2 })
        ]) {
            expect(dispatchInteraction(harness, child, event)).toBe(false);
            // A marker on the clicked descendant also replaces link classification on its own.
            link.removeAttribute('data-hitkeep-event');
        }
        expect(await recordedEvents(harness)).toEqual(Array(3).fill(expect.objectContaining({ n: 'Pricing-CTA_2', p: {} })));
    });

    it('ignores malformed and oversized marker names without sending classified link metadata', async () => {
        const harness = trackerHarness();
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        bootstrapTracker(harness.win);

        const link = document.createElement('a');
        link.href = 'https://external.example.com/private';
        for (const name of ['', ' spaced ', 'person@example.com', 'line\nbreak', 'a'.repeat(65)]) {
            link.setAttribute('data-hk-event', name);
            dispatchInteraction(harness, link, new MouseEvent('click', { cancelable: true }));
        }
        const maxLengthName = 'a'.repeat(64);
        link.setAttribute('data-hk-event', maxLengthName);
        dispatchInteraction(harness, link, new MouseEvent('click', { cancelable: true }));

        expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: maxLengthName, p: {} })]);
    });

    it('records a native form interaction at submit and prefers the submitter marker', async () => {
        const harness = trackerHarness();
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        bootstrapTracker(harness.win);

        const form = document.createElement('form');
        form.id = 'private-form';
        form.action = 'https://forms.example.com/private';
        form.setAttribute('data-hitkeep-event', 'form_sent');
        const button = document.createElement('button');
        button.setAttribute('data-hk-event', 'button_sent');
        button.value = 'private value';
        const icon = document.createElement('span');
        button.append(icon);
        form.append(button);
        dispatchInteraction(harness, icon, new MouseEvent('click', { bubbles: true, cancelable: true }));
        expect(await recordedEvents(harness)).toEqual([]);

        dispatchInteraction(harness, form, new SubmitEvent('submit', { submitter: button }));
        dispatchInteraction(harness, form, new SubmitEvent('submit'));
        expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: 'button_sent', p: {} }), expect.objectContaining({ n: 'form_sent', p: {} })]);
    });

    it('defers clicks on labels and submit controls associated with a form by id', async () => {
        const harness = trackerHarness();
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        bootstrapTracker(harness.win);

        const fixture = document.createElement('div');
        fixture.innerHTML = `
            <form id="external-submitter-form" data-hk-event="form_sent"></form>
            <label for="external-submitter" data-hk-event="label_clicked">Send</label>
            <button id="external-submitter" form="external-submitter-form" data-hk-event="button_sent">Send</button>
        `;
        document.body.append(fixture);
        try {
            const form = fixture.querySelector('form')!;
            const label = fixture.querySelector('label')!;
            const button = fixture.querySelector('button')!;
            dispatchInteraction(harness, label, new MouseEvent('click', { cancelable: true }));
            dispatchInteraction(harness, button, new MouseEvent('click', { cancelable: true }));
            dispatchInteraction(harness, form, new SubmitEvent('submit', { submitter: button }));
        } finally {
            fixture.remove();
        }

        expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: 'button_sent', p: {} })]);
    });

    it('tracks label activation once and preserves the native checkbox action', async () => {
        const harness = trackerHarness();
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        bootstrapTracker(harness.win);

        const fixture = document.createElement('div');
        fixture.innerHTML = `
            <label data-hk-event="nested_checkbox"><input type="checkbox"><span>Nested</span></label>
            <label for="external-checkbox" data-hk-event="external_label">External</label>
            <input id="external-checkbox" type="checkbox">
            <label for="marked-checkbox" data-hk-event="second_label">Marked</label>
            <input id="marked-checkbox" type="checkbox" data-hk-event="external_control">
        `;
        for (const listener of harness.documentListeners['click'] ?? []) {
            fixture.addEventListener('click', listener, true);
        }
        document.body.append(fixture);
        try {
            fixture.querySelector('span')?.click();
            fixture.querySelector<HTMLLabelElement>('label[for="external-checkbox"]')?.click();
            fixture.querySelector<HTMLLabelElement>('label[for="marked-checkbox"]')?.click();
            expect(Array.from(fixture.querySelectorAll('input'), (input) => input.checked)).toEqual([true, true, true]);
        } finally {
            fixture.remove();
        }

        expect((await recordedEvents(harness)).map(({ n }) => n)).toEqual(['nested_checkbox', 'external_label', 'external_control']);
    });

    it('honors opt-out before replaying a declarative event queued during prerender', async () => {
        const harness = trackerHarness('/prerender');
        harness.setPrerendering(true);
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        harness.script.setAttribute('data-enable-paid-signals', 'true');
        bootstrapTracker(harness.win);

        const button = document.createElement('button');
        button.setAttribute('data-hk-event', 'named_click');
        dispatchInteraction(harness, button, new MouseEvent('click'));
        expect(harness.sendBeacon).not.toHaveBeenCalled();

        setTrackingOptOut(harness.win, true);
        harness.setPrerendering(false);
        harness.documentListeners['prerenderingchange']?.[0]?.(new Event('prerenderingchange'));
        dispatchInteraction(harness, button, new MouseEvent('click'));
        expect(harness.sendBeacon).not.toHaveBeenCalled();
        expect(await recordedEvents(harness)).toEqual([]);

        setTrackingOptOut(harness.win, false);
        dispatchInteraction(harness, button, new MouseEvent('click'));
        expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: 'named_click', p: {}, path: '/prerender' })]);
    });

    it('drops a queued declarative retry and pauses manual events until tracking is enabled again', async () => {
        const fetchMock = fetchMockOk();
        fetchMock.mockRejectedValueOnce(new Error('offline'));
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness();
        const handle = createTracker(harness.win, runtimeConfig({ disableBeacon: true, enableDeclarativeEvents: true, capturePageviews: false }));

        try {
            const button = document.createElement('button');
            button.setAttribute('data-hk-event', 'named_click');
            dispatchInteraction(harness, button, new MouseEvent('click'));
            await flushPromises();
            expect(fetchMock).toHaveBeenCalledTimes(1);

            setTrackingOptOut(harness.win, true);
            harness.windowListeners['pagehide']?.[0]?.(new Event('pagehide'));
            expect(fetchMock).toHaveBeenCalledTimes(1);

            handle?.track('manual_event');
            expect(fetchMock).toHaveBeenCalledTimes(1);
            setTrackingOptOut(harness.win, false);
            handle?.track('new_event');
            expect(fetchMock).toHaveBeenCalledTimes(2);
        } finally {
            handle?.cleanup();
        }
    });

    it('stops public events, automatic clicks and Web Vitals on a live opt-out without extending the session', async () => {
        const harness = trackerHarness('/cart');
        const handle = createTracker(harness.win, runtimeConfig({ enableWebVitals: true }));
        const hk = harness.win.hk!;
        const link = document.createElement('a');
        link.href = 'https://outside.example/';
        harness.sessionStorage.setItem.mockClear();

        setTrackingOptOut(harness.win, true);
        hk.event!('add_to_cart');
        dispatchInteraction(harness, link, new MouseEvent('click', { cancelable: true }));
        hk._webVitals!.emit({ n: 'LCP', v: 100, p: '/cart', sid: 'session', pid: 'page', tsrc: 'hk.js', tv: 'test' });
        expect(harness.sessionStorage.setItem).not.toHaveBeenCalled();
        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);

        setTrackingOptOut(harness.win, false);
        hk.event!('checkout');
        expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: 'checkout' })]);
        handle?.cleanup();
    });

    it.each(['capture', 'activation'])('drops prerender events and Web Vitals when opted out at %s', (stage) => {
        const harness = trackerHarness();
        harness.setPrerendering(true);
        const handle = createTracker(harness.win, runtimeConfig({ enableWebVitals: true, capturePageviews: false }));
        setTrackingOptOut(harness.win, stage === 'capture');
        handle?.track('queued_event');
        harness.win.hk!._webVitals!.emit({ n: 'LCP', v: 100, p: '/', sid: 'session', pid: 'page', tsrc: 'hk.js', tv: 'test' });
        setTrackingOptOut(harness.win, stage === 'activation');
        harness.setPrerendering(false);
        harness.documentListeners['prerenderingchange']?.[0]?.(new Event('prerenderingchange'));
        expect(harness.sendBeacon).not.toHaveBeenCalled();
        handle?.cleanup();
    });

    it('discards a prerendered page and events across opt-out before activation', async () => {
        const harness = trackerHarness();
        harness.setPrerendering(true);
        const handle = createTracker(harness.win, runtimeConfig());
        handle?.track('before');
        setTrackingOptOut(harness.win, true);
        setTrackingOptOut(harness.win, false);
        handle?.track('resumed');
        harness.setPrerendering(false);
        harness.documentListeners['prerenderingchange']?.[0]?.(new Event('prerenderingchange'));

        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
        expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: 'resumed' })]);
        handle?.cleanup();
    });

    it('does not buffer opt-out activity behind a session handshake', async () => {
        const harness = trackerHarness();
        harness.win.BroadcastChannel = BroadcastChannel;
        const handle = createTracker(harness.win, runtimeConfig({ capturePageviews: false }));
        try {
            handle?.track('before');
            setTrackingOptOut(harness.win, true);
            handle?.track('blocked');
            setTrackingOptOut(harness.win, false);
            handle?.track('allowed');
            pageLifecycle(harness, 'pagehide', false, 50);
            expect(await recordedEvents(harness)).toEqual([expect.objectContaining({ n: 'allowed' })]);
        } finally {
            handle?.cleanup();
        }
    });

    it.each(['failure', 'flush'])('drops ordinary view and event retries when opted out at %s', async (stage) => {
        const fetchMock = fetchMockOk().mockRejectedValue(new Error('offline'));
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness();
        const handle = createTracker(harness.win, runtimeConfig({ disableBeacon: true }));
        try {
            handle?.track('add_to_cart');
            expect(fetchMock).toHaveBeenCalledTimes(2);
            if (stage === 'failure') setTrackingOptOut(harness.win, true);
            await flushPromises();
            setTrackingOptOut(harness.win, stage === 'flush');
            pageLifecycle(harness, 'pagehide', false, 50);
            expect(fetchMock).toHaveBeenCalledTimes(2);
        } finally {
            handle?.cleanup();
        }
    });

    it.each(['DNT', 'bot', 'WebDriver', 'opt-out'])('keeps paid pageviews and declarative events inactive when blocked by %s', (reason) => {
        const harness = trackerHarness();
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        harness.script.setAttribute('data-enable-paid-signals', 'true');
        if (reason === 'DNT') {
            Object.defineProperty(harness.win.navigator, 'doNotTrack', { value: '1' });
        } else if (reason === 'bot') {
            Object.defineProperty(harness.win.navigator, 'userAgent', { value: 'Googlebot' });
        } else if (reason === 'WebDriver') {
            Object.defineProperty(harness.win.navigator, 'webdriver', { value: true });
        } else {
            setTrackingOptOut(harness.win, true);
        }
        bootstrapTracker(harness.win);

        const button = document.createElement('button');
        button.setAttribute('data-hk-event', 'named_click');
        dispatchInteraction(harness, button, new MouseEvent('click'));
        expect(harness.sendBeacon).not.toHaveBeenCalled();
    });

    it('reads auto-tracking opt-out flags from the snippet element', () => {
        const script = document.createElement('script');
        script.setAttribute('data-collect-dnt', 'true');
        script.setAttribute('data-disable-beacon', 'true');
        script.setAttribute('data-disable-spa-tracking', 'true');
        script.setAttribute('data-disable-outbound-tracking', 'true');
        script.setAttribute('data-disable-download-tracking', 'true');
        script.setAttribute('data-disable-form-tracking', 'true');
        script.setAttribute('data-enable-declarative-events', 'true');
        script.setAttribute('data-enable-paid-signals', 'true');
        script.setAttribute('data-enable-web-vitals', 'true');

        script.setAttribute('data-disable-visible-time', 'true');
        expect(readTrackerOptions(script)).toEqual({
            collectDnt: true,
            disableBeacon: true,
            disableSpaTracking: true,
            disableOutboundTracking: true,
            telClicks: false,
            mailtoClicks: false,
            disableDownloadTracking: true,
            disableFormTracking: true,
            enableDeclarativeEvents: true,
            enablePaidSignals: true,
            enableWebVitals: true,
            enableVisibleTime: false,
            trackerSource: 'hk.js',
            trackerVersion: TRACKER_VERSION
        });
    });

    it('resolves tracker-owned URLs from the tracker script directory', () => {
        expect(resolveTrackerUrl(new URL('https://analytics.example.com/hk.js'), 'ingest')).toBe('https://analytics.example.com/ingest');
        expect(resolveTrackerUrl(new URL('https://www.example.net/hitkeep/hk.js'), 'ingest/event')).toBe('https://www.example.net/hitkeep/ingest/event');
        expect(resolveTrackerUrl(new URL('https://www.example.net/tools/hitkeep/hk.js'), 'ingest/event')).toBe('https://www.example.net/tools/hitkeep/ingest/event');
        expect(resolveTrackerUrl(new URL('https://www.example.net/hitkeep/assets/hk.js'), 'ingest/web-vitals')).toBe('https://www.example.net/hitkeep/assets/ingest/web-vitals');
    });

    it('resolves the Web Vitals bundle beside the tracker script', () => {
        expect(resolveWebVitalsBundleUrl(new URL('https://analytics.example.com/hk.js'), 'hk-vitals.js')).toBe('https://analytics.example.com/hk-vitals.js');
        expect(resolveWebVitalsBundleUrl(new URL('https://analytics.example.com/assets/hk.js'), 'hk-vitals.js')).toBe('https://analytics.example.com/assets/hk-vitals.js');
        expect(resolveWebVitalsBundleUrl(new URL('https://www.example.net/hitkeep/hk.js'), 'hk-vitals.js')).toBe('https://www.example.net/hitkeep/hk-vitals.js');
    });

    it('reports the running snippet version on pageviews, events and the Web Vitals context', async () => {
        const harness = trackerHarness('/signup', 'https://stats.example.com/hitkeep/hk.js?v=cache-key');
        harness.script.setAttribute('data-enable-web-vitals', 'true');
        bootstrapTracker(harness.win);
        harness.win.hk?.event?.('signup');
        expect(harness.sendBeacon).toHaveBeenCalledTimes(2);
        for (const [, body] of harness.sendBeacon.mock.calls) {
            expect(JSON.parse(await (body as Blob).text())).toMatchObject({ tsrc: 'hk.js', tv: TRACKER_VERSION });
        }
        expect(harness.win.hk?._webVitals?.trackerVersion).toBe(TRACKER_VERSION);
    });

    it('does not claim the snippet version for an integration or override an explicit blank', () => {
        const script = document.createElement('script');
        script.setAttribute('data-hitkeep-source', 'wordpress');
        expect(readTrackerOptions(script).trackerVersion).toBe('');
        script.removeAttribute('data-hitkeep-source');
        script.setAttribute('data-hitkeep-version', '');
        expect(readTrackerOptions(script).trackerVersion).toBe('');
    });

    it('reads tracker source and version metadata from the snippet element', () => {
        const script = document.createElement('script');
        script.setAttribute('data-hitkeep-source', 'wordpress');
        script.setAttribute('data-hitkeep-version', '2.3.0');

        expect(readTrackerOptions(script).trackerSource).toBe('wordpress');
        expect(readTrackerOptions(script).trackerVersion).toBe('2.3.0');
    });

    it('ignores unsupported link protocols', () => {
        const link = document.createElement('a');
        link.href = 'mailto:hello@example.com';

        expect(classifyLinkEvent(link, new URL('https://app.example.com'))).toBeNull();
        expect(sanitizeTrackedUrl('javascript:void(0)', 'https://app.example.com')).toBeNull();
    });

    it('falls back to keepalive fetch when sendBeacon cannot queue the hit', () => {
        const fetchMock = fetchMockOk();
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness();
        harness.sendBeacon.mockReturnValue(false);

        bootstrapTracker(harness.win);

        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
        expect(fetchMock).toHaveBeenCalledTimes(1);
        expect(fetchMock.mock.calls[0]?.[0]).toBe('https://analytics.example.com/ingest');
        const fetchInit = fetchMock.mock.calls[0]?.[1];
        expect(fetchInit?.keepalive).toBe(true);
        expect(fetchInit?.credentials).toBe('omit');
        expect(fetchInit?.referrerPolicy).toBe('no-referrer');
    });

    it('does not load the Web Vitals bundle unless the snippet opts in', () => {
        const harness = trackerHarness('/signup');

        bootstrapTracker(harness.win);

        expect(harness.fakeDocument.head.appendChild).not.toHaveBeenCalled();
        expect(harness.appendedScripts.length).toBe(0);
    });

    it('loads the same-origin Web Vitals bundle when the snippet opts in', () => {
        const harness = trackerHarness('/signup');
        harness.script.setAttribute('data-enable-web-vitals', 'true');

        bootstrapTracker(harness.win);

        expect(harness.appendedScripts.length).toBe(1);
        expect(harness.appendedScripts[0]?.src).toBe('https://analytics.example.com/hk-vitals.js');
        expect(harness.appendedScripts[0]?.async).toBe(true);
        expect(harness.appendedScripts[0]?.referrerPolicy).toBe('no-referrer');
    });

    it('posts tracker requests under the script subdirectory', () => {
        const harness = trackerHarness('/signup', 'https://www.example.net/hitkeep/hk.js');
        harness.script.setAttribute('data-enable-web-vitals', 'true');

        bootstrapTracker(harness.win);
        const win = harness.win as TrackerTestWindow;
        win.hk?.event?.('signup_clicked');
        win.hk?._webVitals?.emit({
            n: 'LCP',
            v: 1200,
            p: '/signup',
            sid: 'session-id',
            pid: 'page-id',
            tsrc: 'hk.js',
            tv: ''
        });

        expect(harness.sendBeacon.mock.calls.map(([url]) => url)).toEqual(['https://www.example.net/hitkeep/ingest', 'https://www.example.net/hitkeep/ingest/event', 'https://www.example.net/hitkeep/ingest/web-vitals']);
        expect(harness.appendedScripts[0]?.src).toBe('https://www.example.net/hitkeep/hk-vitals.js');
    });

    it('adds transient path and user-agent context to browser events', async () => {
        const harness = trackerHarness('/signup');

        bootstrapTracker(harness.win);
        const win = harness.win as TrackerTestWindow;
        win.hk?.event?.('signup_clicked');

        const eventBody = harness.sendBeacon.mock.calls[1]?.[1] as unknown as Blob;
        const payload = JSON.parse(await eventBody.text()) as Record<string, unknown>;
        expect(payload['path']).toBe('/signup');
        expect(payload['ua']).toBe('Mozilla/5.0');
        expect(payload['r']).toBe('https://referrer.example.com/article');
    });

    it('uses keepalive fetch without Referer on a query-bearing page and resumes Beacon after navigation', () => {
        const fetchMock = fetchMockOk();
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness('/signup?gclid=private&plan=pro#fragment', 'https://app.example.com/hk.js');
        harness.script.setAttribute('data-enable-paid-signals', 'true');
        harness.script.setAttribute('data-enable-declarative-events', 'true');
        harness.script.setAttribute('data-enable-web-vitals', 'true');
        harness.script.setAttribute('data-disable-visible-time', 'true');
        bootstrapTracker(harness.win);

        const button = document.createElement('button');
        button.setAttribute('data-hk-event', 'named_click');
        dispatchInteraction(harness, button, new MouseEvent('click'));
        const vitals = (harness.win as HitKeepWindow).hk?._webVitals;
        vitals?.emit({ n: 'LCP', v: 100, p: vitals.getPath(), sid: vitals.sessionId, pid: vitals.pageId(), tsrc: vitals.trackerSource, tv: vitals.trackerVersion });

        expect(harness.sendBeacon).not.toHaveBeenCalled();
        expect(fetchMock.mock.calls.map(([url]) => url)).toEqual(['https://app.example.com/ingest', 'https://app.example.com/ingest/event', 'https://app.example.com/ingest/web-vitals']);
        const payloads = fetchMock.mock.calls.map(([, init]) => {
            expect(init).toMatchObject({ keepalive: true, referrerPolicy: 'no-referrer' });
            expect(init?.body).not.toMatch(/private|plan=|secret=|fragment/);
            return JSON.parse(String(init?.body)) as Record<string, unknown>;
        });
        expect(payloads[0]).toMatchObject({ pc: true, path: '/signup', referrer: 'https://referrer.example.com/article' });
        expect(payloads[1]).toMatchObject({ n: 'named_click', p: {}, path: '/signup', r: 'https://referrer.example.com/article' });
        expect(payloads[1]).not.toHaveProperty('pc');
        expect(payloads[2]).toMatchObject({ p: '/signup' });
        expect(payloads[2]).not.toHaveProperty('pc');

        harness.history.pushState({}, '', '/next');
        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
        expect(fetchMock).toHaveBeenCalledTimes(3);
    });

    it.each([
        ['?gclid=google', true, true],
        ['?msclkid=bing', true, true],
        ['?gclid=&gclid=second&msclkid=', true, true],
        ['?gclid=&gclid&msclkid=&msclkid', true, false],
        ['?GCLID=upper&Msclkid=mixed&gclid_extra=other&fbclid=other', true, false],
        ['?gclid=google&msclkid=bing', false, undefined]
    ])('sets pc for %s only when paid signal capture is enabled', (query, enabled, expected) => {
        const fetchMock = fetchMockOk();
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness(`/signup${query}`);
        if (enabled) {
            harness.script.setAttribute('data-enable-paid-signals', 'true');
        }
        bootstrapTracker(harness.win);

        expect(fetchMock).toHaveBeenCalledTimes(1);
        const payload = JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body)) as Record<string, unknown>;
        if (expected === undefined) {
            expect(payload).not.toHaveProperty('pc');
        } else {
            expect(payload['pc']).toBe(expected);
        }
        expect(String(fetchMock.mock.calls[0]?.[1]?.body)).not.toMatch(/gclid|msclkid|fbclid|google|bing|second|upper|mixed/i);
    });

    it('does not send paid-enabled pageviews or retry queued ones after opt-out', async () => {
        const fetchMock = fetchMockOk();
        fetchMock.mockRejectedValueOnce(new Error('offline'));
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness('/signup?gclid=private');
        const handle = createTracker(harness.win, runtimeConfig({ enablePaidSignals: true }));

        try {
            await flushPromises();
            expect(fetchMock).toHaveBeenCalledTimes(1);

            setTrackingOptOut(harness.win, true);
            harness.windowListeners['pagehide']?.[0]?.(new Event('pagehide'));
            harness.history.pushState({}, '', '/next');
            expect(fetchMock).toHaveBeenCalledTimes(1);
            expect(harness.sendBeacon).not.toHaveBeenCalled();
        } finally {
            handle?.cleanup();
        }
    });

    it.each([400, 401, 403, 404, 413, 422, 408, 429, 500, 503])('bounds retries for HTTP %i', async (status) => {
        vi.useFakeTimers();
        const request = fetchMockOk().mockResolvedValue(new Response(null, { status }));
        vi.stubGlobal('fetch', request);
        const harness = trackerHarness('/?private=query');
        const handle = createTracker(harness.win, runtimeConfig({ capturePageviews: false }));
        try {
            for (let i = 0; i < 10; i++) handle?.track('synthetic', { i });
            await flushPromises();
            await vi.advanceTimersByTimeAsync(60000);
            const attempts = status === 408 || status === 429 || status >= 500 ? 4 : 1;
            expect(request).toHaveBeenCalledTimes(10 * attempts);
            expect(harness.sendBeacon).not.toHaveBeenCalled();
            expect(request.mock.calls.every(([, options]) => options?.referrerPolicy === 'no-referrer' && options.credentials === 'omit')).toBe(true);
            expect(new Set(request.mock.calls.map(([, options]) => options?.body)).size).toBe(10);
            await vi.advanceTimersByTimeAsync(60000);
            expect(request).toHaveBeenCalledTimes(10 * attempts);
        } finally {
            handle?.cleanup();
            vi.useRealTimers();
        }
    });

    it('honors Retry-After across lifecycle events without delaying unrelated requests', async () => {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-01-01T00:00:00Z'));
        const request = fetchMockOk();
        for (const after of ['12', 'Thu, 01 Jan 2026 00:00:15 GMT', '120']) {
            request.mockResolvedValueOnce(new Response(null, { status: 429, headers: { 'Retry-After': after } }));
        }
        request.mockRejectedValueOnce(new Error('offline'));
        vi.stubGlobal('fetch', request);
        const harness = trackerHarness();
        const handle = createTracker(harness.win, runtimeConfig({ disableBeacon: true, capturePageviews: false }));
        try {
            for (let i = 0; i < 4; i++) handle?.track('synthetic', { i });
            await flushPromises();
            harness.windowListeners['online']?.[0]?.(new Event('online'));
            harness.windowListeners['pagehide']?.[0]?.(new Event('pagehide'));
            await vi.advanceTimersByTimeAsync(11999);
            expect(request).toHaveBeenCalledTimes(5);
            expect(request.mock.calls[4][1]?.body).toBe(request.mock.calls[3][1]?.body);
            await vi.advanceTimersByTimeAsync(1);
            expect(request).toHaveBeenCalledTimes(6);
            await vi.advanceTimersByTimeAsync(3000);
            expect(request).toHaveBeenCalledTimes(7);
            await vi.advanceTimersByTimeAsync(120000);
            expect(request).toHaveBeenCalledTimes(7);
        } finally {
            handle?.cleanup();
            vi.useRealTimers();
        }
    });

    it('expires suspended retries and checks permission again after a lost response', async () => {
        vi.useFakeTimers();
        const request = fetchMockOk().mockRejectedValue(new Error('lost reply'));
        vi.stubGlobal('fetch', request);
        const harness = trackerHarness();
        const handle = createTracker(harness.win, runtimeConfig({ disableBeacon: true, capturePageviews: false }));
        try {
            handle?.track('synthetic');
            await flushPromises();
            vi.setSystemTime(Date.now() + 61000);
            harness.windowListeners['online']?.[0]?.(new Event('online'));
            expect(request).toHaveBeenCalledTimes(1);
            handle?.track('second');
            await vi.advanceTimersByTimeAsync(2000);
            expect(request).toHaveBeenCalledTimes(3);
            expect(request.mock.calls[1][1]?.body).toBe(request.mock.calls[2][1]?.body);
            setTrackingOptOut(harness.win, true);
            await vi.advanceTimersByTimeAsync(60000);
            expect(request).toHaveBeenCalledTimes(3);
        } finally {
            handle?.cleanup();
            vi.useRealTimers();
        }
    });

    it('queues failed requests in memory and flushes them on pagehide', async () => {
        const fetchMock = fetchMockOk();
        fetchMock.mockRejectedValueOnce(new Error('offline'));
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness();
        harness.script.setAttribute('data-disable-beacon', 'true');

        bootstrapTracker(harness.win);
        await flushPromises();

        expect(fetchMock).toHaveBeenCalledTimes(1);
        harness.windowListeners['pagehide']?.[0]?.(new Event('pagehide'));
        await flushPromises();

        expect(fetchMock).toHaveBeenCalledTimes(2);
    });

    it('flushes queued requests when the document becomes hidden', async () => {
        const fetchMock = fetchMockOk();
        fetchMock.mockRejectedValueOnce(new Error('offline'));
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness();
        harness.script.setAttribute('data-disable-beacon', 'true');

        bootstrapTracker(harness.win);
        await flushPromises();

        harness.setVisibilityState('hidden');
        harness.documentListeners['visibilitychange']?.[0]?.(new Event('visibilitychange'));
        await flushPromises();

        expect(fetchMock).toHaveBeenCalledTimes(2);
    });

    it('keeps the in-memory retry queue bounded', async () => {
        const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
            void input;
            void init;
            return Promise.reject(new Error('offline'));
        });
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness();
        harness.script.setAttribute('data-disable-beacon', 'true');

        bootstrapTracker(harness.win);
        for (let index = 0; index < 12; index += 1) {
            (harness.win as Window & typeof globalThis & { hk?: { event?: (name: string) => void } }).hk?.event?.(`queued_${index}`);
        }
        await flushPromises();

        expect(fetchMock).toHaveBeenCalledTimes(13);
        fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
            void input;
            void init;
            return Promise.resolve(okResponse());
        });
        harness.windowListeners['pagehide']?.[0]?.(new Event('pagehide'));
        await flushPromises();

        expect(fetchMock).toHaveBeenCalledTimes(23);
    });

    it('ignores history state bookkeeping after a long dwell while counting real navigations', async () => {
        vi.useFakeTimers();
        const harness = trackerHarness('/first');
        const handle = createTracker(harness.win, runtimeConfig());
        try {
            vi.advanceTimersByTime(3000);
            harness.history.replaceState({ scroll: 150 }, '');
            harness.history.replaceState({}, '', '/first');
            harness.history.pushState({}, '', '/second');
            expect(harness.sendBeacon).toHaveBeenCalledTimes(2);
            const paths = await Promise.all(harness.sendBeacon.mock.calls.map(async ([, body]) => JSON.parse(await (body as Blob).text()).path));
            expect(paths).toEqual(['/first', '/second']);
        } finally {
            handle?.cleanup();
            vi.useRealTimers();
        }
    });

    it('ignores traversals between same-URL history states but counts a route change and explicit pageviews', async () => {
        vi.useFakeTimers();
        const harness = trackerHarness('/first');
        const navigate = harness.win.history.replaceState.bind(harness.win.history);
        const handle = createTracker(harness.win, runtimeConfig());
        const pop = () => harness.windowListeners['popstate']?.[0]?.(new Event('popstate'));
        try {
            harness.history.pushState({ scroll: 150 }, '', '/first');
            vi.advanceTimersByTime(3000);
            pop();
            expect(harness.sendBeacon).toHaveBeenCalledTimes(1);

            harness.history.pushState({}, '', '/second');
            vi.advanceTimersByTime(3000);
            navigate({}, '', '/first');
            pop();
            vi.advanceTimersByTime(3000);
            pop();
            expect(harness.sendBeacon).toHaveBeenCalledTimes(3);

            handle?.trackPageview();
            const paths = await Promise.all(harness.sendBeacon.mock.calls.map(async ([, body]) => JSON.parse(await (body as Blob).text()).path));
            expect(paths).toEqual(['/first', '/second', '/first', '/first']);
        } finally {
            handle?.cleanup();
            vi.useRealTimers();
        }
    });

    it('suppresses duplicate pageviews for the same path in a short window', () => {
        const harness = trackerHarness('/signup');

        bootstrapTracker(harness.win);
        harness.history.pushState({}, '', '/signup');

        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
    });

    it('defers pageviews and reads attribution from the activated URL', () => {
        const fetchMock = fetchMockOk();
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness('/prerendered?utm_source=speculative&utm_campaign=old&gclid=discarded');
        harness.setPrerendering(true);
        harness.script.setAttribute('data-enable-paid-signals', 'true');

        bootstrapTracker(harness.win);
        harness.history.pushState({}, '', '/activated?utm_source=intermediate');
        harness.history.replaceState({}, '', '/activated-final?utm_source=activated&utm_campaign=new&hk_qr=10000000-0000-4000-8000-000000000099');

        expect(harness.sendBeacon).not.toHaveBeenCalled();
        expect(fetchMock).not.toHaveBeenCalled();

        harness.setPrerendering(false);
        harness.documentListeners['prerenderingchange']?.[0]?.(new Event('prerenderingchange'));

        expect(fetchMock).toHaveBeenCalledTimes(1);
        const payload = JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body)) as Record<string, unknown>;
        expect(payload['path']).toBe('/activated-final');
        expect(payload['referrer']).toBe('https://referrer.example.com/article');
        expect(payload['u_src']).toBe('activated');
        expect(payload['u_cmp']).toBe('new');
        expect(payload['qr']).toBe('10000000-0000-4000-8000-000000000099');
        expect(payload['pc']).toBe(false);
    });

    it('replays snapshotted events and web vitals after the activated pageview', async () => {
        const harness = trackerHarness('/prerendered');
        harness.setPrerendering(true);
        harness.script.setAttribute('data-enable-web-vitals', 'true');

        bootstrapTracker(harness.win);
        const win = harness.win as TrackerTestWindow;
        const properties = { plan: 'starter' };
        win.hk?.event?.('signup_clicked');
        (win.hk?.event as ((name: string, properties?: Record<string, unknown>) => void) | undefined)?.('checkout_started', properties);
        properties.plan = 'mutated';
        win.hk?._webVitals?.emit({
            n: 'LCP',
            v: 1200,
            p: '/prerendered',
            sid: 'session-id',
            pid: 'prerender-page-id',
            tsrc: 'hk.js',
            tv: ''
        });
        harness.history.replaceState({}, '', '/activated');

        expect(harness.sendBeacon).not.toHaveBeenCalled();
        harness.windowListeners['pagehide']?.[0]?.(new Event('pagehide'));
        expect(harness.sendBeacon).not.toHaveBeenCalled();

        harness.setPrerendering(false);
        harness.documentListeners['prerenderingchange']?.[0]?.(new Event('prerenderingchange'));

        expect(harness.sendBeacon.mock.calls.map(([url]) => url)).toEqual([
            'https://analytics.example.com/ingest',
            'https://analytics.example.com/ingest/event',
            'https://analytics.example.com/ingest/event',
            'https://analytics.example.com/ingest/web-vitals'
        ]);
        const pageview = JSON.parse(await (harness.sendBeacon.mock.calls[0]?.[1] as unknown as Blob).text()) as Record<string, unknown>;
        const checkout = JSON.parse(await (harness.sendBeacon.mock.calls[2]?.[1] as unknown as Blob).text()) as Record<string, unknown>;
        const vital = JSON.parse(await (harness.sendBeacon.mock.calls[3]?.[1] as unknown as Blob).text()) as Record<string, unknown>;
        expect((checkout['p'] as Record<string, unknown>)['plan']).toBe('starter');
        expect(checkout['path']).toBe('/activated');
        expect(checkout['r']).toBe('https://referrer.example.com/article');
        expect(pageview['referrer']).toBe('https://referrer.example.com/article');
        expect(vital['p']).toBe('/activated');
        expect(vital['pid']).toBe(pageview['page_id']);
    });

    it('keeps the prerender event buffer bounded and retains the newest events', async () => {
        const harness = trackerHarness('/prerendered');
        harness.setPrerendering(true);

        bootstrapTracker(harness.win);
        const win = harness.win as TrackerTestWindow;
        for (let index = 0; index < 35; index += 1) {
            win.hk?.event?.(`queued_${index}`);
        }

        harness.setPrerendering(false);
        harness.documentListeners['prerenderingchange']?.[0]?.(new Event('prerenderingchange'));

        expect(harness.sendBeacon).toHaveBeenCalledTimes(33);
        const firstEvent = JSON.parse(await (harness.sendBeacon.mock.calls[1]?.[1] as unknown as Blob).text()) as Record<string, unknown>;
        const lastEvent = JSON.parse(await (harness.sendBeacon.mock.calls[32]?.[1] as unknown as Blob).text()) as Record<string, unknown>;
        expect(firstEvent['n']).toBe('queued_3');
        expect(lastEvent['n']).toBe('queued_34');
    });

    it('discards prerendered analytics on cleanup without activation', () => {
        const harness = trackerHarness('/discarded');
        harness.setPrerendering(true);
        const handle = createTracker(harness.win as HitKeepWindow, runtimeConfig({ enableWebVitals: true }));
        handle?.track('discarded_event');
        (harness.win as TrackerTestWindow).hk?._webVitals?.emit({
            n: 'CLS',
            v: 0.1,
            p: '/discarded',
            sid: 'session-id',
            pid: 'prerender-page-id',
            tsrc: 'hk.js',
            tv: ''
        });
        handle?.cleanup();
        harness.setPrerendering(false);
        for (const listener of harness.documentListeners['prerenderingchange'] ?? []) {
            listener(new Event('prerenderingchange'));
        }

        expect(harness.sendBeacon).not.toHaveBeenCalled();
    });

    it('defers the initial pageview for legacy prerender visibility state', () => {
        const harness = trackerHarness('/legacy-prerender');
        harness.setVisibilityState('prerender');

        bootstrapTracker(harness.win);
        expect(harness.sendBeacon).not.toHaveBeenCalled();

        harness.setVisibilityState('visible');
        for (const listener of harness.documentListeners['visibilitychange'] ?? []) {
            listener(new Event('visibilitychange'));
        }

        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
    });

    it('tracks an ordinary hidden background tab immediately', () => {
        const harness = trackerHarness('/background-tab');
        harness.setVisibilityState('hidden');

        bootstrapTracker(harness.win);

        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
    });

    it('does not bootstrap twice', () => {
        const harness = trackerHarness('/signup');

        bootstrapTracker(harness.win);
        bootstrapTracker(harness.win);

        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
        expect(harness.windowListeners['pagehide']?.length).toBe(2);
    });

    it('keeps landing attribution in memory across SPA views and limits sessionStorage to the session tuple', async () => {
        const fetchMock = fetchMockOk();
        vi.stubGlobal('fetch', fetchMock);
        const harness = trackerHarness('/signup?utm_source=launch&utm_medium=email&hk_qr=qr-123&msclkid=private');
        harness.script.setAttribute('data-enable-paid-signals', 'true');

        harness.script.setAttribute('data-disable-visible-time', 'true');
        bootstrapTracker(harness.win);
        harness.history.pushState({}, '', '/dashboard?utm_source=changed&utm_medium=social');
        harness.history.pushState({}, '', '/dashboard#details');
        harness.history.pushState({}, '', '/account');

        expect(fetchMock).toHaveBeenCalledTimes(2);
        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
        const [first, second, third] = [fetchMock.mock.calls[0]?.[1]?.body, fetchMock.mock.calls[1]?.[1]?.body, await (harness.sendBeacon.mock.calls[0]?.[1] as Blob).text()];
        expect(harness.sessionStorage.setItem.mock.calls.every(([key]) => key === 'hk_session')).toBe(true);
        expect(harness.sessionStorage.setItem.mock.calls[0]?.[1]).toMatch(/^10000000-0000-4000-8000-000000000001\|\d+$/);
        for (const body of [first, second, third]) {
            expect(JSON.parse(String(body))).toMatchObject({ u_src: 'launch', u_med: 'email', qr: 'qr-123', pc: true });
        }
    });

    it.each([
        [500, null, 500],
        [410, '404', 404],
        [503, '200', undefined],
        [503, '600', 503],
        [200, null, undefined],
        [0, null, undefined],
        [599.5, null, undefined],
        [600, null, undefined]
    ] as const)('reports document status %s with marker %s', async (responseStatus, marker, expected) => {
        const harness = trackerHarness('/start');
        Object.assign(harness.win.performance, { getEntriesByType: () => [{ responseStatus }] });
        if (marker !== null) harness.fakeDocument.documentElement.setAttribute('data-hk-status', marker);
        createTracker(harness.win, runtimeConfig());
        harness.history.pushState({}, '', '/next');
        harness.fakeDocument.documentElement.setAttribute('data-hk-status', '502');
        harness.history.pushState({}, '', '/unavailable');
        const hits = await Promise.all(harness.sendBeacon.mock.calls.map(async ([, body]) => JSON.parse(await (body as Blob).text())));
        expect(hits.map((hit) => hit.sc)).toEqual([expected, undefined, 502]);
    });

    it('marks only the activated not-found document and never a subsequent SPA pageview', async () => {
        const harness = trackerHarness('/missing');
        harness.setPrerendering(true);
        const handle = createTracker(harness.win, runtimeConfig());
        expect(harness.sendBeacon).not.toHaveBeenCalled();
        harness.fakeDocument.documentElement.setAttribute('data-hk-404', '');
        harness.setPrerendering(false);
        for (const listener of harness.documentListeners['prerenderingchange'] ?? []) listener(new Event('prerenderingchange'));
        handle!.trackPageview();
        harness.history.pushState({}, '', '/valid');
        harness.history.pushState({}, '', '/missing');
        const hits = await Promise.all(harness.sendBeacon.mock.calls.map(async ([, body]) => JSON.parse(await (body as Blob).text())));
        expect(hits.map((hit) => [hit.path, hit.sc])).toEqual([
            ['/missing', 404],
            ['/valid', undefined],
            ['/missing', undefined]
        ]);
    });

    it.each([
        [false, false],
        [true, false],
        [false, true],
        [true, true]
    ])('sends no contact details when telClicks=%s and mailtoClicks=%s', async (telClicks, mailtoClicks) => {
        const harness = trackerHarness();
        const handle = createTracker(harness.win, runtimeConfig({ capturePageviews: false, disableOutboundTracking: true, disableDownloadTracking: true, telClicks, mailtoClicks }));
        const tel = document.createElement('a'),
            mail = document.createElement('a');
        tel.href = 'TeL:+12025550123;ext=123';
        mail.href = 'MAiLTO:secret@example.test?subject=Secret&cc=private@example.test&body=private';
        for (const link of [tel, mail]) {
            const nested = document.createElement('span');
            nested.textContent = 'private contact';
            link.append(nested);
            dispatchInteraction(harness, nested, new MouseEvent(link === tel ? 'click' : 'auxclick', { bubbles: true, cancelable: true, button: link === tel ? 0 : 1 }));
        }
        const events = await recordedEvents(harness);
        expect(events.map((e) => [e.n, e.p])).toEqual([...(telClicks ? [['tel_click', {}]] : []), ...(mailtoClicks ? [['mailto_click', {}]] : [])]);
        expect(JSON.stringify(events)).not.toMatch(/1202555|secret@example|private|ext=|subject=/i);
        setTrackingOptOut(harness.win, true);
        dispatchInteraction(harness, tel, new MouseEvent('click', { cancelable: true }));
        expect(await recordedEvents(harness)).toEqual(events);
        handle!.cleanup();
        expect(harness.documentListeners['auxclick'] ?? []).toHaveLength(0);
    });

    function runtimeConfig(overrides: Partial<TrackerRuntimeConfig> = {}): TrackerRuntimeConfig {
        return {
            collectDnt: false,
            disableBeacon: false,
            disableSpaTracking: false,
            disableOutboundTracking: false,
            telClicks: false,
            mailtoClicks: false,
            disableDownloadTracking: false,
            disableFormTracking: false,
            enableDeclarativeEvents: false,
            enablePaidSignals: false,
            enableWebVitals: false,
            enableVisibleTime: false,
            trackerSource: '@hitkeep/tracker',
            trackerVersion: '2.12.0',
            pageEndpoint: 'https://stats.example.com/ingest',
            eventEndpoint: 'https://stats.example.com/ingest/event',
            webVitalsEndpoint: 'https://stats.example.com/ingest/web-vitals',
            visibleTimeEndpoint: null,
            webVitalsBundleUrl: 'https://stats.example.com/hk-vitals.js',
            capturePageviews: true,
            captureOnLocalhost: false,
            bindToWindow: true,
            ...overrides
        };
    }

    it('renews an idle SPA session and provides the new ID to events and vitals', () => {
        vi.useFakeTimers();
        try {
            const harness = trackerHarness();
            vi.mocked(harness.win.crypto.randomUUID).mockImplementation(() => crypto.randomUUID());
            createTracker(harness.win, runtimeConfig());
            const first = harness.win.hk?.getSessionId?.();
            vi.advanceTimersByTime(29 * 60_000);
            harness.history.pushState({}, '', '/two');
            expect(harness.win.hk?.getSessionId?.()).toBe(first);
            vi.advanceTimersByTime(31 * 60_000);
            harness.history.pushState({}, '', '/three');
            const next = harness.win.hk?.getSessionId?.();
            expect(next).toBeTruthy();
            expect(next).not.toBe(first);
            expect(harness.win.hk?._webVitals?.sessionId).toBe(next);
        } finally {
            vi.useRealTimers();
        }
    });

    it('adopts an active peer session before delivering the first view with its own page ID', async () => {
        const first = trackerHarness();
        const next = trackerHarness();
        for (const tab of [first, next]) {
            tab.win.BroadcastChannel = BroadcastChannel;
            vi.mocked(tab.win.crypto.randomUUID).mockImplementation(() => crypto.randomUUID());
        }
        const id = crypto.randomUUID();
        first.sessionStorage.setItem('hk_session', `${id}|${Date.now()}`);
        const a = createTracker(first.win, runtimeConfig());
        const b = createTracker(next.win, runtimeConfig());
        try {
            await vi.waitFor(() => expect(next.sendBeacon).toHaveBeenCalledTimes(1));
            const page = async (tab: typeof first) => JSON.parse(await (tab.sendBeacon.mock.calls[0]![1] as Blob).text());
            const left = await page(first);
            const right = await page(next);
            expect(right.session_id).toBe(left.session_id);
            expect(right.page_id).not.toBe(left.page_id);
        } finally {
            a?.cleanup();
            b?.cleanup();
        }
    });

    it('flushes a pending BroadcastChannel handshake immediately on form submission', async () => {
        const harness = trackerHarness('/signup');
        harness.win.BroadcastChannel = BroadcastChannel;
        const handle = createTracker(harness.win, runtimeConfig());
        try {
            expect(harness.sendBeacon).not.toHaveBeenCalled();
            const form = document.createElement('form');
            form.setAttribute('action', '/complete');
            form.setAttribute('method', 'get');
            form.setAttribute('id', 'quick-form');
            const submitListener = harness.documentListeners['submit']?.[0];
            submitListener?.({ target: form } as unknown as Event);

            expect(harness.sendBeacon).toHaveBeenCalledTimes(2);
            expect(harness.sendBeacon.mock.calls.map(([url]) => url)).toEqual(['https://stats.example.com/ingest', 'https://stats.example.com/ingest/event']);
            const eventPayload = JSON.parse(await (harness.sendBeacon.mock.calls[1]![1] as Blob).text());
            expect(eventPayload.n).toBe('form_submit');
            expect(eventPayload.p.form_id).toBe('quick-form');
        } finally {
            handle?.cleanup();
        }
    });

    it('counts visible intervals across BFCache and reserves a third attempt for the final sample', async () => {
        const harness = trackerHarness('/signup', 'https://stats.example.com/prefix/hk.js');
        harness.script.setAttribute('data-enable-web-vitals', 'true');
        let nextId = 0;
        vi.mocked(harness.win.crypto.randomUUID).mockImplementation(() => `10000000-0000-4000-8000-${String(++nextId).padStart(12, '0')}`);
        bootstrapTracker(harness.win);
        const { page_id: pid } = JSON.parse(await (harness.sendBeacon.mock.calls[0]?.[1] as Blob).text());

        pageLifecycle(harness, 'pagehide', true, 14.7);
        visibility(harness, 'hidden', 20);
        visibility(harness, 'visible', 100);
        pageLifecycle(harness, 'pageshow', true, 150);
        visibility(harness, 'hidden', 155.5);
        visibility(harness, 'visible', 160);
        visibility(harness, 'hidden', 170);
        harness.history.replaceState({}, '', '/signup?duplicate=true');
        expect((harness.win as HitKeepWindow).hk?._webVitals?.pageId()).toBe(pid);
        visibility(harness, 'visible', 1000);
        harness.setTime(1007);
        harness.history.pushState({}, '', '/next');

        expect(visibleSamples(harness)).toEqual([
            { pid, ms: 14 },
            { pid, ms: 20 },
            { pid, ms: 37 }
        ]);
        expect(harness.sendBeacon.mock.calls.map(([url]) => url)).toEqual([
            'https://stats.example.com/prefix/ingest',
            'https://stats.example.com/prefix/ingest/visible-time',
            'https://stats.example.com/prefix/ingest/visible-time',
            'https://stats.example.com/prefix/ingest/visible-time',
            'https://stats.example.com/prefix/ingest'
        ]);
        const next = JSON.parse(await (harness.sendBeacon.mock.calls[4]?.[1] as Blob).text());
        expect(next.page_id).not.toBe(pid);
        expect((harness.win as HitKeepWindow).hk?._webVitals?.pageId()).toBe(next.page_id);
    });

    it('emits zero for a hidden-born view and suppresses equal checkpoints and final samples', () => {
        const harness = trackerHarness('/signup');
        harness.setVisibilityState('hidden');
        harness.script.setAttribute('data-enable-visible-time', 'true');
        bootstrapTracker(harness.win);

        pageLifecycle(harness, 'pagehide', true, 500);
        pageLifecycle(harness, 'pageshow', true, 700);
        visibility(harness, 'hidden', 900);
        pageLifecycle(harness, 'pagehide', false, 1000);

        expect(visibleSamples(harness)).toEqual([{ pid: '10000000-0000-4000-8000-000000000001', ms: 0 }]);
    });

    it('starts timing at prerender activation and caps cumulative milliseconds', () => {
        const harness = trackerHarness('/signup');
        harness.script.setAttribute('data-enable-visible-time', 'true');
        harness.setPrerendering(true);
        bootstrapTracker(harness.win);
        visibility(harness, 'hidden', 20);
        expect(harness.sendBeacon).not.toHaveBeenCalled();

        visibility(harness, 'visible', 1000);
        harness.setPrerendering(false);
        harness.documentListeners['prerenderingchange']?.[0]?.(new Event('prerenderingchange'));
        visibility(harness, 'hidden', 1020);
        visibility(harness, 'visible', 2000);
        pageLifecycle(harness, 'pagehide', false, 86403000);

        expect(visibleSamples(harness).map(({ ms }) => ms)).toEqual([20, 86400000]);
    });

    it('does not report visible time spanning an opt-out and opt-in between checkpoints', () => {
        const harness = trackerHarness('/signup');
        const handle = createTracker(harness.win, runtimeConfig({ visibleTimeEndpoint: 'https://stats.example.com/ingest/visible-time' }));
        setTrackingOptOut(harness.win, true);
        setTrackingOptOut(harness.win, false);
        visibility(harness, 'hidden', 50);
        expect(visibleSamples(harness)).toEqual([]);
        handle?.cleanup();
    });

    it('checks opt-out at emission and clears timing listeners on cleanup', () => {
        const harness = trackerHarness('/signup');
        const handle = createTracker(harness.win as HitKeepWindow, runtimeConfig({ visibleTimeEndpoint: 'https://stats.example.com/ingest/visible-time' }));
        setTrackingOptOut(harness.win, true);
        visibility(harness, 'hidden', 20);
        setTrackingOptOut(harness.win, false);
        visibility(harness, 'visible', 100);
        visibility(harness, 'hidden', 110);
        expect(visibleSamples(harness)).toEqual([]);

        const listeners = harness.windowListeners['pageshow'];
        expect(listeners).toHaveLength(1);
        handle?.cleanup();
        handle?.trackPageview();
        pageLifecycle(harness, 'pageshow', true, 200);
        visibility(harness, 'hidden', 300);
        expect(harness.windowListeners['pageshow']).toHaveLength(0);
        expect(harness.documentListeners['visibilitychange']).toHaveLength(0);
        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
    });

    it('honors Do Not Track for visible time unless the tracker is configured to collect it', () => {
        const blocked = trackerHarness('/signup');
        Object.defineProperty(blocked.win.navigator, 'doNotTrack', { value: '1' });
        blocked.script.setAttribute('data-enable-visible-time', 'true');
        bootstrapTracker(blocked.win);
        visibility(blocked, 'hidden', 10);
        expect(blocked.sendBeacon).not.toHaveBeenCalled();

        const allowed = trackerHarness('/signup');
        Object.defineProperty(allowed.win.navigator, 'doNotTrack', { value: '1' });
        allowed.script.setAttribute('data-enable-visible-time', 'true');
        allowed.script.setAttribute('data-collect-dnt', 'true');
        bootstrapTracker(allowed.win);
        visibility(allowed, 'hidden', 10);
        expect(visibleSamples(allowed).map(({ ms }) => ms)).toEqual([10]);
    });

    it('falls back to keepalive fetch once when a visible-time beacon is rejected', () => {
        const harness = trackerHarness('/signup');
        const fetch = fetchMockOk();
        vi.stubGlobal('fetch', fetch);
        harness.script.setAttribute('data-enable-visible-time', 'true');
        harness.sendBeacon.mockReturnValueOnce(true).mockReturnValue(false);
        bootstrapTracker(harness.win);
        visibility(harness, 'hidden', 10);
        pageLifecycle(harness, 'pagehide', false, 20);
        for (const listener of harness.windowListeners['online'] ?? []) {
            listener(new Event('online'));
        }

        expect(visibleSamples(harness)).toHaveLength(1);
        expect(fetch).toHaveBeenCalledExactlyOnceWith('https://analytics.example.com/ingest/visible-time', {
            method: 'POST',
            body: JSON.stringify(visibleSamples(harness)[0]),
            keepalive: true,
            credentials: 'omit',
            referrerPolicy: 'no-referrer'
        });
    });

    it('keeps paid landing URLs and referrers private when also sending visible time', () => {
        const harness = trackerHarness('/signup?gclid=private#fragment', 'https://stats.example.com/prefix/hk.js');
        const fetch = fetchMockOk();
        vi.stubGlobal('fetch', fetch);
        harness.script.setAttribute('data-enable-paid-signals', 'true');
        harness.script.setAttribute('data-enable-visible-time', 'true');
        bootstrapTracker(harness.win);
        visibility(harness, 'hidden', 25);

        expect(harness.sendBeacon).not.toHaveBeenCalled();
        expect(fetch).toHaveBeenCalledTimes(2);
        const [[pageURL, pageRequest], [sampleURL, sampleRequest]] = fetch.mock.calls;
        expect(pageURL).toBe('https://stats.example.com/prefix/ingest');
        expect(pageRequest?.referrerPolicy).toBe('no-referrer');
        const page = JSON.parse(String(pageRequest?.body));
        expect(page).toMatchObject({ pc: true, path: '/signup', referrer: 'https://referrer.example.com/article' });
        expect(String(pageRequest?.body)).not.toMatch(/gclid|private|secret|fragment/);
        expect(sampleURL).toBe('https://stats.example.com/prefix/ingest/visible-time');
        expect(sampleRequest).toEqual({
            method: 'POST',
            body: JSON.stringify({ pid: page.page_id, ms: 25 }),
            keepalive: true,
            credentials: 'omit',
            referrerPolicy: 'no-referrer'
        });
    });

    it('creates a tracker from explicit endpoints without a script element', async () => {
        const harness = trackerHarness('/signup', null);

        const handle = createTracker(harness.win as HitKeepWindow, runtimeConfig());

        expect(handle).not.toBeNull();
        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
        expect(harness.sendBeacon.mock.calls[0]?.[0]).toBe('https://stats.example.com/ingest');

        handle?.track('signup_clicked', { plan: 'pro' });
        expect(harness.sendBeacon.mock.calls[1]?.[0]).toBe('https://stats.example.com/ingest/event');
        const eventBody = harness.sendBeacon.mock.calls[1]?.[1] as unknown as Blob;
        const payload = JSON.parse(await eventBody.text()) as Record<string, unknown>;
        expect(payload['tsrc']).toBe('@hitkeep/tracker');
        expect(payload['tv']).toBe('2.12.0');
    });

    it('skips the initial pageview when pageview capture is disabled', () => {
        const harness = trackerHarness('/signup');

        const handle = createTracker(harness.win as HitKeepWindow, runtimeConfig({ capturePageviews: false }));

        expect(harness.sendBeacon).not.toHaveBeenCalled();
        handle?.trackPageview();
        expect(harness.sendBeacon).toHaveBeenCalledTimes(1);
    });

    it('exposes the existing opaque session for server-side attribution and honors opt-out', async () => {
        const harness = trackerHarness('/checkout');
        const win = harness.win as HitKeepWindow;
        const handle = createTracker(win, runtimeConfig());
        const body = harness.sendBeacon.mock.calls[0]?.[1] as unknown as Blob;
        const payload = JSON.parse(await body.text()) as { session_id: string };
        expect(win.hk?.getSessionId?.()).toBe(payload.session_id);
        setTrackingOptOut(win, true);
        expect(win.hk?.getSessionId?.()).toBeUndefined();
        handle?.cleanup();
        expect(win.hk?.getSessionId).toBeUndefined();
    });

    it('blocks localhost unless capture on localhost is enabled', () => {
        expect(isTrackerBlocked('localhost', 'Mozilla/5.0', '0', false)).toBe(true);
        expect(isTrackerBlocked('localhost', 'Mozilla/5.0', '0', false, true)).toBe(false);
        expect(isTrackerBlocked('127.0.0.1', 'Mozilla/5.0', '0', false, true)).toBe(false);
        expect(isTrackerBlocked('localhost', 'Googlebot', '0', false, true)).toBe(true);
    });

    it('honors the persistent opt-out flag', () => {
        const harness = trackerHarness('/signup');
        setTrackingOptOut(harness.win, true);

        expect(isTrackingOptedOut(harness.win)).toBe(true);
        const handle = createTracker(harness.win as HitKeepWindow, runtimeConfig());

        expect(handle).not.toBeNull();
        expect(harness.sendBeacon).not.toHaveBeenCalled();
        const win = harness.win as TrackerTestWindow;
        win.hk?.event?.('ignored_event');
        expect(harness.sendBeacon).not.toHaveBeenCalled();

        setTrackingOptOut(harness.win, false);
        expect(isTrackingOptedOut(harness.win)).toBe(false);
        handle!.cleanup();
        const next = createTracker(harness.win, runtimeConfig());
        handle!.cleanup();
        expect(harness.win.hk?._bootstrapped).toBe(true);
        next!.cleanup();
    });

    it('cleans up listeners, history patches, and the bootstrap guard', () => {
        const harness = trackerHarness('/signup');
        const originalPushState = harness.history.pushState;
        const originalReplaceState = harness.history.replaceState;

        const handle = createTracker(harness.win as HitKeepWindow, runtimeConfig());
        expect(harness.history.pushState).not.toBe(originalPushState);
        expect(harness.windowListeners['pagehide']?.length).toBe(1);

        handle?.cleanup();

        expect(harness.history.pushState).toBe(originalPushState);
        expect(harness.history.replaceState).toBe(originalReplaceState);
        expect(harness.windowListeners['pagehide']?.length).toBe(0);
        expect(harness.windowListeners['popstate']?.length).toBe(0);
        expect(harness.documentListeners['visibilitychange']?.length).toBe(0);
        expect(harness.documentListeners['click']?.length).toBe(0);
        expect(harness.documentListeners['submit']?.length).toBe(0);
        expect((harness.win as TrackerTestWindow).hk?.event).toBeUndefined();

        const beaconCallsAfterCleanup = harness.sendBeacon.mock.calls.length;
        handle?.track('after_cleanup');
        handle?.trackPageview();
        expect(harness.sendBeacon.mock.calls.length).toBe(beaconCallsAfterCleanup);
    });

    it('supports re-initialization after cleanup', () => {
        const harness = trackerHarness('/signup');

        const first = createTracker(harness.win as HitKeepWindow, runtimeConfig());
        expect(createTracker(harness.win as HitKeepWindow, runtimeConfig())).toBeNull();
        first?.cleanup();

        const second = createTracker(harness.win as HitKeepWindow, runtimeConfig());
        expect(second).not.toBeNull();
        expect(harness.windowListeners['pagehide']?.length).toBe(1);
        second?.cleanup();
    });
});
