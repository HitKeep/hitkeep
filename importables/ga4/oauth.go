package ga4

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2/google"
	"golang.org/x/sync/errgroup"

	json "hitkeep/jsonapi"
)

const (
	ReadOnlyScope   = "https://www.googleapis.com/auth/analytics.readonly"
	defaultAdminAPI = "https://analyticsadmin.googleapis.com/v1beta"
	defaultDataAPI  = "https://analyticsdata.googleapis.com/v1beta"

	maxImportSpanDays = 1830 // ~5 years
	maxReportRows     = 50000
	reportPageSize    = 10000
	maxGA4RespBody    = 8 << 20
)

var (
	ErrOAuthUnauthorized = errors.New("authorization for Google Analytics expired or was denied")
	ErrOAuthNotFound     = errors.New("GA4 property not found")
	ErrOAuthQuota        = errors.New("quota exceeded for the Google Analytics API, retry later")
)

type OAuthConfig struct {
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	AdminBaseURL string
	DataBaseURL  string
	HTTPClient   *http.Client
}

type OAuthClient struct {
	clientID     string
	clientSecret string
	authURL      string
	tokenURL     string
	adminBaseURL string
	dataBaseURL  string
	httpClient   *http.Client
}

type OAuthToken struct {
	AccessToken string
	ExpiresAt   time.Time
}

type PropertySummary struct {
	PropertyID  string `json:"property_id"`
	DisplayName string `json:"display_name"`
	AccountName string `json:"account_name"`
}

type WebStream struct {
	StreamID    string `json:"stream_id"`
	DisplayName string `json:"display_name"`
	DefaultURI  string `json:"default_uri"`
	Host        string `json:"host"`
}

type PropertyDetails struct {
	PropertyID  string      `json:"property_id"`
	DisplayName string      `json:"display_name"`
	TimeZone    string      `json:"time_zone"`
	Streams     []WebStream `json:"streams"`
}

type ImportParams struct {
	PropertyID string `json:"property_id"`
	Host       string `json:"host"`
	From       string `json:"from"`
	To         string `json:"to"`
}

type DailyTraffic struct {
	Date          time.Time
	Visitors      int64
	Visits        int64
	Pageviews     int64
	Bounces       int64
	VisitDuration int64
}

type DailyDimension struct {
	Date          time.Time
	Dimension     string
	Name          string
	Visitors      int64
	Visits        int64
	Pageviews     int64
	Bounces       int64
	VisitDuration int64
}

type OAuthImportData struct {
	Traffic    []DailyTraffic
	Dimensions []DailyDimension
	Warnings   []string
}

func NewOAuthClient(cfg OAuthConfig) *OAuthClient {
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &OAuthClient{
		clientID:     strings.TrimSpace(cfg.ClientID),
		clientSecret: strings.TrimSpace(cfg.ClientSecret),
		authURL:      cmp.Or(strings.TrimSpace(cfg.AuthURL), google.Endpoint.AuthURL),
		tokenURL:     cmp.Or(strings.TrimSpace(cfg.TokenURL), google.Endpoint.TokenURL),
		adminBaseURL: strings.TrimRight(cmp.Or(strings.TrimSpace(cfg.AdminBaseURL), defaultAdminAPI), "/"),
		dataBaseURL:  strings.TrimRight(cmp.Or(strings.TrimSpace(cfg.DataBaseURL), defaultDataAPI), "/"),
		httpClient:   client,
	}
}

func (c *OAuthClient) AuthCodeURL(state, redirectURL string) (string, error) {
	if c.clientID == "" || strings.TrimSpace(state) == "" || strings.TrimSpace(redirectURL) == "" {
		return "", errors.New("GA4 OAuth client is not configured")
	}
	parsed, err := url.Parse(c.authURL)
	if err != nil {
		return "", err
	}
	q := parsed.Query()
	q.Set("client_id", c.clientID)
	q.Set("redirect_uri", strings.TrimSpace(redirectURL))
	q.Set("response_type", "code")
	q.Set("scope", ReadOnlyScope)
	q.Set("access_type", "online")
	q.Set("prompt", "select_account consent")
	q.Set("state", strings.TrimSpace(state))
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

func (c *OAuthClient) ExchangeCode(ctx context.Context, code, redirectURL string) (OAuthToken, error) {
	if c.clientID == "" || c.clientSecret == "" || strings.TrimSpace(code) == "" || strings.TrimSpace(redirectURL) == "" {
		return OAuthToken{}, errors.New("GA4 OAuth exchange requires credentials and code")
	}
	form := url.Values{
		"code":          {strings.TrimSpace(code)},
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret},
		"redirect_uri":  {strings.TrimSpace(redirectURL)},
		"grant_type":    {"authorization_code"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return OAuthToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return OAuthToken{}, fmt.Errorf("exchange Google Analytics authorization code: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10+1))
	if err != nil || len(body) > 64<<10 || resp.StatusCode != http.StatusOK {
		return OAuthToken{}, ErrOAuthUnauthorized
	}
	var payload struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		TokenType   string `json:"token_type"`
		Scope       string `json:"scope"`
	}
	if json.Unmarshal(body, &payload) != nil || strings.TrimSpace(payload.AccessToken) == "" {
		return OAuthToken{}, ErrOAuthUnauthorized
	}
	if payload.Scope != "" && !slices.Contains(strings.Fields(payload.Scope), ReadOnlyScope) {
		return OAuthToken{}, ErrOAuthUnauthorized
	}
	ttl := time.Duration(payload.ExpiresIn) * time.Second
	if ttl <= 0 || ttl > time.Hour {
		ttl = 55 * time.Minute
	}
	return OAuthToken{
		AccessToken: payload.AccessToken,
		ExpiresAt:   time.Now().UTC().Add(ttl),
	}, nil
}

func (c *OAuthClient) ListProperties(ctx context.Context, accessToken string) ([]PropertySummary, error) {
	var out []PropertySummary
	seen := make(map[string]bool)
	pageToken := ""
	for range 5 {
		endpoint := c.adminBaseURL + "/accountSummaries?pageSize=200"
		if pageToken != "" {
			endpoint += "&pageToken=" + url.QueryEscape(pageToken)
		}
		var payload struct {
			AccountSummaries []struct {
				DisplayName       string `json:"displayName"`
				PropertySummaries []struct {
					Property    string `json:"property"`
					DisplayName string `json:"displayName"`
				} `json:"propertySummaries"`
			} `json:"accountSummaries"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := c.getJSON(ctx, accessToken, endpoint, &payload); err != nil {
			return nil, err
		}
		for _, account := range payload.AccountSummaries {
			for _, prop := range account.PropertySummaries {
				id := strings.TrimPrefix(strings.TrimSpace(prop.Property), "properties/")
				if !numericID.MatchString(id) || seen[id] {
					continue
				}
				seen[id] = true
				out = append(out, PropertySummary{
					PropertyID:  id,
					DisplayName: cmp.Or(strings.TrimSpace(prop.DisplayName), "Property "+id),
					AccountName: strings.TrimSpace(account.DisplayName),
				})
			}
		}
		if payload.NextPageToken == "" {
			break
		}
		pageToken = payload.NextPageToken
	}
	slices.SortFunc(out, func(a, b PropertySummary) int {
		if d := cmp.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); d != 0 {
			return d
		}
		return cmp.Compare(a.PropertyID, b.PropertyID)
	})
	return out, nil
}

func (c *OAuthClient) GetPropertyDetails(ctx context.Context, accessToken, propertyID string) (PropertyDetails, error) {
	propertyID = strings.TrimSpace(propertyID)
	if !numericID.MatchString(propertyID) {
		return PropertyDetails{}, errors.New("provide a numeric GA4 property ID")
	}
	var prop struct {
		DisplayName string `json:"displayName"`
		TimeZone    string `json:"timeZone"`
	}
	if err := c.getJSON(ctx, accessToken, c.adminBaseURL+"/properties/"+propertyID, &prop); err != nil {
		return PropertyDetails{}, err
	}
	var streamsPayload struct {
		DataStreams []struct {
			Name          string `json:"name"`
			Type          string `json:"type"`
			DisplayName   string `json:"displayName"`
			WebStreamData *struct {
				DefaultURI string `json:"defaultUri"`
			} `json:"webStreamData"`
		} `json:"dataStreams"`
	}
	if err := c.getJSON(ctx, accessToken, c.adminBaseURL+"/properties/"+propertyID+"/dataStreams?pageSize=50", &streamsPayload); err != nil {
		return PropertyDetails{}, err
	}
	var streams []WebStream
	for _, stream := range streamsPayload.DataStreams {
		if stream.Type != "WEB_DATA_STREAM" {
			continue
		}
		parts := strings.Split(stream.Name, "/")
		streamID := parts[len(parts)-1]
		defaultURI := ""
		host := ""
		if stream.WebStreamData != nil {
			defaultURI = strings.TrimSpace(stream.WebStreamData.DefaultURI)
			if parsed, err := url.Parse(defaultURI); err == nil {
				host = strings.ToLower(parsed.Hostname())
			}
		}
		streams = append(streams, WebStream{
			StreamID:    streamID,
			DisplayName: cmp.Or(strings.TrimSpace(stream.DisplayName), host, streamID),
			DefaultURI:  defaultURI,
			Host:        host,
		})
	}
	return PropertyDetails{
		PropertyID:  propertyID,
		DisplayName: cmp.Or(strings.TrimSpace(prop.DisplayName), "Property "+propertyID),
		TimeZone:    cmp.Or(strings.TrimSpace(prop.TimeZone), "UTC"),
		Streams:     streams,
	}, nil
}

func (p ImportParams) Validate(now time.Time) (time.Time, time.Time, error) {
	if !numericID.MatchString(strings.TrimSpace(p.PropertyID)) {
		return time.Time{}, time.Time{}, errors.New("provide a numeric GA4 property ID")
	}
	if host := strings.TrimSpace(strings.ToLower(p.Host)); host != "" && !validHost(host) {
		return time.Time{}, time.Time{}, errors.New("provide a valid hostname without scheme or path")
	}
	from, err := time.Parse(time.DateOnly, strings.TrimSpace(p.From))
	if err != nil || from.Year() < 2015 {
		return time.Time{}, time.Time{}, errors.New("provide a valid start date (YYYY-MM-DD)")
	}
	to, err := time.Parse(time.DateOnly, strings.TrimSpace(p.To))
	if err != nil || to.Before(from) {
		return time.Time{}, time.Time{}, errors.New("end date must be on or after start date")
	}
	if to.Sub(from) > time.Duration(maxImportSpanDays)*24*time.Hour {
		return time.Time{}, time.Time{}, errors.New("choose a date range of up to 5 years per import")
	}
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	if to.After(today) {
		return time.Time{}, time.Time{}, errors.New("end date cannot be in the future")
	}
	return from, to, nil
}

type ga4DimensionSpec struct {
	ga4Name   string
	hkName    string
	skipValue func(string) bool
	normalize func(string) string
}

var ga4ImportDimensions = []ga4DimensionSpec{
	{ga4Name: "pagePath", hkName: "page"},
	{ga4Name: "landingPage", hkName: "entry_page"},
	{ga4Name: "sessionSource", hkName: "source", skipValue: isIgnoredGA4Source},
	{ga4Name: "country", hkName: "country", skipValue: isNotSetGA4},
	{ga4Name: "browser", hkName: "browser", skipValue: isNotSetGA4},
	{ga4Name: "operatingSystem", hkName: "operating_system", skipValue: isNotSetGA4},
	{ga4Name: "deviceCategory", hkName: "device", skipValue: isNotSetGA4, normalize: strings.ToLower},
}

func isNotSetGA4(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "" || s == "(not set)" || s == "(none)"
}

func isIgnoredGA4Source(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return isNotSetGA4(s) || s == "(direct)" || s == "direct"
}

func (c *OAuthClient) FetchAnalytics(ctx context.Context, accessToken string, params ImportParams) (*OAuthImportData, error) {
	if _, _, err := params.Validate(time.Now()); err != nil {
		return nil, err
	}
	params.PropertyID = strings.TrimSpace(params.PropertyID)
	params.Host = strings.TrimSpace(strings.ToLower(params.Host))
	params.From = strings.TrimSpace(params.From)
	params.To = strings.TrimSpace(params.To)

	out := &OAuthImportData{}
	trafficRows, err := c.runPagedReport(ctx, accessToken, params, []string{"date"}, []string{
		"activeUsers", "sessions", "screenPageViews", "bounceRate", "userEngagementDuration",
	})
	if err != nil {
		return nil, err
	}
	for _, row := range trafficRows {
		if len(row.DimensionValues) < 1 || len(row.MetricValues) < 5 {
			continue
		}
		day, err := time.Parse("20060102", row.DimensionValues[0].Value)
		if err != nil {
			continue
		}
		visitors, visits, pageviews, bounces, duration := parseGA4Metrics(row.MetricValues)
		if visitors == 0 && visits == 0 && pageviews == 0 {
			continue
		}
		out.Traffic = append(out.Traffic, DailyTraffic{
			Date:          day,
			Visitors:      visitors,
			Visits:        visits,
			Pageviews:     pageviews,
			Bounces:       bounces,
			VisitDuration: duration,
		})
	}

	type dimResult struct {
		rows    []DailyDimension
		warning string
	}
	dimResults := make([]dimResult, len(ga4ImportDimensions))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(3)
	for i, spec := range ga4ImportDimensions {
		g.Go(func() error {
			rows, err := c.runPagedReport(gctx, accessToken, params, []string{"date", spec.ga4Name}, []string{
				"activeUsers", "sessions", "screenPageViews", "bounceRate", "userEngagementDuration",
			})
			if err != nil {
				if errors.Is(err, ErrOAuthUnauthorized) || errors.Is(err, ErrOAuthQuota) || gctx.Err() != nil {
					return err
				}
				dimResults[i].warning = fmt.Sprintf("Skipped GA4 %s breakdown: %v", spec.hkName, err)
				return nil
			}
			parsed := make([]DailyDimension, 0, len(rows))
			for _, row := range rows {
				if len(row.DimensionValues) < 2 || len(row.MetricValues) < 5 {
					continue
				}
				day, err := time.Parse("20060102", row.DimensionValues[0].Value)
				if err != nil {
					continue
				}
				val := strings.TrimSpace(row.DimensionValues[1].Value)
				if val == "" || (spec.skipValue != nil && spec.skipValue(val)) {
					continue
				}
				if spec.normalize != nil {
					val = spec.normalize(val)
				}
				visitors, visits, pageviews, bounces, duration := parseGA4Metrics(row.MetricValues)
				if visitors == 0 && visits == 0 && pageviews == 0 {
					continue
				}
				parsed = append(parsed, DailyDimension{
					Date:          day,
					Dimension:     spec.hkName,
					Name:          val,
					Visitors:      visitors,
					Visits:        visits,
					Pageviews:     pageviews,
					Bounces:       bounces,
					VisitDuration: duration,
				})
			}
			dimResults[i].rows = parsed
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	for _, res := range dimResults {
		if res.warning != "" {
			out.Warnings = append(out.Warnings, res.warning)
		}
		out.Dimensions = append(out.Dimensions, res.rows...)
	}
	return out, nil
}

func parseGA4Metrics(values []ga4Value) (visitors, visits, pageviews, bounces, duration int64) {
	visitors = parseNonNegInt(values[0].Value)
	visits = parseNonNegInt(values[1].Value)
	pageviews = parseNonNegInt(values[2].Value)
	if rate, err := strconv.ParseFloat(values[3].Value, 64); err == nil && rate > 0 && rate <= 1 && visits > 0 {
		bounces = min(visits, int64(math.Round(rate*float64(visits))))
	}
	if secs, err := strconv.ParseFloat(values[4].Value, 64); err == nil && secs > 0 {
		duration = int64(math.Round(secs))
	}
	return visitors, visits, pageviews, bounces, duration
}

func parseNonNegInt(raw string) int64 {
	if n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && n > 0 {
		return n
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil && f > 0 && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return int64(math.Round(f))
	}
	return 0
}

type ga4Value struct {
	Value string `json:"value"`
}

type ga4ReportRow struct {
	DimensionValues []ga4Value `json:"dimensionValues"`
	MetricValues    []ga4Value `json:"metricValues"`
}

func (c *OAuthClient) runPagedReport(ctx context.Context, accessToken string, params ImportParams, dimensions, metrics []string) ([]ga4ReportRow, error) {
	dims := make([]map[string]string, len(dimensions))
	for i, name := range dimensions {
		dims[i] = map[string]string{"name": name}
	}
	mets := make([]map[string]string, len(metrics))
	for i, name := range metrics {
		mets[i] = map[string]string{"name": name}
	}
	var all []ga4ReportRow
	for offset := 0; offset < maxReportRows; offset += reportPageSize {
		body := map[string]any{
			"dateRanges": []map[string]string{{"startDate": params.From, "endDate": params.To}},
			"dimensions": dims,
			"metrics":    mets,
			"limit":      strconv.Itoa(reportPageSize),
			"offset":     strconv.Itoa(offset),
		}
		if params.Host != "" {
			body["dimensionFilter"] = map[string]any{
				"filter": map[string]any{
					"fieldName": "hostName",
					"stringFilter": map[string]any{
						"matchType": "EXACT",
						"value":     params.Host,
					},
				},
			}
		}
		var resp struct {
			Rows     []ga4ReportRow `json:"rows"`
			RowCount int            `json:"rowCount"`
		}
		endpoint := c.dataBaseURL + "/properties/" + params.PropertyID + ":runReport"
		if err := c.postJSON(ctx, accessToken, endpoint, body, &resp); err != nil {
			return nil, err
		}
		if resp.RowCount > maxReportRows {
			return nil, fmt.Errorf("more than %d rows, choose a shorter date range", maxReportRows)
		}
		all = append(all, resp.Rows...)
		if len(all) == resp.RowCount {
			return all, nil
		}
		if len(resp.Rows) != reportPageSize || len(all) > resp.RowCount {
			break
		}
	}
	return nil, errors.New("incomplete Google Analytics report")
}

func (c *OAuthClient) getJSON(ctx context.Context, accessToken, endpoint string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	return c.doAuthorizedJSON(req, accessToken, target)
}

func (c *OAuthClient) postJSON(ctx context.Context, accessToken, endpoint string, body, target any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.doAuthorizedJSON(req, accessToken, target)
}

func (c *OAuthClient) doAuthorizedJSON(req *http.Request, accessToken string, target any) error {
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(accessToken))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		return errors.New("could not reach Google Analytics API")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxGA4RespBody+1))
	if err != nil {
		return errors.New("could not read Google Analytics API response")
	}
	if int64(len(data)) > maxGA4RespBody {
		return errors.New("response from the Google Analytics API exceeded the size limit")
	}
	switch resp.StatusCode {
	case http.StatusOK:
		if err := json.Unmarshal(data, target); err != nil {
			return errors.New("invalid Google Analytics API response")
		}
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrOAuthUnauthorized
	case http.StatusNotFound:
		return ErrOAuthNotFound
	case http.StatusTooManyRequests:
		return ErrOAuthQuota
	default:
		return fmt.Errorf("unexpected HTTP %d from the Google Analytics API", resp.StatusCode)
	}
}
