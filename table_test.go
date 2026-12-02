package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"ofam.dev/oden"
)

// The catalog declares schemas with default columns for o-ai's domain kinds.
func TestCatalogDeclaresColumns(t *testing.T) {
	out, _, err := runCLI(t, "catalog")
	if err != nil {
		t.Fatal(err)
	}
	var doc oden.ExtManifest
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Name != "o-ai" {
		t.Fatalf("catalog name = %q, want o-ai", doc.Name)
	}
	byKind := map[string][]string{}
	for _, s := range doc.Schemas {
		byKind[s.Kind] = s.DefaultColumns
	}
	for _, s := range doc.Schemas {
		if s.Kind != "ai.model" {
			continue
		}
		found := false
		for _, f := range s.Fields {
			found = found || (f.Name == "contextLimit" && f.Type == "int")
		}
		if !found {
			t.Errorf("ai.model schema lacks contextLimit")
		}
	}
	for _, kind := range []string{"ai.harness", "ai.provider", "ai.model", "ai.skill", "ai.agent", "ai.mcp", "ai.mcp-tool", "ai.quota"} {
		if len(byKind[kind]) == 0 {
			t.Errorf("schema %s missing default columns", kind)
		}
	}
}

// Every row of a table noun carries one cell per column, in a list, a
// jsonl line and the state; the other nouns' rows carry none.
func TestRowsCarryCellsPerColumn(t *testing.T) {
	in := Inventory{
		Harnesses:  []Harness{{ID: "claude", Installed: true, CatalogStatus: "live", Executable: "/bin/claude", Settings: []Setting{{Path: "/s.json", Scope: "user"}}}},
		Providers:  []Provider{{ID: "claude:anthropic", Harness: "claude", Slug: "anthropic", Models: []string{"m"}, Access: "listed"}},
		Models:     []Model{{ID: "omp:p/m", Harness: "omp", Provider: "p", Slug: "m", Name: "M", Thinking: []Thinking{{Slug: "low"}, {Slug: "high"}}, Metadata: map[string]any{"contextWindow": 200000.0}}},
		Skills:     []Resource{{ID: "skill:ai-tools:/s", Kind: "skill", Name: "s", Description: "does\nthings", Path: "/s", Harnesses: []string{}, Scope: "source", Source: "ai-tools"}},
		Agents:     []Resource{{ID: "agent:claude:/a", Kind: "agent", Name: "a", Path: "/a", Harnesses: []string{"claude", "omp"}, Scope: "user"}},
		MCPServers: []MCPServer{{ID: "claude:user:tuios", Name: "tuios", Harness: "claude", Scope: "user", Transport: "stdio", Command: "tuios", Args: []string{"mcp"}}},
		MCPTools:   []MCPTool{{ID: "omp:tuios/send", Server: "tuios", Name: "send", Description: "Type", Harness: "omp"}},
	}
	var out, errOut bytes.Buffer
	tool := &Tool{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Env: append(os.Environ(), "XDG_CACHE_HOME="+t.TempDir()), Home: isolatedHome(t), Prog: "o-ai",
		collect: func(Options, Need) Inventory { return in }}
	tool.Cwd = tool.Home
	if err := tool.Main(context.Background(), []string{"inventory", "lists", "--no-probe"}); err != nil {
		t.Fatal(err, errOut.String())
	}
	cells := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var row struct {
			Noun  string   `json:"noun"`
			ID    string   `json:"id"`
			Cells []string `json:"cells"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if tb, ok := tables[row.Noun]; ok != (row.Cells != nil) || len(row.Cells) != len(tb.columns) {
			t.Errorf("%s cells %v for columns %v", row.ID, row.Cells, tb.columns)
		}
		if _, seen := cells[row.Noun]; !seen {
			cells[row.Noun] = row.Cells
		}
	}
	procs := "?" // processes are inspected live (ps), so the count is this machine's
	if h := cells["harness"]; len(h) == 5 {
		if _, err := strconv.Atoi(h[2]); err == nil {
			procs = h[2]
		}
	}
	for noun, want := range map[string][]string{
		"harness":   {"claude", "installed", procs, "live", "/bin/claude"},
		"provider":  {"anthropic", "claude", "1", "listed"},
		"model":     {"M", "omp", "p", "200k", "low,high"},
		"skill":     {"s", "ai-tools", "source", "does things"},
		"agent":     {"a", "claude,omp", "user", ""},
		"mcp":       {"tuios", "claude", "user", "stdio", "tuios mcp"},
		"mcp-tool":  {"send", "tuios", "Type"},
		"inventory": {"harnesses", "1"},
	} {
		if !slices.Equal(cells[noun], want) {
			t.Errorf("%s cells %q, want %q", noun, cells[noun], want)
		}
	}
	if _, ok := cells["thinking"]; !ok || cells["thinking"] != nil || cells["setting"] != nil {
		t.Errorf("thinking and settings rows carry no cells: %v %v", cells["thinking"], cells["setting"])
	}

	out.Reset()
	if err := tool.Main(context.Background(), []string{"skill", "list", "--no-probe"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"cells":["s","ai-tools","source","does things"]`) {
		t.Fatalf("skill list rows carry cells: %s", out.String())
	}
}

func TestQuotaRowsCarryCells(t *testing.T) {
	reset := time.Date(2026, 10, 28, 8, 0, 0, 0, time.UTC)
	rows := quotaRows([]Quota{
		{Harness: "claude", Windows: []QuotaWindow{{Harness: "claude", Window: "weekly_all", UsedPercent: 47, RemainingPercent: 53, ResetsAt: reset.Format(time.RFC3339), key: "weekly_all"}}},
		{Harness: "codex", Error: "no login"},
	}, reset.Add(-time.Hour))
	if want := []string{"claude", "weekly_all", "47%", "53%", reset.Local().Format("2006-01-02 15:04")}; !slices.Equal(rows[0].Cells, want) {
		t.Errorf("window cells %q, want %q", rows[0].Cells, want)
	}
	if want := []string{"codex", "unavailable", "", "", "no login"}; !slices.Equal(rows[1].Cells, want) {
		t.Errorf("error cells %q, want %q", rows[1].Cells, want)
	}
}

func TestContextWindowAndTokens(t *testing.T) {
	for _, c := range []struct {
		meta map[string]any
		want string
	}{
		{map[string]any{"contextWindow": 200000.0}, "200k"},
		{map[string]any{"context_window": int64(272000)}, "272k"},
		{map[string]any{"limit": map[string]any{"context": json.Number("1048576")}}, "1M"},
		{map[string]any{"contextWindow": 1500000}, "1.5M"},
		{map[string]any{"contextWindow": 512}, "512"},
		{map[string]any{}, ""},
	} {
		if got := tokens(contextWindow(c.meta)); got != c.want {
			t.Errorf("tokens(%v) = %q, want %q", c.meta, got, c.want)
		}
	}
}

// The model brief carries contextLimit for each spelling of the catalog's
// context window, and omits it when the catalog does not state one.
func TestModelBriefContextLimit(t *testing.T) {
	for _, c := range []struct {
		meta map[string]any
		want float64
	}{
		{map[string]any{"contextWindow": 200000.0}, 200000},
		{map[string]any{"context_window": int64(272000)}, 272000},
		{map[string]any{"limit": map[string]any{"context": json.Number("1048576")}}, 1048576},
		{map[string]any{}, 0},
		{nil, 0},
	} {
		b, err := brief("model", Model{ID: "x", Harness: "h", Name: "n", Metadata: c.meta})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(b)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		got, ok := m["contextLimit"]
		if c.want == 0 {
			if ok {
				t.Errorf("meta %v: contextLimit %v, want absent", c.meta, got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("meta %v: contextLimit %v, want %v", c.meta, got, c.want)
		}
	}
}

func TestResolveVersion(t *testing.T) {
	for _, c := range []struct{ linked, build, want string }{
		{"v1.2.3", "v0.9.0", "1.2.3"},
		{"", "v1.2.0", "1.2.0"},
		{"", "(devel)", "fb"},
		{"", "v1.2.0+dirty", "fb"},
		{"", "", "fb"},
	} {
		if got := resolveVersion(c.linked, c.build, "fb"); got != c.want {
			t.Errorf("resolveVersion(%q,%q) = %q, want %q", c.linked, c.build, got, c.want)
		}
	}
}
