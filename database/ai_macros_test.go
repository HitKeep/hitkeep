package database

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"hitkeep/aianalytics"
	"hitkeep/api"
)

func TestEnsureAIClassificationMacrosClassifiesLikeGo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenMigratedTenantStore(ctx, filepath.Join(t.TempDir(), "tenant.db"))
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}
	defer store.Close()

	corpus := []string{
		// Curated tokens.
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)",
		"Mozilla/5.0 (compatible; ClaudeBot/1.0; +claudebot@anthropic.com)",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; ChatGPT-User/1.0; +https://openai.com/bot",
		// Tokens that exist only in the merged upstream lists, not in the
		// original 22-entry hand-written macro.
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot)",
		"Mozilla/5.0 (compatible; Perplexity-User/1.0; +https://perplexity.ai/perplexity-user)",
		"Mozilla/5.0 (compatible; DuckAssistBot/1.0; +http://duckduckgo.com/duckassistbot.html)",
		"Mozilla/5.0 (compatible; Devin/1.0; +https://www.cognition.ai)",
		// Overlapping tokens must resolve identically (longest first).
		"Mozilla/5.0 (compatible; ai2bot-dolma; +https://www.allenai.org/crawler)",
		// Regular traffic must classify as NULL / nil.
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36",
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
		"curl/8.6.0",
		"",
	}

	for _, userAgent := range corpus {
		var sqlName, sqlCategory, sqlCategoryFromName *string
		row := store.db.QueryRowContext(ctx,
			"SELECT hk_ai_bot(?), hk_ai_bot_category(?), hk_ai_bot_category_from_name(hk_ai_bot(?))",
			userAgent, userAgent, userAgent)
		if err := row.Scan(&sqlName, &sqlCategory, &sqlCategoryFromName); err != nil {
			t.Fatalf("query macros for %q: %v", userAgent, err)
		}

		// The stats query derives the category from the already-resolved agent
		// name to avoid a second pattern walk; both paths must agree.
		switch {
		case sqlCategory == nil && sqlCategoryFromName != nil:
			t.Errorf("UA %q: hk_ai_bot_category is NULL, hk_ai_bot_category_from_name is %q", userAgent, *sqlCategoryFromName)
		case sqlCategory != nil && (sqlCategoryFromName == nil || *sqlCategoryFromName != *sqlCategory):
			t.Errorf("UA %q: hk_ai_bot_category %q, hk_ai_bot_category_from_name %v", userAgent, *sqlCategory, sqlCategoryFromName)
		}

		identity := aianalytics.ClassifyBot(userAgent)
		if identity == nil {
			if sqlName != nil {
				t.Errorf("UA %q: Go says nil, SQL says %q", userAgent, *sqlName)
			}
			if sqlCategory != nil {
				t.Errorf("UA %q: Go says nil, SQL category says %q", userAgent, *sqlCategory)
			}
			continue
		}
		if sqlName == nil || *sqlName != identity.Name {
			t.Errorf("UA %q: Go name %q, SQL name %v", userAgent, identity.Name, sqlName)
		}
		if sqlCategory == nil || *sqlCategory != identity.Category {
			t.Errorf("UA %q: Go category %q, SQL category %v", userAgent, identity.Category, sqlCategory)
		}
	}
}

func TestCreateAIFetchPersistsAssistantCategory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenMigratedStore(ctx, filepath.Join(t.TempDir(), "shared.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	userID, err := store.CreateUser(ctx, "ai-category@example.com", "hashed")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "ai-category.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	fetch := &api.AIFetch{
		SiteID:            site.ID,
		AssistantName:     "GPTBot",
		AssistantFamily:   "OpenAI",
		AssistantCategory: aianalytics.CategoryTrainingCrawler,
		Path:              "/docs",
		StatusCode:        200,
		ResourceType:      "html",
	}
	if err := store.CreateAIFetch(ctx, fetch); err != nil {
		t.Fatalf("CreateAIFetch: %v", err)
	}

	var category *string
	if err := store.db.QueryRowContext(ctx, "SELECT assistant_category FROM ai_fetches WHERE site_id = ?", site.ID).Scan(&category); err != nil {
		t.Fatalf("read assistant_category: %v", err)
	}
	if category == nil || *category != aianalytics.CategoryTrainingCrawler {
		t.Fatalf("assistant_category = %v, want %q", category, aianalytics.CategoryTrainingCrawler)
	}
}

func TestEnsureAIClassificationMacrosSourceMacro(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenMigratedTenantStore(ctx, filepath.Join(t.TempDir(), "tenant.db"))
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}
	defer store.Close()

	tests := []struct {
		referrer string
		want     *string
	}{
		{referrer: "https://chatgpt.com/", want: new("ChatGPT")},
		{referrer: "https://www.chatgpt.com/some/path", want: new("ChatGPT")},
		{referrer: "chat.openai.com", want: new("ChatGPT")},
		{referrer: "https://perplexity.ai/search", want: new("Perplexity")},
		{referrer: "https://huggingface.co/chat/conversation", want: new("HuggingChat")},
		{referrer: "https://huggingface.co/models", want: nil},
		{referrer: "https://grok.com/", want: new("Grok")},
		{referrer: "https://duck.ai/", want: new("Duck.ai")},
		{referrer: "https://duckduckgo.com/?q=test", want: nil},
		{referrer: "https://www.google.com/", want: nil},
		{referrer: "", want: nil},
	}
	for _, tc := range tests {
		var got *string
		if err := store.db.QueryRowContext(ctx, "SELECT hk_ai_source(?)", tc.referrer).Scan(&got); err != nil {
			t.Fatalf("query hk_ai_source(%q): %v", tc.referrer, err)
		}
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("hk_ai_source(%q) = %q, want NULL", tc.referrer, *got)
		case tc.want != nil && (got == nil || *got != *tc.want):
			t.Errorf("hk_ai_source(%q) = %v, want %q", tc.referrer, got, *tc.want)
		}
	}
}

func TestEnsureAIClassificationMacrosMatchesAllEmbeddedAgents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := OpenMigratedTenantStore(ctx, filepath.Join(t.TempDir(), "tenant.db"))
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}
	defer store.Close()

	data := aianalytics.MustEmbeddedAIAgentData()
	corpus := make([]string, 0, len(data.Agents)+12)
	for _, agent := range data.Agents {
		corpus = append(corpus, "Mozilla/5.0 (compatible; "+agent.Token+"/1.0; +https://example.test/bot)")
	}
	// Multi-token, case-mixed, and prefix/suffix overlapping UAs must follow
	// exact longest-token-first precedence identically to Go's ClassifyBot.
	corpus = append(corpus,
		"Mozilla/5.0 (compatible; GPTBot/1.0; ClaudeBot/1.0)",
		"Mozilla/5.0 (compatible; PerplexityBot/1.0; Perplexity-User/1.0)",
		"Mozilla/5.0 (compatible; AI2BOT-DOLMA/1.0)",
		"Mozilla/5.0 (compatible; OAI-SEARCHBOT/1.0; GPTBot/1.0)",
		"Mozilla/5.0 (compatible; ChatGPT-User/1.0; GPTBot/1.0)",
		"Mozilla/5.0 (compatible; Google-Extended/1.0; GoogleOther/1.0)",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36",
		"   ",
	)

	stmt, err := store.db.PrepareContext(ctx, "SELECT hk_ai_bot(?), hk_ai_bot_category(?), hk_ai_bot_category_from_name(hk_ai_bot(?))")
	if err != nil {
		t.Fatalf("prepare macro query: %v", err)
	}
	defer stmt.Close()

	for _, userAgent := range corpus {
		var sqlName, sqlCategory, sqlCategoryFromName *string
		if err := stmt.QueryRowContext(ctx, userAgent, userAgent, userAgent).Scan(&sqlName, &sqlCategory, &sqlCategoryFromName); err != nil {
			t.Fatalf("query macros for %q: %v", userAgent, err)
		}

		identity := aianalytics.ClassifyBot(userAgent)
		if identity == nil {
			if sqlName != nil || sqlCategory != nil || sqlCategoryFromName != nil {
				t.Errorf("UA %q: Go=nil, SQL=(%v, %v, %v)", userAgent, sqlName, sqlCategory, sqlCategoryFromName)
			}
			continue
		}
		if sqlName == nil || *sqlName != identity.Name {
			t.Errorf("UA %q: Go name=%q, SQL=%v", userAgent, identity.Name, sqlName)
		}
		if sqlCategory == nil || *sqlCategory != identity.Category {
			t.Errorf("UA %q: Go category=%q, SQL=%v", userAgent, identity.Category, sqlCategory)
		}
		if sqlCategoryFromName == nil || *sqlCategoryFromName != identity.Category {
			t.Errorf("UA %q: Go category=%q, SQL from_name=%v", userAgent, identity.Category, sqlCategoryFromName)
		}
	}
}

func TestCoreAnalyticsMacrosBrowserAndReferrer(t *testing.T) {
	t.Parallel()
	for _, stmt := range coreAnalyticsMacroStatements {
		if strings.Contains(stmt, "lambda ") {
			t.Fatalf("persisted core macro must not use lambda syntax (breaks DuckDB 2.0 EXPORT/IMPORT DATABASE):\n%s", stmt)
		}
	}
	ctx := context.Background()
	store, err := OpenMigratedStore(ctx, filepath.Join(t.TempDir(), "shared.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	userID, err := store.CreateUser(ctx, "macros@example.com", "hashed")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	browserCases := []struct {
		ua   any
		want string
	}{
		{nil, "(Unknown)"},
		{"", "(Unknown)"},
		{"   ", "(Unknown)"},
		{"\t", "(Unknown)"},
		{" \n ", "(Unknown)"},
		{"\r\u0085\u2028", "(Unknown)"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36", "Chrome"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36 Edg/130.0.0.0", "Edge"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Safari/605.1.15", "Safari"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:131.0) Gecko/20100101 Firefox/131.0", "Firefox"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36 OPR/114.0.0.0", "Opera"},
		{"Mozilla/5.0 (compatible; GPTBot/1.2; +https://openai.com/gptbot)", "(Other)"},
		{"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2)", "WebKit"},
		{"CustomClient/1.0", "(Other)"},
		{"Musical_Ly", "TikTok"},
		{"MusicalXLy", "(Other)"},
	}
	for _, tc := range browserCases {
		ua, _ := tc.ua.(string)
		if got := ClassifyHitBrowser(ua); got != tc.want {
			t.Errorf("ClassifyHitBrowser(%q) = %q, want %q", ua, got, tc.want)
		}
		var got string
		if err := store.db.QueryRowContext(ctx, "SELECT hk_browser(?)", tc.ua).Scan(&got); err != nil {
			t.Fatalf("hk_browser(%v): %v", tc.ua, err)
		}
		if got != tc.want {
			t.Errorf("hk_browser(%v) = %q, want %q", tc.ua, got, tc.want)
		}
	}

	referrerCases := []struct {
		ref  any
		want *string
	}{
		{nil, new("(Direct)")},
		{"", new("(Direct)")},
		{"https://example.com/pricing", nil},
		{"https://www.example.com/blog?utm_source=x", nil},
		{"https://example.com:8443/guide", nil},
		{"HTTPS://Example.COM/about#team", nil},
		{"https://docs.example.com:8443/guide", new("docs.example.com:8443")},
		{"https://google.com/search?q=hitkeep", new("google.com")},
		{"https://notexample.com/link", new("notexample.com")},
		{"news.ycombinator.com", new("news.ycombinator.com")},
	}
	for _, tc := range referrerCases {
		var got *string
		if err := store.db.QueryRowContext(ctx, "SELECT hk_external_referrer(?, ?)", tc.ref, site.ID).Scan(&got); err != nil {
			t.Fatalf("hk_external_referrer(%v): %v", tc.ref, err)
		}
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("hk_external_referrer(%v) = %q, want NULL", tc.ref, *got)
		case tc.want != nil && (got == nil || *got != *tc.want):
			t.Errorf("hk_external_referrer(%v) = %v, want %q", tc.ref, got, *tc.want)
		}
	}
}
