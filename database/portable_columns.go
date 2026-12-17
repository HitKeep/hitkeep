package database

// PortableAnalyticsColumns is the v1 analytics projection shared by migration and
// offline exports. site_id comes from the authorized scope, never from a file.
func PortableAnalyticsColumns() map[string]string {
	return map[string]string{
		"hits":                            "id, session_id, page_id, timestamp, path, hostname, referrer, user_agent, viewport_width, viewport_height, screen_width, screen_height, language, is_unique, country_code, utm_source, utm_medium, utm_campaign, utm_term, utm_content, region, city, provider, asn, asn_org, qr_code_id, paid_click, device_type, browser, status_code",
		"events":                          "id, session_id, name, properties, timestamp",
		"web_vitals":                      "id, session_id, page_id, metric, metric_id, value, rating, path, navigation_type, timestamp, tracker_source, tracker_version",
		"page_visible_time":               "page_id, visible_ms",
		"ai_fetches":                      "id, timestamp, assistant_name, assistant_family, path, hostname, status_code, content_type, resource_type, response_ms, bytes_served, user_agent, assistant_category",
		"goals":                           "id, name, type, value, created_at",
		"funnels":                         "id, name, steps, created_at",
		"qr_code_opens":                   "id, qr_code_id, timestamp, referrer, user_agent, country_code, region, city, provider, asn, asn_org",
		"imported_traffic_daily":          "import_id, date, visitors, visits, pageviews, bounces, visit_duration, source_file",
		"imported_dimension_daily":        "import_id, date, dimension, name, detail, visitors, visits, pageviews, bounces, visit_duration, events, entrances, exits, source_file",
		"imported_event_daily":            "import_id, date, event_name, path, link_url, visitors, events, source_file",
		"imported_event_dimensions_daily": "import_id, date, event_name, dimension, name, detail, visitors, events, source_file",
		"imported_event_properties_daily": "import_id, date, event_name, property_key, property_value, visitors, events, source_file",
		"imported_ga4_views_daily":        "import_id, date, views",
	}
}
