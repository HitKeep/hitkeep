import { TRACKER_VERSION } from './version';

export type EventProperties = Record<string, unknown>;

interface HitKeepEvent {
    name: string;
    properties: EventProperties;
}

type EventSender = (name: string, properties?: EventProperties) => void;

type HistoryMethod = 'pushState' | 'replaceState';

export interface TrackerOptions {
    collectDnt: boolean;
    disableBeacon: boolean;
    disableSpaTracking: boolean;
    disableOutboundTracking: boolean;
    disableDownloadTracking: boolean;
    telClicks: boolean;
    mailtoClicks: boolean;
    disableFormTracking: boolean;
    enableDeclarativeEvents: boolean;
    enablePaidSignals: boolean;
    enableWebVitals: boolean;
    enableVisibleTime: boolean;
    trackerSource: string;
    trackerVersion: string;
}

export interface TrackerEndpoints {
    pageEndpoint: string;
    eventEndpoint: string;
    webVitalsEndpoint: string;
    visibleTimeEndpoint: string | null;
    /** Resolved only when Web Vitals are enabled; `null` keeps the split bundle unloaded. */
    webVitalsBundleUrl: string | null;
}

export interface TrackerRuntimeConfig extends TrackerOptions, TrackerEndpoints {
    capturePageviews: boolean;
    captureOnLocalhost: boolean;
    bindToWindow: boolean;
}

export interface TrackerHandle {
    track: EventSender;
    trackPageview: () => void;
    cleanup: () => void;
}

interface PendingRequest {
    endpoint: string;
    body: string;
}

interface VisibleTimeView {
    startedAt: number | null;
    elapsedMs: number;
    sentMs: number;
    checkpoints: number;
}

interface EventPayload {
    n: string;
    p: EventProperties;
    r: string | null;
    sid: string;
    path: string;
    ua: string;
    tsrc: string;
    tv: string;
}

type PendingActivationRequest = { kind: 'event'; endpoint: string; payload: EventPayload } | { kind: 'web-vital'; endpoint: string; payload: WebVitalsPayload };

/** Registers a listener and records its matching teardown on the owning tracker. */
type ListenerRegistrar = (target: EventTarget, type: string, listener: EventListener, options?: boolean | AddEventListenerOptions) => void;

export type HitKeepWindow = Window &
    typeof globalThis & {
        hk?: {
            event?: EventSender;
            getSessionId?: () => string | undefined;
            _bootstrapped?: boolean;
            _discardPending?: () => void;
            _webVitals?: WebVitalsTrackerContext;
            _webVitalsLoaded?: boolean;
        };
    };

export interface WebVitalsPayload {
    n: string;
    v: number;
    p: string;
    nt?: string;
    mid?: string;
    sid: string;
    pid: string;
    tsrc: string;
    tv: string;
    ua?: string;
}

export interface WebVitalsTrackerContext {
    emit: (payload: WebVitalsPayload) => void;
    getPath: () => string;
    sessionId: string;
    pageId: () => string;
    trackerSource: string;
    trackerVersion: string;
    userAgent: string;
}

type PrerenderDocument = Document & {
    readonly prerendering?: boolean;
};

const SESSION_KEY = 'hk_session';
const SESSION_EXPIRY = 30 * 60 * 1000;
const MAX_PENDING_REQUESTS = 10;
const MAX_PENDING_ACTIVATION_REQUESTS = 32;
const RETRY_DELAY_MS = 2000;
const MAX_RETRIES = 3;
const RETRY_LIFETIME_MS = 60000;
const DUPLICATE_PAGEVIEW_WINDOW_MS = 1500;
const MAX_VISIBLE_TIME_MS = 24 * 60 * 60 * 1000;
const OPT_OUT_KEY = 'hk_ignore';
const DOWNLOAD_EXTENSION = /\.(7z|avi|csv|doc|docx|epub|gz|ics|jpeg|jpg|json|key|mov|mp3|mp4|pdf|png|ppt|pptx|rar|rtf|svg|tar|tgz|txt|webp|xls|xlsx|xml|zip)$/i;
const EXPLICIT_TRACKING_SELECTORS = '[data-hk-event], [data-hitkeep-event]';
const LINK_SELECTORS = 'a[href], area[href]';
const CLICK_CONTROL_SELECTORS = `${LINK_SELECTORS}, button, input, label, select, textarea`;
const noop = () => undefined;
const TRACKER_SOURCE = 'hk.js';

export function readTrackerOptions(scriptEl: Element): TrackerOptions {
    const flag = (name: string) => scriptEl.getAttribute('data-' + name) === 'true';
    const source = scriptEl.getAttribute('data-hitkeep-source')?.trim().slice(0, 64) || TRACKER_SOURCE;
    const version = (scriptEl.getAttribute('data-hitkeep-version') ?? (source === TRACKER_SOURCE ? TRACKER_VERSION : '')).trim().slice(0, 64);
    return {
        collectDnt: flag('collect-dnt'),
        disableBeacon: flag('disable-beacon'),
        disableSpaTracking: flag('disable-spa-tracking'),
        disableOutboundTracking: flag('disable-outbound-tracking'),
        disableDownloadTracking: flag('disable-download-tracking'),
        telClicks: flag('enable-tel-clicks'),
        mailtoClicks: flag('enable-mailto-clicks'),
        disableFormTracking: flag('disable-form-tracking'),
        enableDeclarativeEvents: flag('enable-declarative-events'),
        enablePaidSignals: flag('enable-paid-signals'),
        enableWebVitals: flag('enable-web-vitals'),
        enableVisibleTime: !flag('disable-visible-time'),
        trackerSource: source,
        trackerVersion: version
    };
}

export function isTrackerBlocked(hostname: string, userAgent: string, doNotTrack: string | null | undefined, collectDnt: boolean, captureOnLocalhost = false): boolean {
    const isBot = /bot|spider|crawl|slurp|ia_archiver/i.test(userAgent);
    const isLocal = !captureOnLocalhost && (hostname === 'localhost' || hostname === '127.0.0.1');
    const dntEnabled = doNotTrack === '1';
    return isLocal || isBot || (dntEnabled && !collectDnt);
}

export function isTrackingOptedOut(win: Window): boolean {
    try {
        return win.localStorage.getItem(OPT_OUT_KEY) === 'true';
    } catch {
        return false;
    }
}

export function setTrackingOptOut(win: Window, optedOut: boolean): void {
    const discard = optedOut || isTrackingOptedOut(win);
    try {
        if (optedOut) {
            win.localStorage.setItem(OPT_OUT_KEY, 'true');
        } else {
            win.localStorage.removeItem(OPT_OUT_KEY);
        }
    } catch {
        // Storage or transport can be unavailable.
    }
    // The active tracker may belong to a separately loaded hk.js snippet.
    if (discard) (win as HitKeepWindow).hk?._discardPending?.();
}

export function sanitizeTrackedUrl(rawUrl: string, baseUrl: string | URL): URL | null {
    try {
        const url = new URL(rawUrl, baseUrl);
        if (url.protocol !== 'http:' && url.protocol !== 'https:') {
            return null;
        }
        url.search = '';
        url.hash = '';
        return url;
    } catch {
        return null;
    }
}

export function sanitizeTrackedPath(url: URL): string {
    return url.pathname || '/';
}

export function resolveTrackerUrl(scriptUrl: URL, relativePath: string): string {
    const scriptDirectory = new URL('.', scriptUrl);
    const normalizedPath = relativePath.replace(/^\/+/, '');
    return new URL(normalizedPath, scriptDirectory).toString();
}

export function resolveWebVitalsBundleUrl(scriptUrl: URL, bundleName = 'hk-vitals.js'): string {
    return resolveTrackerUrl(scriptUrl, bundleName);
}

/**
 * Single source of truth for the tracker's wire paths, shared by the `hk.js` snippet
 * (resolving against its own script URL) and the npm package (resolving against `host`).
 */
export function resolveTrackerEndpoints(baseUrl: URL, enableWebVitals: boolean, enableVisibleTime: boolean): TrackerEndpoints {
    return {
        pageEndpoint: resolveTrackerUrl(baseUrl, 'ingest'),
        eventEndpoint: resolveTrackerUrl(baseUrl, 'ingest/event'),
        webVitalsEndpoint: resolveTrackerUrl(baseUrl, 'ingest/web-vitals'),
        visibleTimeEndpoint: enableVisibleTime ? resolveTrackerUrl(baseUrl, 'ingest/visible-time') : null,
        webVitalsBundleUrl: enableWebVitals ? resolveWebVitalsBundleUrl(baseUrl) : null
    };
}

function loadWebVitalsBundle(win: HitKeepWindow, bundleUrl: string): void {
    if (win.hk?._webVitalsLoaded) {
        return;
    }
    const script = win.document.createElement('script');
    script.async = true;
    script.referrerPolicy = 'no-referrer';
    script.src = bundleUrl;
    win.hk = win.hk || {};
    win.hk._webVitalsLoaded = true;
    win.document.head.appendChild(script);
}

export function extractDownloadExtension(url: URL): string | null {
    return DOWNLOAD_EXTENSION.exec(url.pathname)?.[1]?.toLowerCase() ?? null;
}

export function hasExplicitTrackingTag(element: Element | null): boolean {
    return Boolean(element?.closest(EXPLICIT_TRACKING_SELECTORS));
}

export function classifyLinkEvent(link: HTMLAnchorElement | HTMLAreaElement, currentUrl: URL, options?: TrackerOptions): HitKeepEvent | null {
    if (link.closest('form') || hasExplicitTrackingTag(link)) {
        return null;
    }

    if ((options?.telClicks && link.protocol === 'tel:') || (options?.mailtoClicks && link.protocol === 'mailto:')) {
        return { name: link.protocol.slice(0, -1) + '_click', properties: {} };
    }

    const href = link.getAttribute('href');
    if (!href) {
        return null;
    }

    const targetUrl = sanitizeTrackedUrl(href, currentUrl);
    if (!targetUrl) {
        return null;
    }

    if (targetUrl.hostname !== currentUrl.hostname) {
        return {
            name: 'outbound_click',
            properties: {
                target_host: targetUrl.hostname,
                target_path: sanitizeTrackedPath(targetUrl),
                target_protocol: targetUrl.protocol.replace(':', '')
            }
        };
    }

    const fileExtension = extractDownloadExtension(targetUrl) ?? (link.hasAttribute('download') ? 'unknown' : null);
    if (!fileExtension) {
        return null;
    }

    return {
        name: 'file_download',
        properties: {
            file_host: targetUrl.hostname,
            file_path: sanitizeTrackedPath(targetUrl),
            file_ext: fileExtension
        }
    };
}

export function classifyFormSubmit(form: HTMLFormElement, currentUrl: URL, submitter?: Element | null): HitKeepEvent | null {
    return findFormMarker(form, submitter) ? null : formSubmitEvent(form, currentUrl);
}

function formSubmitEvent(form: HTMLFormElement, currentUrl: URL): HitKeepEvent | null {
    const rawAction = form.getAttribute('action')?.trim() || currentUrl.toString();
    const actionUrl = sanitizeTrackedUrl(rawAction, currentUrl);
    if (!actionUrl) {
        return null;
    }

    const method = (form.getAttribute('method')?.trim() || 'get').toLowerCase();
    const formId = form.getAttribute('id')?.trim();
    const properties: EventProperties = {
        action_host: actionUrl.hostname,
        action_path: sanitizeTrackedPath(actionUrl),
        method,
        same_origin: actionUrl.origin === currentUrl.origin
    };

    if (formId) {
        properties['form_id'] = formId;
    }

    return {
        name: 'form_submit',
        properties
    };
}

export function createTracker(win: HitKeepWindow, config: TrackerRuntimeConfig): TrackerHandle | null {
    const { document, location, navigator, screen, history, crypto } = win;
    const prerenderDocument = document as PrerenderDocument;

    const hk = (win.hk ??= {});
    if (hk._bootstrapped) {
        return null;
    }
    hk._bootstrapped = true;
    let active = true;

    const bindHandle = (track: EventSender, trackPageview: () => void, getSessionId: () => string | undefined, dispose: () => void = noop): TrackerHandle => {
        if (config.bindToWindow) {
            hk.event = track;
            hk.getSessionId = getSessionId;
        }
        return {
            track,
            trackPageview,
            cleanup: () => {
                if (!active) return;
                active = false;
                dispose();
                if (config.bindToWindow) {
                    if (hk.event === track) delete hk.event;
                    if (hk.getSessionId === getSessionId) delete hk.getSessionId;
                }
                hk._bootstrapped = false;
            }
        };
    };

    if (navigator.webdriver === true || isTrackerBlocked(location.hostname, navigator.userAgent, navigator.doNotTrack, config.collectDnt, config.captureOnLocalhost) || isTrackingOptedOut(win)) {
        return bindHandle(noop, noop, noop);
    }

    const generateUUID = () => {
        if (crypto?.randomUUID) {
            return crypto.randomUUID();
        }
        return '10000000-1000-4000-8000-100000000000'.replace(/[018]/g, (value) => (Number(value) ^ (crypto.getRandomValues(new Uint8Array(1))[0]! & (15 >> (Number(value) / 4)))).toString(16));
    };

    let sessionId = '';
    let lastActive = 0;
    try {
        const [id, timestamp] = (win.sessionStorage.getItem(SESSION_KEY) ?? '').split('|');
        if (id && Date.now() - Number(timestamp) < SESSION_EXPIRY) {
            sessionId = id;
            lastActive = Number(timestamp);
        }
    } catch {
        // Storage or transport can be unavailable.
    }
    const resumedSession = !!sessionId;
    const refreshSessionId = () => {
        const now = Date.now();
        if (!sessionId || now - lastActive >= SESSION_EXPIRY) sessionId = generateUUID();
        lastActive = now;
        try {
            win.sessionStorage.setItem(SESSION_KEY, `${sessionId}|${now}`);
        } catch {
            // Storage or transport can be unavailable.
        }
    };
    refreshSessionId();
    const initialReferrer = document.referrer.split(/[?#]/, 1)[0];
    const initialHost = location.hostname;
    let awaitingActivation = prerenderDocument.prerendering === true || (document.visibilityState as string) === 'prerender';
    const readAttribution = () => {
        const params = new URLSearchParams(location.search);
        const value = (key: string) => params.get(key)?.trim() || null;
        const utm = (key: string) => value('utm_' + key);
        return {
            u_src: utm('source'),
            u_med: utm('medium'),
            u_cmp: utm('campaign'),
            u_trm: utm('term'),
            u_cnt: utm('content'),
            qr: value('hk_qr'),
            pc: config.enablePaidSignals ? params.getAll('gclid').some(Boolean) || params.getAll('msclkid').some(Boolean) : undefined
        };
    };
    let initialAttribution = awaitingActivation ? null : readAttribution();
    const pendingRequests: { request: PendingRequest; attempt: number; expires: number; due: number; network: boolean }[] = [];
    const pendingActivationRequests: PendingActivationRequest[] = [];
    const openingRequests: PendingRequest[] = [];
    let generation = 0;
    const removers: (() => void)[] = [];
    const on = (target: EventTarget, type: string, listener: EventListener, options?: boolean | AddEventListenerOptions) => {
        target.addEventListener(type, listener, options);
        removers.push(() => target.removeEventListener(type, listener, options));
    };
    let retryTimer: ReturnType<typeof setTimeout> | null = null;
    let lastPath = location.pathname;
    let documentPath: string | undefined = lastPath;
    const statusMarker = () => {
        const { hkStatus, 'hk-404': legacy } = document.documentElement.dataset;
        return /^[1-5]\d\d$/.test(hkStatus ?? '') ? Number(hkStatus) : legacy !== undefined ? 404 : 0;
    };
    let documentMarker = statusMarker();
    let lastPageviewPath = '';
    let lastPageviewAt = 0;
    let currentPageId = generateUUID();
    let pendingPageview = false;
    const visibleTimeEndpoint = config.visibleTimeEndpoint;
    let visibleTimeView: VisibleTimeView | null = null;
    let pageFrozen = false;

    const discardPending = () => {
        generation++;
        openingRequests.length = 0;
        visibleTimeView = null;
        pendingPageview = false;
        pendingActivationRequests.length = 0;
        pendingRequests.length = 0;
        if (retryTimer !== null) {
            clearTimeout(retryTimer);
            retryTimer = null;
        }
    };
    hk._discardPending = discardPending;

    const canMeasure = () => {
        if (!isTrackingOptedOut(win) && (config.collectDnt || navigator.doNotTrack !== '1')) return true;
        discardPending();
        return false;
    };

    // Beacon cannot prevent the browser from putting the current query in Referer.
    const canSendBeacon = () => typeof navigator.sendBeacon === 'function' && !config.disableBeacon && !location.search;

    const resumeVisibleTime = () => {
        if (visibleTimeView && !pageFrozen && document.visibilityState === 'visible') {
            visibleTimeView.startedAt ??= win.performance.now();
        }
    };

    const checkpointVisibleTime = (final: boolean) => {
        const view = visibleTimeView;
        if (!view || !visibleTimeEndpoint) {
            return;
        }
        if (!canMeasure()) return;
        if (view.startedAt !== null) {
            view.elapsedMs += win.performance.now() - view.startedAt;
            view.startedAt = null;
        }
        if (final) {
            visibleTimeView = null;
        }
        const ms = Math.min(MAX_VISIBLE_TIME_MS, Math.floor(view.elapsedMs));
        if (ms === view.sentMs || (!final && view.checkpoints >= 2)) {
            return;
        }
        view.sentMs = ms;
        view.checkpoints++;

        // A string body sends JSON as CORS-safelisted plain text without a preflight.
        const body = JSON.stringify({ pid: currentPageId, ms });
        if (canSendBeacon() && navigator.sendBeacon(visibleTimeEndpoint, body)) {
            return;
        }
        fetch(visibleTimeEndpoint, { method: 'POST', body, keepalive: true, credentials: 'omit', referrerPolicy: 'no-referrer' }).catch(noop);
    };

    const queueActivationRequest = (request: PendingActivationRequest) => {
        pendingActivationRequests.push(request);
        if (pendingActivationRequests.length > MAX_PENDING_ACTIVATION_REQUESTS) {
            pendingActivationRequests.splice(0, pendingActivationRequests.length - MAX_PENDING_ACTIVATION_REQUESTS);
        }
    };

    const scheduleFlush = () => {
        if (retryTimer !== null) clearTimeout(retryTimer);
        retryTimer = pendingRequests.length ? setTimeout(flushQueue, Math.max(0, Math.min(...pendingRequests.map((item) => item.due)) - Date.now())) : null;
    };

    const flushQueue = (event?: Event) => {
        const now = Date.now();
        for (const item of pendingRequests.splice(0)) {
            if (now >= item.expires || !canMeasure()) continue;
            // Lifecycle events can expedite the first network retry, never a server backoff.
            if (now < item.due && !(event && item.network && item.attempt === 1)) {
                pendingRequests.push(item);
            } else {
                sendRequest(item.request, item.attempt, item.expires);
            }
        }
        scheduleFlush();
    };

    const sendRequest = (request: PendingRequest, attempt = 0, expires = Date.now() + RETRY_LIFETIME_MS) => {
        if (!active || !canMeasure()) {
            return;
        }
        // A fetch may fail after the visitor has blocked and re-enabled tracking.
        const sentGeneration = generation;
        const headers = { 'Content-Type': 'application/json' };

        if (canSendBeacon()) {
            const blob = new Blob([request.body], { type: 'application/json' });
            if (navigator.sendBeacon(request.endpoint, blob)) {
                return;
            }
        }

        const retry = (response?: Response) => {
            if (!active || sentGeneration !== generation || attempt >= MAX_RETRIES || !canMeasure()) return;
            const now = Date.now();
            let due = now + RETRY_DELAY_MS * 2 ** attempt;
            const after = response?.headers.get('Retry-After');
            if (after) {
                const until = /^\d+$/.test(after) ? now + Number(after) * 1000 : Date.parse(after);
                if (until > due) due = until;
            }
            if (due >= expires) return;
            if (pendingRequests.length >= MAX_PENDING_REQUESTS) pendingRequests.shift();
            pendingRequests.push({ request, attempt: attempt + 1, expires, due, network: !response });
            scheduleFlush();
        };

        fetch(request.endpoint, {
            method: 'POST',
            body: request.body,
            headers,
            keepalive: true,
            credentials: 'omit',
            referrerPolicy: 'no-referrer'
        }).then(
            (response) => {
                if (response.status === 408 || response.status === 429 || response.status >= 500) retry(response);
            },
            () => retry()
        );
    };

    let handshake: ReturnType<typeof setTimeout> | undefined;
    const finishHandshake = () => {
        clearTimeout(handshake);
        handshake = undefined;
        for (const request of openingRequests.splice(0)) {
            const payload = JSON.parse(request.body);
            payload['session_id' in payload ? 'session_id' : 'sid'] = sessionId;
            request.body = JSON.stringify(payload);
            sendRequest(request);
        }
    };
    try {
        if (win.BroadcastChannel) {
            const channel = new win.BroadcastChannel('hk-session:' + config.pageEndpoint);
            removers.push(() => {
                clearTimeout(handshake);
                channel.close();
            });
            const validId = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(value);
            channel.onmessage = ({ data }) => {
                if (!canMeasure() || awaitingActivation) return;
                if (validId(data?.request) && Date.now() - lastActive < SESSION_EXPIRY) {
                    // Simultaneous opens agree on a candidate while established tabs take precedence.
                    if (handshake !== undefined && data.request < sessionId) {
                        sessionId = data.request;
                        refreshSessionId();
                    }
                    channel.postMessage(handshake === undefined ? sessionId : { candidate: sessionId });
                } else if (handshake !== undefined && validId(data?.candidate) && data.candidate < sessionId) {
                    sessionId = data.candidate;
                    refreshSessionId();
                } else if (handshake !== undefined && validId(data)) {
                    sessionId = data;
                    refreshSessionId();
                    finishHandshake();
                }
            };
            if (!resumedSession) {
                handshake = setTimeout(finishHandshake, 40);
                channel.postMessage({ request: sessionId });
                on(win, 'pagehide', finishHandshake);
            }
        }
    } catch {
        finishHandshake();
    }
    const sendJson = (endpoint: string, payload: object) => {
        const request = { endpoint, body: JSON.stringify(payload) };
        if (handshake !== undefined) {
            openingRequests.push(request);
            if (openingRequests.length >= MAX_PENDING_REQUESTS) finishHandshake();
        } else {
            sendRequest(request);
        }
    };

    const currentReferrer = () => {
        if (lastPath !== location.pathname) {
            return `${location.origin}${lastPath}`;
        }
        return initialReferrer || null;
    };

    const emitEvent = (name: string, properties: EventProperties = {}) => {
        if (!active || !canMeasure()) return;
        refreshSessionId();
        const payload: EventPayload = {
            n: name,
            p: properties,
            r: currentReferrer(),
            sid: sessionId,
            path: location.pathname || '/',
            ua: navigator.userAgent,
            tsrc: config.trackerSource,
            tv: config.trackerVersion
        };
        if (awaitingActivation) {
            queueActivationRequest({ kind: 'event', endpoint: config.eventEndpoint, payload: JSON.parse(JSON.stringify(payload)) as EventPayload });
            return;
        }
        sendJson(config.eventEndpoint, payload);
    };

    if (config.webVitalsBundleUrl) {
        const context: WebVitalsTrackerContext = {
            emit: (payload) => {
                if (!active || !canMeasure()) return;
                if (awaitingActivation) {
                    queueActivationRequest({ kind: 'web-vital', endpoint: config.webVitalsEndpoint, payload: { ...payload } });
                    return;
                }
                sendJson(config.webVitalsEndpoint, payload);
            },
            getPath: () => location.pathname || '/',
            get sessionId() {
                return sessionId;
            },
            pageId: () => currentPageId,
            trackerSource: config.trackerSource,
            trackerVersion: config.trackerVersion,
            userAgent: navigator.userAgent
        };
        hk._webVitals = context;
        removers.push(() => {
            if (hk._webVitals === context) delete hk._webVitals;
        });
        loadWebVitalsBundle(win, config.webVitalsBundleUrl);
    }

    const sendPageViewNow = () => {
        const currentPath = location.pathname;
        const now = Date.now();

        if (!canMeasure()) return;
        refreshSessionId();

        if (currentPath === lastPageviewPath && now - lastPageviewAt < DUPLICATE_PAGEVIEW_WINDOW_MS) {
            lastPath = currentPath;
            return;
        }

        const referrer = currentReferrer();
        const isUnique = lastPath === currentPath && referrer ? new URL(referrer, location.href).hostname !== initialHost : false;
        if (initialAttribution === null) {
            initialAttribution = readAttribution();
        }

        checkpointVisibleTime(true);
        currentPageId = generateUUID();
        const marker = statusMarker();
        const initial = documentPath === currentPath;
        const status = initial ? marker || (win.performance.getEntriesByType?.('navigation')?.[0] as PerformanceNavigationTiming | undefined)?.responseStatus : marker !== documentMarker ? marker : 0;
        if (initial) documentMarker = marker;
        else if (marker !== documentMarker) documentMarker = 0;
        const payload = {
            path: currentPath,
            sc: status && status >= 400 && status <= 599 && Number.isInteger(status) ? status : undefined,
            referrer: referrer || null,
            ua: navigator.userAgent,
            vp_w: win.innerWidth,
            vp_h: win.innerHeight,
            sc_w: screen.width,
            sc_h: screen.height,
            lang: navigator.language,
            ...initialAttribution,
            unique: Boolean(isUnique),
            session_id: sessionId,
            page_id: currentPageId,
            tsrc: config.trackerSource,
            tv: config.trackerVersion
        };
        documentPath = undefined;
        sendJson(config.pageEndpoint, payload);
        if (visibleTimeEndpoint) {
            visibleTimeView = { startedAt: null, elapsedMs: 0, sentMs: -1, checkpoints: 0 };
            resumeVisibleTime();
        }

        lastPageviewPath = currentPath;
        lastPageviewAt = now;
        lastPath = currentPath;
    };

    const sendPageView = () => {
        if (!active) {
            return;
        }
        if (documentPath !== location.pathname) documentPath = undefined;
        if (awaitingActivation) {
            pendingPageview = canMeasure();
            return;
        }
        sendPageViewNow();
    };

    const activate = () => {
        if (!awaitingActivation) {
            return;
        }
        awaitingActivation = false;
        if (!canMeasure()) return;
        initialAttribution = readAttribution();
        lastPath = location.pathname;
        if (pendingPageview) {
            pendingPageview = false;
            sendPageViewNow();
        }
        const requests = pendingActivationRequests.splice(0, pendingActivationRequests.length);
        for (const request of requests) {
            if (request.kind === 'event') {
                sendJson(request.endpoint, {
                    ...request.payload,
                    r: currentReferrer(),
                    path: location.pathname || '/'
                });
                continue;
            }
            sendJson(request.endpoint, {
                ...request.payload,
                p: location.pathname || '/',
                pid: currentPageId
            });
        }
    };

    if (prerenderDocument.prerendering === true) {
        const handlePrerenderActivation = () => {
            if (!awaitingActivation || prerenderDocument.prerendering === true) {
                return;
            }
            activate();
        };
        on(document, 'prerenderingchange', handlePrerenderActivation, { once: true });
    } else if ((document.visibilityState as string) === 'prerender') {
        const handleLegacyPrerenderActivation = () => {
            if (!awaitingActivation || document.visibilityState !== 'visible') {
                return;
            }
            activate();
        };
        on(document, 'visibilitychange', handleLegacyPrerenderActivation);
    }

    let historyUrl = location.href;
    const onNavigation = () => {
        if (location.href === historyUrl) return;
        historyUrl = location.href;
        sendPageView();
    };

    const patchHistoryMethod = (method: HistoryMethod) => {
        const original = history[method];
        const patched = function patchedHistory(this: History, ...args: Parameters<History[HistoryMethod]>) {
            original.apply(this, args);
            onNavigation();
        };
        history[method] = patched;
        removers.push(() => {
            if (history[method] === patched) {
                history[method] = original;
            }
        });
    };

    if (!config.disableSpaTracking) {
        patchHistoryMethod('pushState');
        patchHistoryMethod('replaceState');

        on(win, 'popstate', onNavigation);
        on(win, 'hashchange', onNavigation);
    }

    const handleVisibilityFlush = (event: Event) => {
        if (document.visibilityState === 'hidden') {
            flushQueue(event);
        }
    };
    on(win, 'online', flushQueue);
    on(win, 'pagehide', flushQueue);
    on(document, 'visibilitychange', handleVisibilityFlush);

    if (visibleTimeEndpoint) {
        on(document, 'visibilitychange', () => {
            if (document.visibilityState === 'visible') {
                resumeVisibleTime();
            } else {
                checkpointVisibleTime(false);
            }
        });
        on(win, 'pagehide', (event) => {
            pageFrozen = true;
            checkpointVisibleTime(!(event as PageTransitionEvent).persisted);
        });
        on(win, 'pageshow', (event) => {
            if ((event as PageTransitionEvent).persisted) {
                pageFrozen = false;
                resumeVisibleTime();
            }
        });
    }

    if (config.capturePageviews) {
        sendPageView();
    }

    // Flush a pending BroadcastChannel handshake before user interactions that may navigate immediately.
    const emitInteraction: EventSender = (name, properties) => {
        if (handshake !== undefined) finishHandshake();
        emitEvent(name, properties);
    };
    bindAutoTracking(document, () => new URL(location.href), config, emitInteraction, on);

    const track: EventSender = (name, properties) => emitEvent(name, properties ?? {});
    const currentSessionId = () => (active && !awaitingActivation && canMeasure() ? sessionId : undefined);
    return bindHandle(track, sendPageView, currentSessionId, () => {
        discardPending();
        if (hk._discardPending === discardPending) delete hk._discardPending;
        for (const remove of removers.splice(0, removers.length)) {
            remove();
        }
    });
}

export function bootstrapTracker(win: HitKeepWindow = window): void {
    const scriptEl = resolveTrackerScript(win.document);
    if (!scriptEl) {
        return;
    }

    const options = readTrackerOptions(scriptEl);
    const scriptUrl = new URL(scriptEl.src, win.location.href);
    createTracker(win, {
        ...options,
        ...resolveTrackerEndpoints(scriptUrl, options.enableWebVitals, options.enableVisibleTime),
        capturePageviews: true,
        captureOnLocalhost: false,
        bindToWindow: true
    });
}

function resolveTrackerScript(document: Document): HTMLScriptElement | null {
    const currentScript = document.currentScript;
    if (currentScript instanceof HTMLScriptElement) {
        return currentScript;
    }

    const script = document.querySelector('script[src*="hk.js"]');
    return script instanceof HTMLScriptElement ? script : null;
}

function emitMarkedEvent(marker: Element, emit: EventSender): void {
    const name = marker.getAttribute('data-hk-event') ?? marker.getAttribute('data-hitkeep-event');
    if (name && /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(name)) {
        emit(name);
    }
}

function findFormMarker(form: HTMLFormElement, submitter?: Element | null): Element | null {
    return submitter?.closest(EXPLICIT_TRACKING_SELECTORS) ?? form.closest(EXPLICIT_TRACKING_SELECTORS);
}

function findClickMarker(target: Element): Element | null {
    const marker = target.closest(EXPLICIT_TRACKING_SELECTORS);
    return marker?.contains(target.closest('form')) ? null : marker;
}

function shouldDeferNamedClick(target: Element): boolean {
    const clicked = target.closest(CLICK_CONTROL_SELECTORS);
    const label = clicked instanceof HTMLLabelElement ? clicked : null;
    const control = label ? label.control : clicked;
    // A submit button's event comes from submission, even when activated by a label.
    if ((control instanceof HTMLButtonElement || control instanceof HTMLInputElement) && control.form !== null && (control.type === 'submit' || control.type === 'image')) {
        return true;
    }
    // A label forwards a second click to its control, which can already record the event.
    return label !== null && control !== null && !control.matches(':disabled') && findClickMarker(control) !== null;
}

function bindAutoTracking(document: Document, getCurrentUrl: () => URL, options: TrackerOptions, emitEvent: EventSender, on: ListenerRegistrar): void {
    const { enableDeclarativeEvents, disableFormTracking } = options;
    const trackLinks = !options.disableOutboundTracking || !options.disableDownloadTracking || options.telClicks || options.mailtoClicks;
    if (trackLinks || enableDeclarativeEvents) {
        const handleLinkInteraction = (event: MouseEvent) => {
            if ((event.type === 'click' && event.button !== 0) || (event.type === 'auxclick' && event.button !== 1)) {
                return;
            }

            const target = event.target;
            if (!(target instanceof Element)) {
                return;
            }

            if (enableDeclarativeEvents) {
                const marker = findClickMarker(target);
                if (marker) {
                    if (event.type === 'click' ? !shouldDeferNamedClick(target) : target.closest(LINK_SELECTORS)) {
                        emitMarkedEvent(marker, emitEvent);
                    }
                    return;
                }
                if (!trackLinks) {
                    return;
                }
            }

            const link = target.closest(LINK_SELECTORS);
            if (!(link instanceof HTMLAnchorElement || link instanceof HTMLAreaElement)) {
                return;
            }

            const trackedEvent = classifyLinkEvent(link, getCurrentUrl(), options);
            if (!trackedEvent) {
                return;
            }

            if (trackedEvent.name === 'outbound_click' && options.disableOutboundTracking) {
                return;
            }

            if (trackedEvent.name === 'file_download' && options.disableDownloadTracking) {
                return;
            }

            emitEvent(trackedEvent.name, trackedEvent.properties);
        };

        on(document, 'click', handleLinkInteraction as EventListener, true);
        on(document, 'auxclick', handleLinkInteraction as EventListener, true);
    }

    if (!disableFormTracking || enableDeclarativeEvents) {
        const handleFormSubmit = (event: Event) => {
            const target = event.target;
            if (!(target instanceof HTMLFormElement)) {
                return;
            }

            const candidate = (event as SubmitEvent).submitter;
            const submitter = candidate instanceof Element ? candidate : null;
            const marker = findFormMarker(target, submitter);
            if (marker) {
                if (enableDeclarativeEvents) {
                    emitMarkedEvent(marker, emitEvent);
                }
                return;
            }
            if (disableFormTracking) {
                return;
            }
            const trackedEvent = formSubmitEvent(target, getCurrentUrl());
            if (!trackedEvent) {
                return;
            }

            emitEvent(trackedEvent.name, trackedEvent.properties);
        };

        on(document, 'submit', handleFormSubmit, true);
    }
}
