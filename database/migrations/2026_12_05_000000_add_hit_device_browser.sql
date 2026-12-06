CREATE OR REPLACE MACRO hk_browser(ua) AS CASE
        WHEN ua IS NULL OR regexp_full_match(ua, '[\p{Z}\x09-\x0D\x{85}]*') THEN '(Unknown)'
        WHEN contains(lower(ua), 'fban/') OR contains(lower(ua), 'fbav/') THEN 'Facebook'
        WHEN contains(lower(ua), 'instagram') THEN 'Instagram'
        WHEN contains(lower(ua), 'musical_ly') OR contains(lower(ua), 'tiktok') OR contains(lower(ua), 'bytedancewebview') THEN 'TikTok'
        WHEN contains(lower(ua), 'twitter') THEN 'Twitter'
        WHEN contains(lower(ua), 'linkedinapp') THEN 'LinkedIn'
        WHEN contains(lower(ua), 'micromessenger') THEN 'WeChat'
        WHEN contains(lower(ua), ' line/') THEN 'Line'
        WHEN contains(lower(ua), 'gsa/') THEN 'GSA'
        WHEN contains(lower(ua), 'duckduckgo/') THEN 'DuckDuckGo'
        WHEN contains(lower(ua), 'ecosia') THEN 'Ecosia'
        WHEN contains(lower(ua), 'whale/') THEN 'Whale'
        WHEN contains(lower(ua), 'qqbrowser/') THEN 'QQBrowser'
        WHEN contains(lower(ua), 'quark/') THEN 'Quark'
        WHEN contains(lower(ua), 'ucbrowser/') OR contains(lower(ua), 'ubrowser/') THEN 'UCBrowser'
        WHEN contains(lower(ua), 'miuibrowser/') THEN 'MIUI Browser'
        WHEN contains(lower(ua), 'huaweibrowser/') THEN 'Huawei Browser'
        WHEN contains(lower(ua), 'vivobrowser/') THEN 'Vivo Browser'
        WHEN contains(lower(ua), '360se/') OR contains(lower(ua), '360browser/') OR contains(lower(ua), 'qihu') THEN '360'
        WHEN contains(lower(ua), 'avast/') OR contains(lower(ua), 'avastsecurebrowser') THEN 'Avast Secure Browser'
        WHEN contains(lower(ua), 'avg/') OR contains(lower(ua), 'avgsecurebrowser') THEN 'AVG Secure Browser'
        WHEN contains(lower(ua), 'silk/') THEN 'Silk'
        WHEN contains(lower(ua), 'edg/') OR contains(lower(ua), 'edga/') OR contains(lower(ua), 'edgios/') THEN 'Edge'
        WHEN contains(lower(ua), 'opt/') THEN 'Opera Touch'
        WHEN contains(lower(ua), 'opgx/') THEN 'Opera GX'
        WHEN contains(lower(ua), 'opr/') OR contains(lower(ua), 'opera') THEN 'Opera'
        WHEN contains(lower(ua), 'brave') THEN 'Brave'
        WHEN contains(lower(ua), 'vivaldi') THEN 'Vivaldi'
        WHEN contains(lower(ua), 'samsungbrowser') THEN 'Samsung Internet'
        WHEN contains(lower(ua), 'yabrowser/') THEN 'Yandex'
        WHEN contains(lower(ua), 'electron/') THEN 'Electron'
        WHEN contains(lower(ua), '; wv)') AND (contains(lower(ua), 'chrome/') OR contains(lower(ua), 'crios/')) THEN 'Chrome WebView'
        WHEN (contains(lower(ua), 'firefox/') OR contains(lower(ua), 'fxios/')) AND contains(lower(ua), 'mobile') THEN 'Mobile Firefox'
        WHEN contains(lower(ua), 'firefox/') OR contains(lower(ua), 'fxios/') THEN 'Firefox'
        WHEN (contains(lower(ua), 'chrome/') OR contains(lower(ua), 'crios/')) AND contains(lower(ua), 'mobile') THEN 'Mobile Chrome'
        WHEN contains(lower(ua), 'chrome/') OR contains(lower(ua), 'crios/') THEN 'Chrome'
        WHEN contains(lower(ua), 'safari/') AND contains(lower(ua), 'mobile') THEN 'Mobile Safari'
        WHEN contains(lower(ua), 'safari/') THEN 'Safari'
        WHEN contains(lower(ua), 'trident') OR contains(lower(ua), 'msie') THEN 'IE'
        WHEN contains(lower(ua), 'android') THEN 'Android Browser'
        WHEN contains(lower(ua), 'webkit') THEN 'WebKit'
        ELSE '(Other)'
    END;

CREATE OR REPLACE MACRO hk_device(viewport_width) AS (
        CASE
            WHEN viewport_width IS NOT NULL AND viewport_width < 576 THEN 'Mobile'
            WHEN viewport_width IS NOT NULL AND viewport_width < 992 THEN 'Tablet'
            ELSE 'Desktop'
        END
    ), (ua, viewport_width) AS (CASE
        WHEN contains(lower(ua), 'ipad')
            OR contains(lower(ua), 'tablet')
            OR contains(lower(ua), 'playbook')
            OR (contains(lower(ua), 'silk/') AND NOT contains(lower(ua), 'mobile'))
            OR contains(lower(ua), 'kindle')
            OR contains(lower(ua), 'sm-t')
            OR contains(lower(ua), 'sm-x')
            OR contains(lower(ua), 'gt-p')
            OR contains(lower(ua), 'nexus 7')
            OR contains(lower(ua), 'nexus 9')
            OR contains(lower(ua), 'nexus 10')
            OR contains(lower(ua), 'lenovo tab')
            OR contains(lower(ua), 'mediapad')
            OR contains(lower(ua), 'matepad')
            OR (contains(lower(ua), 'android') AND NOT contains(lower(ua), 'mobile'))
        THEN 'Tablet'
        WHEN contains(lower(ua), 'mobile')
            OR contains(lower(ua), 'iphone')
            OR contains(lower(ua), 'ipod')
            OR contains(lower(ua), 'android')
            OR contains(lower(ua), 'windows phone')
            OR contains(lower(ua), 'iemobile')
            OR contains(lower(ua), 'opera mini')
            OR contains(lower(ua), 'opera mobi')
            OR contains(lower(ua), 'blackberry')
            OR contains(lower(ua), 'bb10')
            OR contains(lower(ua), 'webos')
            OR contains(lower(ua), 'fennec')
            OR contains(lower(ua), 'crios/')
            OR contains(lower(ua), 'fxios/')
            OR contains(lower(ua), 'edgios/')
        THEN 'Mobile'
        WHEN contains(lower(ua), 'windows nt')
            OR contains(lower(ua), 'macintosh')
            OR contains(lower(ua), 'mac os x')
            OR contains(lower(ua), 'x11')
            OR contains(lower(ua), 'cros')
            OR contains(lower(ua), 'linux')
            OR contains(lower(ua), 'freebsd')
            OR contains(lower(ua), 'openbsd')
        THEN 'Desktop'
        ELSE CASE
            WHEN viewport_width IS NOT NULL AND viewport_width < 576 THEN 'Mobile'
            WHEN viewport_width IS NOT NULL AND viewport_width < 992 THEN 'Tablet'
            ELSE 'Desktop'
        END
    END);

ALTER TABLE hits ADD COLUMN IF NOT EXISTS device_type VARCHAR;
ALTER TABLE hits ADD COLUMN IF NOT EXISTS browser VARCHAR;

UPDATE hits SET device_type = hk_device(user_agent, viewport_width) WHERE device_type IS NULL;
UPDATE hits SET browser = hk_browser(user_agent) WHERE browser IS NULL;
