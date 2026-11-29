package aianalytics

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// matchOrderedAgents returns agents in matching order: longest token first,
// then token ascending. ClassifyBot and the generated macros both use this
// order, so the Go and SQL classifiers always agree on overlapping tokens.
func matchOrderedAgents(data AIAgentData) []AIAgentEntry {
	agents := make([]AIAgentEntry, len(data.Agents))
	copy(agents, data.Agents)
	slices.SortStableFunc(agents, func(a, b AIAgentEntry) int {
		if diff := len(b.Token) - len(a.Token); diff != 0 {
			return diff
		}
		return strings.Compare(a.Token, b.Token)
	})
	return agents
}

// EmbeddedAIClassificationMacroStatements returns the CREATE OR REPLACE MACRO
// statements derived from the embedded master list. The database layer runs
// them at every store open, so historical rows are reclassified whenever a
// release ships a fresher list.
var EmbeddedAIClassificationMacroStatements = sync.OnceValue(func() []string {
	return AIClassificationMacroStatements(MustEmbeddedAIAgentData())
})

// AIClassificationMacroStatements generates hk_ai_bot, hk_ai_bot_category,
// hk_ai_bot_category_from_name, and hk_ai_source macro definitions from the
// master list. Output is deterministic for a given data set.
//
// The generated macros avoid duplicating expensive argument expressions like
// lower(ua) or lower(TRIM(ref)) across hundreds of branches during DuckDB's
// call-by-name macro expansion.
func AIClassificationMacroStatements(data AIAgentData) []string {
	agents := matchOrderedAgents(data)

	var tokenPatterns []string
	var botContainsWhens, catContainsWhens, botIlikeWhens, catIlikeWhens []string
	seenTokens := make(map[string]struct{}, len(agents))
	for _, agent := range agents {
		if _, dup := seenTokens[agent.Token]; dup {
			continue
		}
		seenTokens[agent.Token] = struct{}{}
		tokenPatterns = append(tokenPatterns, regexp.QuoteMeta(agent.Token))
		tokLit := sqlString(agent.Token)
		likeLit := sqlString("%" + agent.Token + "%")
		nameLit := sqlString(agent.Name)
		catLit := sqlString(agent.Category)
		botContainsWhens = append(botContainsWhens, fmt.Sprintf("        WHEN contains(lua, %s) THEN %s", tokLit, nameLit))
		catContainsWhens = append(catContainsWhens, fmt.Sprintf("        WHEN contains(lua, %s) THEN %s", tokLit, catLit))
		botIlikeWhens = append(botIlikeWhens, fmt.Sprintf("        WHEN ua ILIKE %s THEN %s", likeLit, nameLit))
		catIlikeWhens = append(catIlikeWhens, fmt.Sprintf("        WHEN ua ILIKE %s THEN %s", likeLit, catLit))
	}

	var botLCMacro, botMacro, catLCMacro, catMacro string
	if len(tokenPatterns) == 0 {
		botLCMacro = "CREATE OR REPLACE MACRO hk_ai_bot_lc(lua) AS CAST(NULL AS VARCHAR);"
		botMacro = "CREATE OR REPLACE MACRO hk_ai_bot(ua) AS CAST(NULL AS VARCHAR);"
		catLCMacro = "CREATE OR REPLACE MACRO hk_ai_bot_category_lc(lua) AS CAST(NULL AS VARCHAR);"
		catMacro = "CREATE OR REPLACE MACRO hk_ai_bot_category(ua) AS CAST(NULL AS VARCHAR);"
	} else {
		// Pure-scalar RE2 pre-filter + longest-token-first CASE without lambdas
		// or subqueries (DuckDB 2.0 EXPORT DATABASE serializes lambdas with
		// deprecated '->' syntax that IMPORT DATABASE rejects, and correlated
		// UNNEST subqueries trigger DELIM_JOIN overhead on multi-CTE queries).
		//
		// regexp_matches returns BOOL and short-circuits non-bot user agents
		// after one DFA pass with zero list allocation; only matched AI bot
		// rows enter the SIMD contains() / ILIKE branches, and lower(ua) is
		// evaluated at most once per row.
		combinedPattern := sqlString(strings.Join(tokenPatterns, "|"))

		botLCMacro = "CREATE OR REPLACE MACRO hk_ai_bot_lc(lua) AS\n" +
			"    CASE\n" +
			"        WHEN NOT regexp_matches(lua, " + combinedPattern + ") THEN NULL\n" +
			strings.Join(botContainsWhens, "\n") + "\n" +
			"        ELSE NULL\n" +
			"    END;"
		botMacro = "CREATE OR REPLACE MACRO hk_ai_bot(ua) AS\n" +
			"    CASE\n" +
			"        WHEN ua IS NULL OR TRIM(ua) = '' THEN NULL\n" +
			"        WHEN NOT regexp_matches(lower(ua), " + combinedPattern + ") THEN NULL\n" +
			strings.Join(botIlikeWhens, "\n") + "\n" +
			"        ELSE NULL\n" +
			"    END;"
		catLCMacro = "CREATE OR REPLACE MACRO hk_ai_bot_category_lc(lua) AS\n" +
			"    CASE\n" +
			"        WHEN NOT regexp_matches(lua, " + combinedPattern + ") THEN NULL\n" +
			strings.Join(catContainsWhens, "\n") + "\n" +
			"        ELSE NULL\n" +
			"    END;"
		catMacro = "CREATE OR REPLACE MACRO hk_ai_bot_category(ua) AS\n" +
			"    CASE\n" +
			"        WHEN ua IS NULL OR TRIM(ua) = '' THEN NULL\n" +
			"        WHEN NOT regexp_matches(lower(ua), " + combinedPattern + ") THEN NULL\n" +
			strings.Join(catIlikeWhens, "\n") + "\n" +
			"        ELSE NULL\n" +
			"    END;"
	}

	return []string{
		botLCMacro,
		botMacro,
		catLCMacro,
		catMacro,
		aiBotCategoryFromNameMacro(agents),
		aiSourceHostMacro(data.AIReferrers),
		"CREATE OR REPLACE MACRO hk_ai_source(ref) AS\n" +
			"    CASE\n" +
			"        WHEN ref IS NULL OR TRIM(ref) = '' THEN NULL\n" +
			"        ELSE hk_ai_source_from_host(\n" +
			"            regexp_extract(lower(TRIM(ref)), '^(?:https?://|//)?(?:www\\.)?([^/:?#]+)', 1),\n" +
			"            lower(TRIM(ref))\n" +
			"        )\n" +
			"    END;",
	}
}

// aiBotCategoryFromNameMacro maps an already-classified agent name to its
// category via a DuckDB MAP lookup instead of a ~245-branch CASE expression.
// Agents are expected in matching order, so when two tokens share a name but
// disagree on the category the first match wins — exactly like hk_ai_bot and
// hk_ai_bot_category resolve the same overlap.
func aiBotCategoryFromNameMacro(agents []AIAgentEntry) string {
	seen := make(map[string]struct{}, len(agents))
	entries := make([]string, 0, len(agents))
	for _, agent := range agents {
		if _, dup := seen[agent.Name]; dup {
			continue
		}
		seen[agent.Name] = struct{}{}
		entries = append(entries, fmt.Sprintf("%s: %s", sqlString(agent.Name), sqlString(agent.Category)))
	}
	if len(entries) == 0 {
		return "CREATE OR REPLACE MACRO hk_ai_bot_category_from_name(name) AS CAST(NULL AS VARCHAR);"
	}
	return "CREATE OR REPLACE MACRO hk_ai_bot_category_from_name(name) AS\n    (MAP {\n        " +
		strings.Join(entries, ",\n        ") +
		"\n    })[name];"
}

func aiSourceHostMacro(referrers []AIReferrerEntry) string {
	var pathRules []string
	var hostEntries []string
	seenHosts := make(map[string]struct{}, len(referrers)*2)

	// Path-conditional entries are checked first so a plain host rule for the
	// same host can never shadow them; plain hosts use a single MAP lookup so
	// parameter h is referenced minimally during macro expansion.
	for _, ref := range referrers {
		if ref.PathContains != "" {
			hosts := make([]string, 0, len(ref.Hosts))
			for _, host := range ref.Hosts {
				hosts = append(hosts, sqlString(host))
			}
			pathRules = append(pathRules, fmt.Sprintf(
				"        WHEN h IN (%s) AND contains(lref, %s) THEN %s",
				strings.Join(hosts, ", "),
				sqlString(strings.ToLower(ref.PathContains)),
				sqlString(ref.Name),
			))
			continue
		}
		for _, host := range ref.Hosts {
			if _, dup := seenHosts[host]; dup {
				continue
			}
			seenHosts[host] = struct{}{}
			hostEntries = append(hostEntries, fmt.Sprintf("%s: %s", sqlString(host), sqlString(ref.Name)))
		}
	}

	mapLookup := "CAST(NULL AS VARCHAR)"
	if len(hostEntries) > 0 {
		mapLookup = "(MAP {\n            " + strings.Join(hostEntries, ",\n            ") + "\n        })[h]"
	}
	if len(pathRules) == 0 {
		return "CREATE OR REPLACE MACRO hk_ai_source_from_host(h, lref) AS\n    " + mapLookup + ";"
	}
	return "CREATE OR REPLACE MACRO hk_ai_source_from_host(h, lref) AS\n    CASE\n" +
		strings.Join(pathRules, "\n") +
		"\n        ELSE " + mapLookup + "\n    END;"
}

func sqlString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
